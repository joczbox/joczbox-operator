# joczbox-operator

Kubernetes operator for joczbox workspaces on OKD/OpenShell.

The current increment is **S0: read-only**. It declares an organization workspace
as a `Workspace` custom resource and reports what the OpenShell gateway and the
platform API observe. It does not create, change or delete anything except its
own status.

Specification, plan, data model, contracts and the task list live in
[`specs/001-workspace-operator-s0/`](specs/001-workspace-operator-s0/).

## What S0 does

- Reports `phase`, `sandboxName`, the gateway identity, exposed service
  endpoints, the loaded policy version and four conditions.
- Adopts an existing sandbox by name (`spec.sandbox.name`) and never creates a
  differently named one.
- Refreshes its gateway credential automatically and recovers from a rejection
  without restarting.
- Detects two workspaces claiming the same sandbox and marks both unhealthy.
- Preserves the last known phase across a gateway outage, and the last validated
  spec across a rejected one.

## What S0 does not do

No sandbox, route, service, policy, secret or role is created, patched or
deleted. No finalizers. No events. No NetworkPolicy changes. The `Sandbox` CR
owned by OpenShell (`agents.x-k8s.io/v1beta1`) is watched, never written.

## Architecture

```text
                       reads only
  Workspace CR  ──►  controller  ──►  internal/gateway  ──►  OpenShell gateway
  (cluster)                          (SDK v0.1.7, OIDC)
       ▲                 │
       │ status write    └──►  internal/hypershell ──►  platform API (Gateway record)
       │                          (discovery + credential)
   agents.x-k8s.io
   Sandbox (watch by name)
```

Both external adapters are interfaces with fakes, so the reconciler is tested
without a cluster or a gateway.

## Guarantees and where they are proven

| Guarantee | Evidence |
|---|---|
| Reads and writes are separate interfaces; the write adapter exists only with `--enable-writes` | `internal/gateway/interface_test.go` (reflection), the write-guard envtest, `internal/wiring` |
| The permission object is a Role, and the bundle contains no ClusterRole or ClusterRoleBinding | `test/guardrails` (`TestManagerRoleIsNamespaced`, `TestNoClusterScopedObjectsInBundle`) |
| No permission on the agent-sandbox CR; sandbox, PVC and Service are never written or deleted through Kubernetes | `test/guardrails` (`TestNoSandboxAccess`); deletion goes through the gateway |
| Writes are limited to the declared set, and `delete` only on `secrets` and `rolebindings` | `TestWritesAreLimitedToTheDeclaredSet`, `TestRenderedRBACIsScoped`, the CI scoped-delete check |
| A read-only deployment writes only the status subresource | `internal/controller/readonly_test.go` (recording client over envtest) |
| A steady workspace writes nothing at all | same, second reconcile asserts one write total |
| A `Workspace` is not deleted until `confirm-delete` names it | the delete envtest specs; `live-results.md` |
| Route ownership is a bootstrap Role in the gateway namespace, never in the operator bundle | `TestBootstrapRouteRoleIsRouteOnly`, `hack/grant-route-role.sh` |
| No secrets in status, logs or fixtures | `hack/no-secrets.sh` in CI; credentials never leave `internal/hypershell`/`internal/gateway` |
| A missing gateway cannot crash the operator | `internal/wiring/build_test.go` and the nil-gateway envtest spec |

## Deployment model: one namespace, Role-based

The operator is contained to a single project namespace (`joczbox` by default).
Everything it creates or reads at runtime lives there:

| Object | Kind | Namespace |
|---|---|---|
| Deployment, ServiceAccount, Role, RoleBinding, metrics Service | namespaced | `joczbox` |
| `Workspace` resources | namespaced | `joczbox` |
| Credential Secret and any Secret it references | namespaced | `joczbox` |
| Pairing Secret, pull RoleBinding | namespaced | `joczbox` |
| `HTTPRoute`, `BackendTrafficPolicy` (exposure) | namespaced, bootstrap grant | gateway namespace (`openshell-<id>`) |

