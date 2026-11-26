# Live results — create and expose (002)

Evidence for T022: a second workspace created from one manifest by the operator
itself. Recorded 2026-11-25 against `okd` (`api.example.com`), gateway
`openshell-example`, OpenShell workspace `default`.

## Deployment

- Image `joczbox-operator@sha256:5fd48b16…` (build `joczbox-operator-11`).
- Flags: the S0 set plus `--enable-writes=true` and
  `--gateway-base-domain=gw.example.com`. `--read-only` is gone: the writer,
  not a mode flag, is the boundary.
- CRD refreshed (`make install`); `config/bootstrap/policy-profile.yaml`
  applied as ConfigMap `joczbox-sandbox-policy`.
- The live `Role` gained the declared write rules (secrets, rolebindings,
  configmaps get, imagestreams get). No ClusterRole, no delete verb.

Log line at startup:

```text
setup  external adapters ready  {"gateway": "example-gateway", "namespace": "openshell-example", "version": "0.1.10", "writes": true}
```

## The manifest

```yaml
apiVersion: joczbox.kieley.io/v1alpha1
kind: Workspace
metadata:
  name: sandbox-1
  namespace: joczbox
spec:
  org: github.com/joczbox-sandbox-1
  image:
    stream: joczbox-image
  exposure:
    mode: service
    port: 15000
    baseDomain: gw.example.com
  secrets:
    runtime: joczbox-runtime
    github: joczbox-gh
```

## What happened

| Check | Observed |
|---|---|
| Created sandbox | `sandbox-1` in `openshell-example-default` |
| Resolved image | `…/joczbox/joczbox-image@sha256:a8af12f5…` (ImageStream `latest`), reported in `status.imageDigest` |
| Policy | `version: 1` from the ConfigMap, passed at create; sandbox reports policy generation 1 |
| Ownership | The gateway record carries `joczbox.kieley.io/workspace=sandbox-1` and `app.kubernetes.io/managed-by=joczbox-operator`; a later reconcile still reports `SandboxFound`, so the create is idempotent |
| Pull grant | RoleBinding `sandbox-1-image-puller` → ClusterRole `system:image-puller` for `openshell-gateway-sandbox` in `openshell-example-default` |
| Runtime password | `joczbox-runtime` created with `OPENCODE_SERVER_PASSWORD`; unchanged across a forced reconcile |
| Pair URL | `https://default--sandbox-1--svc.gw.example.com/` on the pod, exactly the contract shape |
| Web origin | `https://default--sandbox-1--web.gw.example.com` (CORS only) |
| Reached Ready | ~60 s from apply (the sandbox itself reported ready in ~25 s in the create probe) |
| Existing workspace | `joczbox` stayed `Ready`, still adopting `sandbox-1` |
| Parity | `hack/parity-diff.sh` identical after regenerating the fixture (see below) |

## Findings recorded during the run

1. **The cache demanded ConfigMap list/watch.** Reading the policy profile
   through the cached client started a ConfigMap informer, and the Role grants
   `get` only, so the manager logged `configmaps is forbidden` and the first
   reconcile stalled with no status. The profile is now read through the same
   uncached reader as the ImageStream. The RBAC stays `get`-only.
2. **The S0 `--read-only` guard made writes unreachable.** It rejected
   `--read-only=false` at startup, so the flag and `ErrWriteModeUnsupported`
   were removed; the write adapter is the boundary.
3. **The adopted sandbox now reports two honest changes.** `Deployed` says
   `SandboxAdopted` (the sandbox has no ownership markers, so it is adopted
   because the pin asserts it), and `Valid` says `CredentialsIncomplete`
   because `joczbox-gh` is referenced but does not exist. Both are truthful and
   the golden fixture was regenerated to match. Either create `joczbox-gh` or
   drop the reference from the live workspace to clear the second.

## Left in place

`sandbox-1` and its sandbox are deliberately left running for the delete task
(T033–T035), which needs a workspace it may safely remove.

