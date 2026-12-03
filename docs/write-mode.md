# Write mode runbook

The operator has two modes. Without `--enable-writes` it is a read-only reporter
(S0): it reads the gateway and writes only the `Workspace` status. With the flag
it creates sandboxes, publishes services, mints pairing links and deletes
sandboxes — all through the OpenShell gateway API, never through the
`Sandbox`/`PVC`/`Service` resources.

This runbook is the operator's side. The feature rationale and acceptance
criteria are in [`specs/002-workspace-create-expose/spec.md`](../specs/002-workspace-create-expose/spec.md);
the end-to-end commands are in its
[`quickstart.md`](../specs/002-workspace-create-expose/quickstart.md); the live
evidence is in
[`live-results.md`](../specs/002-workspace-create-expose/live-results.md).

## What is gated

| Path | Without the flag | With the flag |
|---|---|---|
| Status writes | yes | yes |
| Finalizer | never | added before the first create |
| Sandbox create / delete / stop / start | no | yes |
| Service expose / withdraw | no | yes |
| Provider attach | no | yes, at create and for a drifted sandbox |
| Route / streaming objects | no | yes, in the gateway namespace |
| Pairing link | no | minted on request |
| Sandbox, PVC, Service via Kubernetes | never | never |

A create or delete attempt without the flag reports `WritesDisabled`; the
resource is not mutated.

## Prerequisites

1. **Policy profile.** `kubectl apply -f config/bootstrap/policy-profile.yaml`
   in the operator namespace. A missing or invalid profile sets `Valid=False`
   and blocks a new generation.
2. **Route ownership.** `hack/grant-route-role.sh openshell-<gateway-id>`. The
   gateway namespace is dynamic; the manifest contains a placeholder and must be
   rendered by the script. It verifies route create and sandbox denial.
3. **Service domain.** The gateway's `server_sans` must include
   `*.<base-domain>`; exposure is not declared usable without it.
4. **Gateway credentials.** The existing OIDC grant must be allowed to create,
   expose and delete sandboxes (verified with the platform identity).
5. **Image pull.** The operator grants `system:image-puller` to
   `openshell-gateway-sandbox` in the sandbox namespace; it needs the
   `rolebindings` write in its own namespace.

## Deploy

The shipped bundle is read-only. Two ways to enable writes:

```sh
# 1. kustomize overlay (config/overlays/write-mode)
make deploy-write-mode IMG=registry.example.com/joczbox/joczbox-operator@sha256:...

# 2. build in-cluster from the working tree and deploy the digest
hack/live-build.sh --deploy
```

The overlay replaces the container arguments. Do not append `--enable-writes` to
a deployment that still passes `--read-only`: the flag no longer exists in the
write-capable binary and the manager will refuse to start.

Flags that matter:

| Flag | Default | Meaning |
|---|---|---|
| `--enable-writes` | `false` | Constructs the gateway write adapter |
| `--gateway-base-domain` | `$JOCZBOX_BASE_DOMAIN` | Fallback for `spec.exposure.baseDomain` |
| `--route-gateway` | empty | Gateway API **Gateway** name the routes attach to; empty fails closed with `RouteNotConfigured` |
| `--route-gateway-namespace` | `openshift-ingress` | Namespace of that Gateway |
| `--route-section` | `grpc` | Listener section the routes attach to |
| `--gateway-public-scheme` | `https` | Scheme of the published URL |
| `--gateway-public-port` | `443` | Edge port of the published URL (443 is omitted) |
| `--default-image` | `$JOCZBOX_DEFAULT_IMAGE` | Fallback when the spec has no digest/stream |

## Create and adopt

A `Workspace` with **no** `spec.sandbox.name` creates a sandbox named after the
resource. A **set** pin is adoption-only: a missing sandbox is an error.

Adoption of a pinned sandbox requires an ownership label
(`joczbox.kieley.io/workspace=<name>`). A sandbox with **no** ownership markers
requires an explicit opt-in:

```yaml
metadata:
  annotations:
    joczbox.kieley.io/adopt-unmarked: "true"
```

Absent or any other value is a collision; the message names the annotation. A
sandbox labeled for another workspace or operator is always refused.

## Credential providers