There is **no ClusterRole, no ClusterRoleBinding and no cluster-scoped object
in the deploy bundle**. `test/guardrails` fails the build if one appears.

What makes this sufficient:

- `--namespace` (default `$POD_NAMESPACE`, else `joczbox`) sets
  `cache.Options.DefaultNamespaces`, so no informer ever lists outside the
  namespace. The Role and the cache scope are the same namespace by
  construction.
- Duplicate-claim detection lists `Workspace` resources in that namespace only,
  which is exactly what the Role permits.
- The agent-sandbox `Sandbox` CR is **not watched**. It lives in the gateway's
  namespace; reading it would need a second Role and a cross-namespace grant.
  The gateway API is the source of truth, and the 60 s resync bounds staleness.
- Leader election is off (one replica), so no Lease permissions are needed.
- Metrics are plain HTTP on `:8080`; protecting them with authn/authz would
  require cluster-scoped `TokenReview`/`SubjectAccessReview`, which this model
  deliberately does not grant. Restrict access with a NetworkPolicy if needed.

Cross-namespace access — hypershell, the OpenShell gateway and the optional
agent-sandbox read — is documented target by target in
[`docs/cross-namespace-access.md`](docs/cross-namespace-access.md). The short
version: hypershell and the gateway are APIs reached over the network with a
credential, so they need **no Kubernetes RBAC at all**; the sandbox CR is the only
Kubernetes object in a foreign namespace and S0 does not read it.

Two things remain cluster-scoped and are install-time, not runtime:

| Step | Why |
|---|---|
| `make install` | CustomResourceDefinition is inherently cluster-scoped. Needs cluster-admin once; `make undeploy` never removes it. |
| Nothing else | `make deploy` applies only namespaced objects, and **no ClusterRole or ClusterRoleBinding exists at runtime**. |

The opt-in sandbox grant lives in `config/cross-namespace/` and is referenced by
no kustomization, so no deploy target applies it:
`hack/grant-sandbox-read.sh <workspace-namespace>` grants `get` on `sandboxes` in
that one namespace, and a guardrail test keeps it inert and get-only.

Consequences worth knowing:

- The `joczbox` namespace must exist before `make deploy`; the bundle no longer
  ships a `Namespace` object.
- A `Workspace` created in another namespace is invisible to the operator by
  design. That is the containment boundary, not a bug.
- `--metrics-secure=true` still exists, but needs the cluster-scoped RBAC this
  deployment does not grant; do not enable it here.
- If you later enable leader election, add a namespaced Role for
  `coordination.k8s.io` Leases and an Event permission in the same namespace.

## Quick start

```sh
kubectl create namespace joczbox                  # once; must match --namespace
make install                                      # CRD (cluster-admin, once)
make deploy IMG=quay.io/example/joczbox-operator:dev   # namespaced only
kubectl apply -f config/samples/workspace_joczbox_adopt.yaml
kubectl -n joczbox get jbws joczbox -o yaml
```

The manager needs three things to reach the platform:

