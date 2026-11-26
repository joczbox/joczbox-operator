# Phase 1 Data Model — Create and expose a workspace

Extends the `Workspace` v1alpha1 from `001-workspace-operator-s0`. Existing
fields keep their meaning; additions are marked **new**.

## spec

| Field | Type | Rules | Change |
|---|---|---|---|
| `org` | string | required; last segment SHOULD equal `metadata.name` | unchanged |
| `sandbox.name` | string | **adoption only**: set = adopt, missing = error; empty = create `<cr-name>` | semantics clarified |
| `image.stream` | string | ImageStream name in `joczbox`; used when `digest` is empty | unchanged field, new resolution |
| `image.digest` | string | pinned `sha256:…`; wins over `stream` | unchanged field, new precedence |
| `size` | string | reported only; storage is the gateway default | unchanged |
| `exposure.mode` | `service` \| `none` | default `service` | now acted on |
| `exposure.port` | int 1–65535 | default 15000 | now acted on |
| **`exposure.baseDomain`** | string | public service domain, e.g. `gw.example.com`; default from `--gateway-base-domain` | **new** |
| **`exposure.serviceName`** | string | default `svc` | **new, optional** |
| **`policyProfile`** | string | ConfigMap in `joczbox`, default `joczbox-sandbox-policy` | **new** |
| `egressPolicyRefs` | []string | reported only until plan 0003 | unchanged |
| `secrets.runtime` | string | Secret with `OPENCODE_SERVER_PASSWORD`; generated when absent | now acted on |
| `secrets.github` | string | Secret with `GH_TOKEN`; optional | now acted on |

Validation: `baseDomain` must be a DNS suffix; `policyProfile` must name an
existing ConfigMap when creation is attempted; `image.digest` must be a digest
when set.

## status

| Field | Meaning | Change |
|---|---|---|
| `phase` | `Pending`/`Ready`/`Degraded`/`Stopped` | unchanged |
| `sandboxName` | adopted or created sandbox | unchanged |
| `gateway` | `{name, namespace, endpoint, address, version, reachable}` | unchanged |
| `exposedServices` | gateway-reported endpoints (verbatim URL) | unchanged |
| `policyVersion` | observed policy version | unchanged |
| **`imageDigest`** | resolved digest actually used at create | **new** |
| `boundSpec` / `boundGeneration` | last validated spec | unchanged |
| `observedGeneration` | generation reflected by `phase` | unchanged |
| `conditions` | `Valid`, `Deployed`, `Ready`, `GatewayReachable`, **`Exposed`** | **new condition** |

### Exposed condition

| Status | Reason | Meaning |
|---|---|---|
| True | `ExposureReady` | gateway service exists and the owned route is applied |
| False | `ExposureDisabled` | mode `none`, or the write path is disabled |
| False | `GatewayExposeFailed` | the gateway call failed (transient) |
| False | `RouteNotApplied` | the gateway service exists but the route/policy apply failed |
| False | `BaseDomainMissing` | no base domain configured |

## Annotations, labels, finalizer

| Object | Key | Meaning |
|---|---|---|
| `Workspace` | `joczbox.kieley.io/confirm-delete: "<name>"` | required before deletion |
| `Workspace` | `joczbox.kieley.io/reconcile` | unchanged trigger |
| `Workspace` | `joczbox.kieley.io/pair: <nonce>` | asks for a fresh one-time pairing link |
| created sandbox | label `app.kubernetes.io/managed-by: joczbox-operator` | ownership |
| created sandbox | label `joczbox.kieley.io/workspace: <name>` | ownership |
| `Workspace` | annotation `joczbox.kieley.io/adopt-unmarked: "true"` | required to adopt a pinned sandbox that carries no ownership markers; absent means false |
| `Workspace` | finalizer `joczbox.kieley.io/finalizer` | added when the first create is attempted; removed after verified deletion |
| `HTTPRoute` / `BackendTrafficPolicy` | labels `joczbox.kieley.io/workspace` and `joczbox.kieley.io/sandbox` | ownership; deleted by the `Workspace` finalizer. A cross-namespace owner reference is invalid: the objects live in the gateway namespace |
| `joczbox-pairing-<name>` Secret | annotations `joczbox.kieley.io/refreshed-at`, `joczbox.kieley.io/expires-at`, `joczbox.kieley.io/pair-request` | when the one-time link was minted, when it expires (five minutes), and the request value that produced it |

## Secrets and grants

| Object | Namespace | Content | Owner |
|---|---|---|---|
| `joczbox-runtime` | `joczbox` | `OPENCODE_SERVER_PASSWORD` (generated once) | operator |
| `joczbox-gh` | `joczbox` | `GH_TOKEN` (referenced) | platform |
| `joczbox-pairing-<name>` | `joczbox` | `url` (one-time pairing link) | operator; deleted by the finalizer |
| RoleBinding `<name>-image-puller` | `joczbox` | `system:image-puller` → `system:serviceaccount:<sandbox-ns>:openshell-gateway-sandbox` | operator; deleted by the finalizer |
| Role `<name>-routes` (bootstrap) | gateway namespace | `httproutes`, `backendtrafficpolicies` | platform/bootstrap |

## State transitions

```text
(none) --create CR, no pin--> Pending
(none) --create CR, pin set--> adopt (ownership label, or unmarked with adopt-unmarked=true) | collision
Pending --validated--> boundSpec; ensure password + pull grant
Pending --sandbox absent--> CreateSandbox --> Deployed (provisioning)
Deployed --sandbox Ready--> Ready
Ready --exposure mode service--> Expose + apply route --> Exposed=True
Exposed=True --exposure removed--> Unexpose + delete route --> Exposed=False
any --gateway namespace changed--> delete routes in the previous namespace, apply in the new one
Ready|Degraded --delete without confirmation--> unchanged (Ready=False/DeleteConfirmRequired?)
Ready|Degraded --delete with confirmation--> deleting: unexpose, delete sandbox (retry, verify), delete route/streaming, delete pairing Secret and pull grant, release finalizer
```

Deletion without confirmation is reported on `Ready` (`False`, reason
`DeleteConfirmationRequired`) and changes nothing else.

## Invariants

- Never create when `sandbox.name` is set. Never adopt a sandbox labeled for
  another workspace or operator; an unmarked sandbox requires the explicit
  `adopt-unmarked` opt-in.
- Never write outside `joczbox` and the gateway namespace's two route kinds.
- Never delete the `Sandbox` CR, PVC or Service through the Kubernetes API; the
  gateway owns them.
- Never place a credential value or a pairing URL in status, events or logs.
- A failed validation preserves the running workspace and `boundSpec`.