A gateway credential provider is what keeps a real API key out of the sandbox.
Attaching one makes the gateway inject an opaque placeholder
(`openshell:resolve:env:…`) plus a `_provider_<name>` egress policy, and swap
the placeholder for the real credential in flight. Without attachment the
sandbox either has no credential or carries the raw value in its environment.

Two sources decide the attachment set:

| Source | Scope |
|---|---|
| `--provider` (repeatable, or `JOCZBOX_PROVIDERS` comma-separated) | Every sandbox the operator manages |
| `spec.providers` | One workspace |

The set is the **union**: a workspace can add a provider, but a provider the
deployment declares cannot be removed by editing the spec. Attach happens in
the create request, so a new sandbox is never briefly without it.

A sandbox that already exists (adopted, or created before the providers were
configured) is converged on the next reconcile: the operator lists the attached
providers and attaches only the missing ones. Attach applies to processes
started afterwards; restart the sandbox's main process (gateway stop/start) or
recreate it for a running OpenCode server to see the change. A failed list or
attach reports `Ready=False` with `ProviderAttachFailed` and retries on the
resync; exposure is evaluated regardless.

Verify from outside the sandbox:

```sh
openshell sandbox provider list sandbox-1            # the attached set
kubectl -n <sandbox-ns> exec sandbox-1 -- sh -c \
  'for p in $(pgrep -x opencode); do tr "\0" "\n" < /proc/$p/environ |
     grep "^ENMAAS_API_KEY="; done'                  # a placeholder, not the key
```

## Seed and publish

### Seed

A workspace with `spec.seed.repos` materialises the repositories, the oczjflow
layout and the task context once the sandbox is `Ready`. The forge source is
declared, not inferred:

```yaml
spec:
  seed:
    forgeURL: https://forgejo.example.com
    owner: forgejo
    repos:
      - name: joczbox-operator
        revision: main
```

The clone URL is `<forgeURL>/<owner>/example-repo.git`; the local layout is always
`/sandbox/src/<org>/example-repo`, so the forge can change without changing the
workspace shape. The Job uploads through the gateway using a CLI token minted
from `joczbox-operator-oidc`; it needs no interactive login. A private forge
repository needs a **read-only** token in Secret `joczbox-forgejo-ro` (key
`FORGEJO_TOKEN`), which the seed Job reads as `FORGEJO_TOKEN` and sends as an
`Authorization: token` header. The Secret is optional: a public repository
clones without it, and a missing Secret leaves the variable unset. This is a
read credential; the write token is never available to the seed Job. `Seeded=True` with
`SeedSkipped` means there was nothing to do (no repos, or every requested
revision already recorded).
**OpenCode project registration (T026a).** The OpenCode project API requires a
browser session (`401` for password auth), and the in-directory CLI registration
needs a bootstrap model. The supported fallback is a one-time UI selection: open
the org root (`/sandbox/src/<org>`) once and select it as the project. The
operator reports `Seeded=True` for the content and does not claim to have
registered the project.

### Publish

Annotate the workspace with a repository and task branch:

```sh
kubectl -n joczbox annotate jbws legacy-workspace \
  joczbox.kieley.io/publish=joczbox-operator:task/xyz --overwrite
```

The operator validates the request, records it in `status.publish` and starts one
publish Job per annotation value. The Job:

1. mints a gateway CLI token from the operator OIDC Secret and downloads the
   repository from the workspace (`openshell sandbox download`);
2. removes hooks, grafts, replace refs and alternates, and rejects escaping
   symlinks;
3. refuses a default branch, a branch with no commits ahead of the base, a
   protected or out-of-allow-list path, a credential shape in `base..branch`
   history or the final tree, and a failing pre-commit hook;
4. uploads the validated bundle to the provider sandbox; the operator executes
   `push.sh` there, which pushes to `<forgeURL>/<owner>/example-repo.git` and opens
   the PR through `POST /api/v1/repos/.../pulls` with the placeholder.

Neither the workspace nor the gate Job receives the write token. `Published=True`
carries the PR URL; a refusal sets `Published=False/PublishRefused` and pushes
nothing. A terminal result is final for that annotation value: change the value
to retry.