| Flag | Default | Meaning |
|---|---|---|
| `--hypershell-url` | empty | Platform API base URL; empty disables the adapters and reports `GatewayReachable=False` |
| `--gateway-name` | `$JOCZBOX_GATEWAY` | Platform `Gateway` name (or namespace) to resolve |
| `--credential-secret` | `joczbox/joczbox-operator-oidc` | Secret with the gateway grant (`client-id`, `client-secret`, `issuer`, `audience`, `token-endpoint`) and the optional platform grant (`platform-client-id`, `platform-client-secret`, `platform-audience`) |
| `--enable-writes` | `false` | Build the gateway write adapter. False is the read-only operator: create paths report `WritesDisabled` |
| `--gateway-base-domain` | `$JOCZBOX_BASE_DOMAIN` | Public service domain used when `spec.exposure.baseDomain` is empty |
| `--route-gateway` | empty | Gateway API **Gateway** name the exposed routes attach to (e.g. `openshell-grpc-gateway`); empty fails closed with `RouteNotConfigured` |
| `--route-gateway-namespace` | `openshift-ingress` | Namespace of that Gateway |
| `--route-section` | `grpc` | Listener section the exposed routes attach to |
| `--gateway-public-scheme` | `https` | Scheme of the published URL |
| `--gateway-public-port` | `443` | Edge port of the published URL (443 is omitted) |
| `--default-image` | `$JOCZBOX_DEFAULT_IMAGE` | Image used when the spec declares neither a digest nor a stream |
| `--provider` | `$JOCZBOX_PROVIDERS` | Gateway credential provider attached to every sandbox, in addition to `spec.providers` (repeatable; the environment form is comma-separated). Attachment is what gives the sandbox placeholders instead of the real credential |
| `--job-image` | `$JOCZBOX_JOB_IMAGE` | Seed/publish Job image (pinned by digest). Empty reports `Seeded=False` / `PublishFailed` rather than starting an unrunnable Job |
| `--publish-provider` | `$JOCZBOX_PUBLISH_PROVIDER` | Provider attached to the short-lived publish sandbox (e.g. `joczbox-forgejo-push`). Required; publishing fails closed when empty |
| `--publish-policy-profile` | `$JOCZBOX_PUBLISH_POLICY_PROFILE` | ConfigMap for the publish sandbox; default `joczbox-publish-policy` and it must omit the L4 `forgejo` rule |
| `--publish-sandbox-image` | `$JOCZBOX_PUBLISH_IMAGE` | Publish sandbox image; empty uses `--job-image` |
| `--resync` | `60s` | Periodic requeue for remote state |
| `--namespace` | `$POD_NAMESPACE`, else `joczbox` | The single namespace the operator is contained to; must match the Role and the Workspace location |

Startup discovery failure is logged and leaves `GatewayReachable=False`; the
operator keeps running and recovers on the next resync.

Writes are off by default. With `--enable-writes`, the operator creates a
sandbox for a `Workspace` that has no pin, adopts one that does, and applies
`config/bootstrap/policy-profile.yaml` as the policy it passes at create. That
ConfigMap must exist in the operator's namespace before the first create.

Every create also reads the installation's site ConfigMap and injects its
values into the sandbox environment: the hosted and lab LLM endpoints, the
embedding endpoint, and model names. The default ConfigMap is `joczbox-site`
in the operator's namespace; set `spec.siteConfigMap` to name a different one.
Copy `config/samples/joczbox_siteconfigmap.yaml`, edit the placeholder values,
apply it, and re-apply your `Workspace`. A missing or invalid site ConfigMap
sets `Valid=False` (`SiteConfigMissing` / `SiteConfigInvalid`) and creates no
sandbox; the sandbox started from an image with example placeholders reports
`Valid=False` and never silently boots with unreachable endpoints. Site
configuration is changeable only by recreating the sandbox, like the image.

Every create also carries the sandbox's credential providers: the deployment's
`--provider` set plus `spec.providers`, attached in the create request so the
sandbox receives opaque placeholders and the provider's egress policy rather
than the real credential. A sandbox adopted without a provider is converged on
the next reconcile with `sandbox provider attach`; a failure reports
`Ready=False/ProviderAttachFailed` and is retried without disturbing exposure.

Adoption of a pinned sandbox requires an ownership label. A sandbox that carries
**no** ownership markers is adopted only when the `Workspace` sets
`joczbox.kieley.io/adopt-unmarked: "true"`; without it the operator reports a
collision and names the annotation.

The operational runbook is [`docs/write-mode.md`](docs/write-mode.md). Write mode
prerequisites in brief:

1. `kubectl apply -f config/bootstrap/policy-profile.yaml` in the operator's
   namespace. A create without its policy is never attempted.
2. Grant the operator route ownership in the **gateway** namespace:
   `hack/grant-route-role.sh openshell-<gateway-id>`. The namespace is dynamic,
   so this is a bootstrap step, not part of the operator bundle.
3. The gateway's `server_sans` must include `*.<base-domain>`; exposure is not
   declared usable without it.