## Exposure (T028)

Image `joczbox-operator@sha256:675fcc78…`, rolled out with the same flags. The
route grant was applied first:

```console
grant-route-role: HTTPRoute/BackendTrafficPolicy granted in openshell-example (no sandbox, no cluster scope)
```

| Check | Observed |
|---|---|
| `sandbox-1` exposure | `Exposed=True/ExposureReady`; `deployed=True`, `ready=True` unchanged |
| `HTTPRoute sandbox-1-services` | Accepted=True, ResolvedRefs=True, `hostnames: [default--sandbox-1--svc.gw.example.com]` |
| `BackendTrafficPolicy sandbox-1-streaming` | Accepted=True (targetRef `sandbox-1-services`) |
| Host over HTTPS | `HTTP/2 200`, `text/html` (OpenCode web UI) |
| CORS | `access-control-allow-origin: http://127.0.0.1:15000`, the value the route injects |
| Pairing Secret | `joczbox-pairing-<name>` exists with key `url` and a `refreshed-at` annotation; the value was never printed or logged |
| Adopted workspace | `joczbox` became `Exposed=True/ExposureReady`; its existing `sandbox-1-services` route was taken over by server-side apply (same shape, ownership labels added) and `https://default--sandbox-1--svc.gw.example.com/` still answers 200 |
| Parity | identical after adding the `Exposed` condition to the fixture |

Two operational notes:

1. The gateway reports its own URL with the internal `:8080`
   (`https://…--svc.gw.example.com:8080/`). The public host is the route
   hostname on 443; the live check uses the route, not the status message.
2. The route objects carry ownership labels, not an owner reference. The
   `Workspace` is in `joczbox` and the routes in the gateway namespace, and
   garbage collection does not follow an owner across namespaces; a
   cross-namespace owner reference is invalid and the dependent is collected as
   orphaned. The `Workspace` finalizer (US4) owns deletion. Recorded as D11.

While capturing this evidence the run script printed the pairing Secret's base64
value into a local log. The log was scrubbed, the script now prints key names
only, and the Secret was deleted so the exposed link is invalid and a fresh one
was minted.

## Credentials across a recreate (T032)

The `sandbox-1` sandbox was deleted **through the operator's gateway write adapter**
(the OpenShell CLI's stored credential had expired; deleting through the writer
is also the path the operator itself uses). Deleting through Kubernetes was not
an option: the CR, PVC and Service belong to the gateway.

| Check | Observed |
|---|---|
| Sandbox before | UID `995c05ac…`, created 2026-11-25T22:15:28Z |
| Delete | `Unavailable: upstream request timeout` while completing (the documented behaviour); absence verified seconds later |
| Sandbox after | UID `70d11957…`, created 2026-11-26T01:10:27Z — a real recreate |
| Operator path | `Ready` → `Degraded` (one attempt while the delete completed) → `Pending` → `Ready`, about two minutes |
| Runtime password | identical before and after; the Secret's `resourceVersion` did not change (190131723), so it was reused, not rewritten |
| Controlled environment | `OPENCODE_SERVER_PASSWORD`, `OPENCODE_PAIR_URL`, `OPENCODE_WEB_ORIGIN` identical (the array order differs; the values do not) |
| Image digest | identical (`…joczbox-image@sha256:a8af12f5…`) |
| Exposure | `Exposed=True/ExposureReady` again; the route was untouched and the host answers `HTTP/2 200` |
| Pull grant | re-ensured on the create path; a drifted RoleBinding is repaired there |

Two consequences worth recording:

1. **Sandbox-local state does not survive.** The OpenCode database, sessions,
   pairing codes and workspace files lived on the PVC, which the gateway
   garbage-collects with the sandbox. The operator-managed credentials survive;
   the user's work does not. This is exactly why deletion needs the explicit
   confirmation annotation (US4).
2. **The pairing link is re-minted.** The old link was issued by the deleted
   service instance, so the Secret was dropped and the operator minted a fresh
   one on the next resync (01:12:28Z). A link that outlived its sandbox would be
   a dead credential.