The seed Job reads `joczbox-forgejo-ro` and `joczbox-operator-oidc`; the gate Job
reads only `joczbox-operator-oidc`. The write token is the provider credential,
held by the gateway. Apply `config/bootstrap/publish-rbac.yaml` once.

### Credential relief (stage 3)

The published path can move the push credential into the gateway. Two
deployment inputs enable it:

| Flag / env | Meaning |
|---|---|
| `--publish-provider` / `JOCZBOX_PUBLISH_PROVIDER` | Gateway provider attached to the short-lived publish sandbox, e.g. `joczbox-forgejo-push`. Required; publishing fails closed when it is empty. |
| `--publish-policy-profile` / `JOCZBOX_PUBLISH_POLICY_PROFILE` | ConfigMap holding the publish-sandbox policy. Default `joczbox-publish-policy`. |
| `--publish-sandbox-image` / `JOCZBOX_PUBLISH_IMAGE` | Sandbox image; empty uses `--job-image`. |

The policy **must omit** the L4 `forgejo` rule. A credentialed provider for the
same endpoint is rejected when the base policy declares it L4-only:

```
credentialed endpoint 'forgejo.example.com:443' in rule 'forgejo' uses L4-only
```

Create the publish policy ConfigMap from the checked-in profile:

```sh
kubectl -n joczbox create configmap joczbox-publish-policy \
  --from-file=policy.yaml=config/bootstrap/policy-publish.yaml \
  --dry-run=client -o yaml | kubectl apply -f -
```

A publish request follows this flow:

1. the operator creates a short-lived sandbox labelled
   `joczbox.kieley.io/publish-sandbox=true` with the provider attached and the
   publish policy;
2. once the sandbox is `Ready`, the operator creates the gate Job; the Job
   downloads, sanitises and gates the repository, creates a git bundle and
   uploads it to `/sandbox/publish` (it never receives `PUSH_TOKEN`);
3. the operator executes `/usr/local/share/joczbox-publish/push.sh` in the
   sandbox. The script pushes the branch and opens the PR with the provider
   placeholder; the gateway substitutes the real token at egress;
4. the operator records the result and deletes the sandbox and Job.

The provider itself is still an admin hand-off. The custom profile is checked in
at `config/bootstrap/forgejo-push-profile.yaml`; import and create it once:

```sh
openshell profile import --file config/bootstrap/forgejo-push-profile.yaml
kubectl -n joczbox get secret joczbox-forgejo -o jsonpath='{.data.FORGEJO_TOKEN}' \
  | base64 -d \
  | openshell provider create --name joczbox-forgejo-push \
      --type joczbox-forgejo-push --credential FORGEJO_TOKEN
```

Rotate the token with `openshell provider update joczbox-forgejo-push
--credential FORGEJO_TOKEN` while `FORGEJO_TOKEN` is exported. The operator only
attaches the provider by name; it never reads the token.

## Exposure and pairing

`exposure.mode: service` publishes the declared loopback surfaces. A workspace
may declare `spec.exposure.services[]`; an empty list is one `svc` at
`spec.exposure.port` (15000). Each service gets an `HTTPRoute` and, by default, a
`BackendTrafficPolicy` next to the gateway. A route failure keeps the sandbox
and reports `Exposed=False` with a reason.

```yaml
exposure:
  mode: service
  baseDomain: gw.example.com
  services:
    - {name: svc, port: 15000}      # OpenCode browser app
    - {name: zellij, port: 8082}    # zellij page; terminal via forward
```

Objects are `<scope>--<sandbox>--<service>` and
`<scope>--<sandbox>--<service>-streaming`, so two installations may use the same
workspace and service names. The route attaches to the Gateway named by
`--route-gateway` (namespace `--route-gateway-namespace`, section
`--route-section`). Without a Gateway name, exposure fails closed with
`RouteNotConfigured`.

`Exposed=True` requires every declared service's route to be `Accepted=True` and
`ResolvedRefs=True` for that Gateway. The status URL is derived from the route
host: `https://<scope>--<sandbox>--<service>.<baseDomain>/`, with the public port
appended only when it is not 443. The platform's internal `:8080` never appears.