4. The Role allows writes on `secrets` and `rolebindings` (credentials and the
   pull grant) and `delete` on exactly those two, because the finalizer removes
   them. Sandbox, PVC and Service are never written or deleted through
   Kubernetes: those go through the gateway.

### Seed and publish

A workspace with `spec.seed.repos` materialises the repositories, the oczjflow
layout and the task context once the sandbox is `Ready`. The source is
forge-neutral:

```yaml
spec:
  seed:
    forgeURL: https://forgejo.example.com
    owner: forgejo
    repos:
      - name: joczbox-operator
        revision: main
```

The clone URL is `<forgeURL>/<owner>/example-repo.git`; the layout is always
`/sandbox/src/<org>/example-repo`. The seed Job mints a gateway CLI token from the
operator OIDC Secret, so it needs no interactive login.

Publish a validated task branch with an annotation:

```sh
kubectl -n joczbox annotate jbws legacy-workspace \
  joczbox.kieley.io/publish=joczbox-operator:task/xyz --overwrite
```

The operator starts one publish Job per annotation value. The Job downloads the
repository from the sandbox, sanitises it, refuses a default branch, a branch
with no commits ahead, a protected path, a credential shape (including one
removed later on the branch), or a failing pre-commit hook, then pushes to the
declared forge and opens the pull request through the Forgejo API. The result is
in `status.publish` (`phase`, `prURL`, `message`); `Published=True` names the PR.
A terminal result is final for that annotation value.

The write token is never injected into the workspace or the gate Job. The seed
Job reads `joczbox-forgejo-ro` and `joczbox-operator-oidc`; the gate Job reads
only `joczbox-operator-oidc`. The write token is the gateway provider
credential. Apply `config/bootstrap/publish-rbac.yaml` once.