## Confirmation-gated deletion (T035)

A fresh workspace `sandbox-2` was created by the operator, left to reach
`Ready`/`Exposed`, then deleted in two steps. The first `sandbox-1` was the victim of
two live bugs, both fixed and covered by unit tests before this run (see
"Deletion findings" below).

| Step | Observed |
|---|---|
| Create `sandbox-2` | `Ready`, `Exposed=True/ExposureReady`; finalizer `joczbox.kieley.io/finalizer`; pairing Secret, pull grant, sandbox, PVC and route all present |
| Delete, no annotation | `Ready=False/DeleteConfirmationRequired`; sandbox, route, pairing Secret and pull grant still present |
| `kubectl annotate ... confirm-delete=sandbox-2` | Workspace released within one reconcile |
| Owned objects after release | sandbox absent, PVC absent, `HTTPRoute` absent, `BackendTrafficPolicy` absent, pairing Secret absent, pull RoleBinding absent |
| Adopted workspace `joczbox` | untouched: `Ready`, `Exposed=True`, sandbox `sandbox-1` and its PVC present, route present, `https://default--sandbox-1--svc.gw.example.com/` answers 200 |

### Deletion findings

1. **A missing sandbox answers `NotFound` on withdraw.** The first delete's
   gateway call timed out while completing; the sandbox was gone on the retry,
   and `Unexpose` then failed with `NotFound` *for the sandbox*, not for the
   service. `AllowMissing` covers the service, so the delete looped with
   `DeleteFailed` and kept the finalizer. A missing sandbox now means there is
   nothing to withdraw.
2. **Owner references need `delete` on the dependent.** OpenShift's
   `OwnerReferencesPermissionEnforcement` rejected the reference with
   `cannot set an ownerRef on a resource you can't delete`. Since that permission
   is required anyway, the finalizer deletes the pairing Secret and pull grant
   explicitly instead: a released Workspace now means everything it owned is
   gone, with no garbage-collection race. `delete` is granted on exactly
   `secrets` and `rolebindings` in the operator's namespace; sandbox, PVC and
   Service remain read-only because deletion goes through the gateway.
3. The adopted workspace has no finalizer and is never deleted by the operator:
   deleting its `Workspace` would leave `sandbox-1` running, which is the
   documented adoption behaviour.

## Pairing link (follow-up)

Symptom reported after US4: opening the link from the Secret, or one printed by
a bare `opencode pair` inside the pod, failed.

| Probe | Result |
|---|---|
| Stored link from the Secret | `401 {"_tag":"UnauthorizedError","message":"Pairing link expired or already used"}` |
| Bogus code | same `401`, so the endpoint is reachable and rejects invalid codes |
| Freshly minted link (`k8s-pair`, used immediately) | `200`, body `{"token":"…"}` |
| Public root page | `200`, the web UI (assets under `/_assets/`) |
| Service inside the sandbox | `http://127.0.0.1:15000/` → 200, `/openapi.json` → 401 |
| `k8s-pair` message | "Links work once and expire in 5 minutes." |

**Cause.** The link is single-use and lives five minutes, while the operator
refreshed the Secret every thirty minutes. The stored link was therefore almost
always dead. A bare `opencode pair` inside the pod is a second trap: without the
image's XDG paths it prints the internal `127.0.0.1:15000` URL (and can spawn an
ephemeral service), which a browser cannot use.

**Fix.** The timer is gone. A link is minted when the Secret is missing and when
the Workspace carries a new `joczbox.kieley.io/pair` value; the Secret records
`refreshed-at` and `expires-at` (five minutes). Live check after the fix:
annotating `sandbox-1` minted at `11:27:44Z` with expiry `11:32:44Z`, and the link
answered `200` with a token immediately afterwards. No second service or route is
needed: the service serves the UI and the pairing endpoint on `svc`.