The OpenCode web client on 4096 is **not** exposed: its session cookie is
`SameSite=Lax` across hostnames, so it cannot pair through the gateway. The
supported browser surface is `svc:15000`.

### Provider credentials at boot

A remote-class workspace receives its provider credential as an opaque
`openshell:` handle in the `openshell sandbox exec` environment; the real key
stays in the gateway/Vault. The app service starts at container boot before that
handle exists, so the operator restarts the service through an exec session
once the sandbox is ready and before exposure/pairing. The service inherits the
handle; the real key never enters the sandbox.

The delivery is recorded as `status.providerEnvDeliveredFor` and the
`ProviderEnv` condition. Local and task workspaces report
`ProviderEnvNotRequired`; a failure reports `ProviderEnvDeliveryFailed` and
retries. The delivery key is the sandbox ID, the sorted provider set and the
gateway-reported main process start time. The last component is the runtime
generation: a container restart, stop/start or pod recreation replaces the
process that held the handle while the sandbox ID stays the same, so the
operator re-delivers for the new process. The operator also removes the stale
pairing Secret so a fresh link is minted. The image contract is the existing
`opencode service set port` / `service stop` / `serve --service` sequence;
changing it requires a paired operator/image release.

The zellij **page** is routable; its terminal is a WebSocket that the OpenShell
gateway's service path does not carry. Use the loopback forward:

```sh
openshell -g <gateway> --workspace <scope> forward service <sandbox> \
  --target-port 8082 --local 8082
# then http://127.0.0.1:8082/ and the token from
# /sandbox/zellij-web-token.txt inside the sandbox
```

The `0.3.0-rc.0` exposure left `<sandbox>-services` / `<sandbox>-streaming`
objects. Remove them once, after checking their labels, because a second
installation may use the same workspace name:

```sh
oc get httproute -n <gateway-ns> <sandbox>-services -o json | jq '.metadata.labels'
oc delete httproute -n <gateway-ns> <sandbox>-services
oc delete backendtrafficpolicy -n <gateway-ns> <sandbox>-streaming
```

Pairing links are single-use and expire in five minutes; the operator does not
refresh them on a timer. Ask for one when needed:

```sh
hack/pairing-link.sh acme
```

That annotates `joczbox.kieley.io/pair` with a new value, waits for the Secret to
be refreshed, and prints the URL. Inside the sandbox use
`/usr/local/bin/k8s-pair`, not a bare `opencode pair` (the bare command prints the
internal `127.0.0.1:15000` URL).

## Delete

A workspace the operator created carries the finalizer. Deletion is refused until
the confirmation annotation names the resource:

```sh
kubectl -n joczbox annotate jbws acme joczbox.kieley.io/confirm-delete=acme --overwrite
kubectl -n joczbox delete jbws acme
```

The operator withdraws the service, deletes the sandbox through the gateway and
verifies it is gone (a timeout is retried and re-verified), removes the route
objects, the pairing Secret and the pull grant, then releases the resource.
**The sandbox's PVC is garbage-collected: the workspace data is lost.**

An adopted workspace has no finalizer: deleting its `Workspace` releases the
resource and leaves the sandbox running.

## Observe

Conditions: `Valid`, `Deployed`, `Ready`, `GatewayReachable`, `Exposed`,
`ProviderEnv`, each with `observedGeneration`. The reasons are listed in
[`crd-reference.md`](crd-reference.md).

Metrics:

| Metric | Meaning |
|---|---|
| `joczbox_workspace_sandbox_create_total{outcome}` | `created`, `collision`, `failed`, `writes_disabled` |
| `joczbox_workspace_sandbox_delete_total{outcome}` | `deleted`, `refused`, `failed` |
| `joczbox_workspace_exposed{namespace,name}` | 1 when the service is published and its route applied |
| `joczbox_workspace_sandbox_ready{namespace,name}` | 1 when the workspace is usable |
| `joczbox_gateway_request_duration_seconds{operation,outcome}` | Gateway latency, including `Expose`/`DeleteSandbox` |

A steady workspace issues no gateway writes: `Expose` runs only when the service
is absent or its port differs, and `Unexpose` only when something is published.

## Verify and drift