Stage 3 moves the push credential into the gateway. With
`--publish-provider=joczbox-forgejo-push` the operator creates a short-lived
sandbox with that provider, the gate Job uploads a validated bundle, and the
operator executes the push there. The sandbox holds only
`openshell:resolve:env:…`; the gateway substitutes the real token at egress. The
publish policy (`config/bootstrap/policy-publish.yaml`) must omit the L4
`forgejo` rule. The provider profile is
`config/bootstrap/forgejo-push-profile.yaml`; importing it is a workspace-admin
hand-off. See [`docs/write-mode.md`](docs/write-mode.md#credential-relief-stage-3).

### Task workspaces

`mode: task` runs one unattended agent invocation instead of giving a person a
terminal. The operator writes a versioned payload into the workspace sandbox, the
sandbox supervisor applies the named OpenSpec change, and the operator reads a
versioned result back — it never execs into the sandbox and needs no `oc rsh`:

```yaml
spec:
  mode: task
  org: forgejo.example.com/forgejo
  seed:
    forgeURL: https://forgejo.example.com
    owner: forgejo
    repos: [{ name: example-repo, revision: main }]
  task:
    repo: example-repo
    change: add-secondary-colours
  exposure: { mode: none }
```

The branch is derived (`opsx/<change>`), the change directory must exist in the
seeded checkout, and a run that produces a commit publishes itself — no publish
annotation. `status.task` reports `phase` (`Pending`, `Running`, `Succeeded`,
`NoChanges`, `Failed`, `TimedOut`), `attempt`, `commit`, `payloadHash` and a
redacted, bounded `message`.

| Annotation | Effect |
|---|---|
| `joczbox.kieley.io/task-retry` | a new value restarts a failed or timed-out attempt in place: the supervisor resets the work tree and re-runs. Refused once the attempt reaches four. |
| `joczbox.kieley.io/publish-retry` | re-publishes after a failed or refused publish, never re-running the agent. A refused publish is `Failed(PublishRefused)` and keeps the commit. |

The operator owns the deadline (`startedAt + timeoutSeconds + 30s`), so a wedged
or unreachable sandbox still fails; the supervisor's own `timeout` normally
reports first. The task documents are
`joczbox.task/v1` and `joczbox.task-result/v1`; the contract and the failure
mapping are in
[`specs/004-task-mode-workspaces/contracts/task-api.md`](specs/004-task-mode-workspaces/contracts/task-api.md).

Task commits are authored as `joczbox task <task.runner@joczbox.kieley.io>`, so
unattended work is distinguishable from a person's in the published history. A
failure message names the retry annotation while attempt budget remains, and an
unreadable result fails at once (`Failed(InvalidResult)`) instead of waiting for
the deadline.

A change that was already published is not published twice: an open pull request
for `opsx/<change>` is reported and reused only when it tracks the same commit.
A new run of the same change is refused before the push, naming the pull
request, so a human decides whether to close it first.

The agent runs on the hosted provider the image configures
(`HOSTED_LLM_BASE_URL`, key `ENMAAS_API_KEY`); the runner selects the model with
`--model`, default `hosted/rits/deepseek-ai/DeepSeek-V4.1-Flash-1017`. The lab endpoint is shared and
is not used for unattended runs.

### Inference classes

Every workspace runs on one of two inference classes. `spec.inference` selects it;
**an absent class means `local`**, the privacy-preserving default, because local
inference cannot leak work off the installation's lab host.

| Class | Provider | Model | Egress |
|---|---|---|---|
| `local` (default) | `local-llm` | `lab/<OPENCODE_LLM_MODEL>` | the lab host on the model, image-model and embedding ports |
| `remote` | `remote-rh-enmaas` | `hosted/rits/deepseek-ai/DeepSeek-V4.1-Flash-1017` | the provider's endpoint over HTTPS, plus the lab embedding port (dewey runs locally in every class) |

The operator passes the class to the sandbox as `JOCZBOX_INFERENCE`, so the image
selects the matching model; `TASK_MODEL` still overrides it for a one-off.

Egress follows the class: the base sandbox policy no longer grants the lab host
at all, so a `remote` sandbox has no route to the lab model or image-model ports
— only to its provider and the embedding port.

The installation bounds the choice with `--allowed-inference-providers`
(default `local-llm,remote-rh-enmaas`) and may lock one class with
`--require-inference=local|remote`. The class is immutable while a sandbox
exists — provider attachment is fixed at create, so changing class means a new
sandbox. `status.inference` reports the effective class (with
`InferenceImplicit` when it was assumed) and `status.providers` lists what the
sandbox actually carries. `spec.providers` may not name an inference provider:
the class owns it, and naming one would attach both.

Both providers must exist in every OpenShell workspace scope the operator uses.
Creating one needs the workspace `admin` role, which the operator deliberately
does not have, so bootstrap is an admin step (`hack/bootstrap-providers.sh`,
credential in `joczbox-bootstrap/joczbox-enmaas`).

### Pairing link (OpenCode web login)

`hack/pairing-link.sh example-workspace` mints one, waits for the Secret, and prints
it. The manual form:

The sandbox's OpenCode service mints a one-time link on request. It **works once
and expires in five minutes**, so the operator does not rewrite it on a timer:

```sh
kubectl -n joczbox annotate jbws sandbox-1 \
  joczbox.kieley.io/pair="$(date +%s)" --overwrite
# within five minutes:
kubectl -n joczbox get secret joczbox-pairing-sandbox-1 \
  -o jsonpath='{.data.url}' | base64 -d
```

Open the printed URL in a browser against the public host
(`https://example-workspace--sandbox-1--svc.<base-domain>/`). The Secret also carries
`joczbox.kieley.io/refreshed-at` and `joczbox.kieley.io/expires-at` so the
validity window is visible without reading the value. Inside the sandbox use
`/usr/local/bin/k8s-pair`, not a bare `opencode pair`: the bare command prints
the internal `127.0.0.1:15000` URL and can spawn a second, ephemeral service.

### Deleting a workspace

A `Workspace` the operator created carries the finalizer
`joczbox.kieley.io/finalizer`. Deletion is refused until the resource carries:

```yaml
metadata:
  annotations:
    joczbox.kieley.io/confirm-delete: <resource-name>
```

With it, the operator withdraws the service, deletes the sandbox through the
gateway and verifies it is gone, removes the route objects, the pairing Secret
and the pull grant, then releases the resource. **The sandbox's PVC is
garbage-collected, so the workspace data is destroyed.** An adopted workspace has
no finalizer: deleting its `Workspace` leaves the sandbox running.

## Status at a glance

```console
$ kubectl -n joczbox get jbws
NAME      READY   PHASE   SANDBOX     AGE
joczbox   True    Ready   sandbox-1   6d
```

Conditions: `Valid` (this generation passed validation), `Deployed` (a sandbox
exists), `Ready` (the workspace is usable), `GatewayReachable` (platform and
gateway responded) and `Exposed` (the declared service is published). Each
carries `observedGeneration`. See
[`docs/crd-reference.md`](docs/crd-reference.md).

## Metrics

| Metric | Type | Meaning |
|---|---|---|
| `joczbox_workspace_reconcile_total{phase}` | counter | Reconciles by reported phase (`error` on failure) |
| `joczbox_workspace_reconcile_duration_seconds` | histogram | Reconcile latency, including remote reads |
| `joczbox_workspace_sandbox_ready{namespace,name}` | gauge | 1 when the workspace is usable, 0 otherwise; removed on deletion |
| `joczbox_workspace_exposed{namespace,name}` | gauge | 1 when the declared service is published and its route applied; removed on deletion |
| `joczbox_workspace_sandbox_create_total{outcome}` | counter | Create attempts: `created`, `collision`, `failed`, `writes_disabled` |
| `joczbox_workspace_sandbox_delete_total{outcome}` | counter | Delete attempts: `deleted`, `refused`, `failed` |
| `joczbox_workspace_seed_total{result}` | counter | Seed attempts by outcome |
| `joczbox_workspace_publish_total{result}` | counter | Publish attempts: `succeeded`, `refused`, `failed` |
| `joczbox_workspace_publish_duration_seconds` | histogram | Publish wall time |
| `joczbox_workspace_task_total{result}` | counter | Task attempts: `succeeded`, `no-changes`, `timed-out`, `model-unavailable`, `missing-change`, `agent-failed` |
| `joczbox_workspace_task_duration_seconds` | histogram | Task attempt wall time |
| `joczbox_gateway_request_duration_seconds{operation,outcome}` | histogram | Gateway latency by operation and outcome |
| `joczbox_gateway_auth_failures_total` | counter | Rejected credentials (a sustained rate means the credential is wrong) |

## Development

```sh
make generate manifests     # deepcopy + CRD + RBAC (must leave no diff)
make vet
make test                   # envtest; writes cover.out
bash hack/coverage.sh       # ratchet against hack/coverage-baseline.txt
make lint
bash hack/no-secrets.sh
bash hack/check-golden-scripts.sh   # fixture redaction and parity semantics
```

Live compatibility spike (read-only, skipped without a gateway):

```sh
OPENSHELL_COMPAT_ENDPOINT=... \
OPENSHELL_COMPAT_ISSUER=... \
OPENSHELL_COMPAT_CLIENT_ID=... \
OPENSHELL_COMPAT_CLIENT_SECRET=... \
go test ./internal/gateway -run TestLiveGatewayCompatibility -v
```

## Layout

```text
api/v1alpha1/            Workspace types, conditions and reasons
cmd/                     manager flags and wiring
internal/controller/     reconciler, validation, status helpers, metrics
internal/gateway/        read-only OpenShell adapter, renewing OIDC credential
internal/hypershell/     platform discovery and credential loading
internal/wiring/         startup construction of both adapters
config/                  kustomize: crd, rbac, manager, samples
hack/                    guardrail, coverage, secret-scan, bootstrap and golden scripts
config/verify/           optional drift-check CronJob (verify subcommand)
test/guardrails/         artifact-level read-only and single-namespace assertions
specs/001-.../           spec, plan, research, data model, contracts, tasks
docs/                    CRD reference, cross-namespace access model, shadow runbook, upstream asks
```

## Product context

Migration ladder, platform findings (routes, exposure, rollout, CRD hazards) and
the reference-operator review are in `joczbox-image/docs/`, starting at
`operator-migration.md`.