## P2 follow-ups (2026-11-26)

| Change | Live evidence |
|---|---|
| Adoption is opt-in for unmarked sandboxes | `joczbox` was annotated `joczbox.kieley.io/adopt-unmarked=true` before the rollout; after it, the workspace still reports `Deployed=True/SandboxAdopted`, `Ready` and `Exposed`. The negative cases (annotation absent or `"false"` → `SandboxCollision`) are envtest. |
| Policy profile validated on a new generation | `sandbox-1` was patched to `policyProfile: missing-policy`: `Valid=False/ReadFailed` naming `joczbox/missing-policy`, while `Deployed`, `Ready` and `Exposed` stayed `True` and the pod creation timestamp did not change (no recreate). Reverting the field restored `Valid=True/ValidationSucceeded`; both parity checks are identical. |
| Previous gateway namespace cleanup | envtest only: the gateway was not reprovisioned. The test seeds `status.gateway.namespace=openshell-previous`; both route objects are deleted there before the apply in the current namespace. |
| SC-002 re-check | After the P2 deploy: no `Expose` calls over 75 s, workspace resource versions unchanged, zero status writes in the second window. |

## GH_TOKEN delivery and a sandbox DNS finding (P4-6a)

A throwaway workspace (`gh-probe`) proved the environment delivery:

| Check | Result |
|---|---|
| `GH_TOKEN` in the pod | 93 bytes |
| SHA-256, pod env vs `joczbox-gh` | identical |
| Workspace | `Ready`, `Valid=True`, `Exposed=True` |
| Cleanup after confirmation | workspace, sandbox, PVC, route, pairing Secret and pull grant all absent |

Two findings came out of it:

1. **A trailing newline blocks the create.** The Secret had been written with
   `--from-file` from a decoded value that ended in `\n`; GitHub accepted the
   token but the gateway rejected the environment with
   `InvalidArgument: spec.environment contains newline or carriage return`. The
   Secret was rewritten without it, and the operator now trims credential values
   and refuses a multi-line value with a `ValidationFailed` naming the Secret and
   key (never the value).
2. **No sandbox can resolve a hostname.** `sandbox-1`, `sandbox-1` and `gh-probe` all
   run with `dnsPolicy: None`, `nameservers: ["127.0.0.53"]`, and nothing listens
   on `127.0.0.53:53` (no systemd-resolved in the pod). `curl`, `git` and `gh`
   all fail with "could not resolve host"; `curl --resolve api.github.com:443:
   <ip>` times out too. GitHub egress is therefore unusable from inside any
   sandbox, independent of the token. The historical egress verification used the
   lab IP `10.0.0.20`, which needs no DNS, so the hostname rules were never
   exercised. This is a sandbox runtime/image issue (OpenShell boundary / agent
   sandbox), not the operator; it needs a working resolver or dnsPolicy upstream
   before `gh` can be verified in-sandbox.

## Write-path drift check (P4-2)

The `verify` CronJob now runs `--all` against the same image as the operator and
checks every workspace: exposure, route existence and `Accepted`/`ResolvedRefs`,
the finalizer invariant, the policy version, and the pairing metadata (an expired
link is a warning; broken metadata is a failure). `--check-host` stays opt-in.

```text
verify: ok gateway=example-gateway namespace=openshell-example ... sandboxes=2
verify: workspace sandbox-1: exposure=exposed route=ok finalizer=true policy=1 pairing=stale
verify: warning workspace=sandbox-1: pairing link has expired; mint a new one with joczbox.kieley.io/pair
verify: workspace joczbox: exposure=exposed route=ok finalizer=false policy=1 pairing=ok
verify: 2 workspace(s), 0 failure(s), 1 warning(s)
job complete: True
```

The first run failed on `joczbox` with `pairing=invalid`: that Secret predated the
`expires-at` annotation. Deleting it let the operator mint a fresh link with the
full metadata, and the next run completed. This is the intended distinction: a
stale link is routine, missing metadata is drift.