The `verify` CronJob is a read-only drift check. It re-reads the gateway with the
same wiring the reconciler uses, then checks every workspace in the namespace
(`--all=true`; `--workspace=<name>` checks one):

| Check | Failure means |
|---|---|
| Exposure | `mode: service` but `Exposed` is not True while `Ready` is; or `exposedServices` lacks a declared service/port |
| Route objects | a `<scope>--<sandbox>--<service>` route or its policy is missing in `status.gateway.namespace`, or the route is not `Accepted` + `ResolvedRefs` for the configured Gateway |
| Finalizer | a created workspace has none, or an adopted one carries it |
| Policy | `status.policyVersion` is zero or lags the sandbox/gateway |
| Pairing | the Secret's `url`/`expires-at` is broken — **expired links only warn** (they are single-use, five minutes) |
| Host probe | `--check-host` only: the public route must answer 200/401/403 |

`make deploy-write-mode` includes `config/verify`, so the CronJob is created with
the same credential and gateway env as the manager and its image is pinned to the
deployed digest. `hack/live-build.sh --deploy` keeps the CronJob on the same
digest for later builds, so the drift check never runs an older binary. The route
checks reuse the bootstrap grant, so the CronJob's service account (the
operator's) needs the gateway-namespace Role. A workspace that is not yet
`Ready` warns rather than fails, so a create in flight does not trip the job.

The golden fixtures remain the independent comparison:

```sh
hack/parity-diff.sh
WORKSPACE_NAME=sandbox-1 GOLDEN=test/fixtures/workspace-sandbox-1.golden.json hack/parity-diff.sh
```

## Cluster access

The pinned kubeconfig in the org workspace expires with the OIDC token. After
`oc login`, re-extract it instead of editing it:

```sh
hack/kubeconfig-repin.sh \
  --context default/api.example.com:6443/cluster-admin \
  --out ../.opencode/kube/okd.yaml
```

The script reads the host configuration explicitly, writes mode 600, validates
the new file against the API, and never prints the token.

## Troubleshooting

| Symptom | Check |
|---|---|
| `WritesDisabled` | `--enable-writes=true`; the overlay or `hack/live-build.sh --deploy` |
| `BaseDomainMissing` | `spec.exposure.baseDomain` or `--gateway-base-domain` |
| `RouteNotApplied` | the bootstrap route Role (`hack/grant-route-role.sh`), then HTTPRoute events |
| `GatewayExposeFailed` | the gateway credential's `service expose` permission |
| `Valid=False/ReadFailed` | the `policyProfile` ConfigMap exists and is readable |
| `Valid=False/ValidationFailed` | the profile YAML parses and every rule has endpoints and binaries |
| Pairing link 401 | expired or already used; run `hack/pairing-link.sh` again |
| Delete hangs | the finalizer waits for verified absence; the first delete can time out |
| `SandboxCollision` | the sandbox is foreign, or unmarked without `adopt-unmarked: "true"` |

Known limitations for this increment: image and policy changes are create-time
inputs, a confirmed pin change leaves the previous sandbox running, and changing
`exposure.serviceName` does not withdraw the previous gateway service. See
[`crd-reference.md`](crd-reference.md#known-limitations-v1alpha1).

## Known platform gaps (not operator bugs)

- **Sandbox hostname egress has no resolver.** Sandbox pods run with
  `dnsPolicy: None` and `nameservers: ["127.0.0.53"]`, but nothing listens there,
  so no hostname resolves and the policy's GitHub rules cannot be used. No
  workspace credential is injected after the security flip; `gh`/`git` still
  fail to connect. Tracked as upstream ask #4 in
  [`upstream-asks.md`](upstream-asks.md). The operator does not set the pod's DNS.
- **Credentials are applied at create only.** A workspace's environment is fixed
  when its sandbox is created; a new Secret value reaches a new sandbox, not a
  running one. `FORGEJO_TOKEN` is no longer injected into a workspace at all
  after the stage-2 flip; the publish Job reads it host-side.
- **Forgejo is reachable, gogs is not.** The source repositories' canonical
  remote is gogs on the workstation LAN, which the cluster cannot route to. The
  in-cluster Forgejo is the supported publish target and is allowed by the
  sandbox policy's `forgejo` rule.
