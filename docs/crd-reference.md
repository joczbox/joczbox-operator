# `Workspace` CRD reference (v1alpha1)

Group `joczbox.kieley.io`, kind `Workspace`, short name `jbws`, namespaced. One
resource per organization workspace; the sandbox is an instance it references.

## spec

| Field | Type | Required | Notes |
|---|---|---|---|
| `org` | string | yes | Full organization path, e.g. `github.com/joczbox`. Its last segment should equal `metadata.name`. Immutable. |
| `sandbox.name` | string | no | Pins an existing sandbox (adoption). Missing sandbox is an error, never a create. Changing it on a live workspace needs the confirmation annotation. |
| `image.stream` / `image.digest` | string | no | Reported only in S0. |
| `size` | string | no | Reported only in S0. |
| `exposure.mode` | `service` \| `none` | no | Default `service`. Reported only in S0. |
| `exposure.port` | integer 1–65535 | no | Default `15000`. Reported only in S0. |
| `egressPolicyRefs` | []string | no | Reported only in S0. |
| `secrets.runtime` / `secrets.github` | string | no | Secret **names**; values never appear in the resource or status. |

When `sandbox.name` is empty the reported sandbox is the resource name.

## status

| Field | Meaning |
|---|---|
| `phase` | `Pending`, `Ready`, `Degraded` or `Stopped`, derived from the conditions and the sandbox phase. Preserved across a gateway outage. |
| `sandboxName` | The observed sandbox (pinned name or resource name). |
| `gateway` | `{name, namespace, endpoint, address, version, reachable}`. `endpoint` is the platform's published address (`grpcs://host:443`); `address` is the `host:port` the operator dials. |
| `exposedServices` | `[{name, port, url}]`, ordered by name. `url` is the gateway's own service URL verbatim (it may carry an internal port, e.g. `:8080`); the routed URL is a later increment's concern. |
| `policyVersion` | Highest policy version observed for the sandbox. |
| `boundSpec` / `boundGeneration` | The last spec that passed validation, and its generation. Never overwritten by a rejected spec. |
| `observedGeneration` | The generation `phase` describes. |
| `conditions` | See below. |

## Conditions

| Type | Question | False means |
|---|---|---|
| `Valid` | Did this generation pass validation? | The spec is wrong (or a move is unconfirmed). The running workspace is untouched. |
| `Deployed` | Does a sandbox exist for this workspace? | `SandboxNotFound`: the pinned sandbox is gone. |
| `Ready` | Is the workspace usable? | Sandbox not ready, stopped, terminating, not found, or claimed twice. |
| `GatewayReachable` | Can the platform and gateway be read? | `GatewayUnreachable` (retry on resync) or `GatewayUnauthenticated` (retry in 30 s with a new token). |

Reasons: `ValidationSucceeded`, `ValidationFailed`, `SandboxMoveUnconfirmed`,
`SandboxFound`, `SandboxNotFound`, `SandboxNotReady`, `SandboxStopped`,
`SandboxTerminating`, `DuplicateClaim`, `GatewayReady`, `GatewayUnreachable`,
`GatewayUnauthenticated`, `ReadFailed`, `Reconciled`.

## Annotations

| Annotation | Effect |
|---|---|
| `joczbox.kieley.io/reconcile` | Changing its value triggers a reconcile. Never written by the operator. |
| `joczbox.kieley.io/confirm-move: <new-sandbox>` | Required before `spec.sandbox.name` may change on a live workspace. Must name the new sandbox exactly. |

## State behaviour

| From | Event | Result |
|---|---|---|
| — | create | `Pending`, then `Ready` once the gateway and sandbox answer. |
| `Ready` | gateway unreachable | `GatewayReachable=False`; `phase`, `Deployed` and `Ready` keep their last values. |
| `Ready` | credential rejected | `GatewayUnauthenticated`, retry in 30 s, then `True` again after renewal. |
| `Ready` | pinned sandbox missing | `Deployed=False`, `Ready=False`, `SandboxNotFound`, phase `Degraded`. Nothing is created. |
| `Ready` | second workspace claims the sandbox | both `Ready=False`, `DuplicateClaim`, phase `Degraded`. |
| `Ready` | invalid new spec | `Valid=False`; `phase`, `Deployed`, `Ready`, `boundSpec` preserved. |
| any | delete | Nothing is deleted; there is no finalizer. |

## Example

```yaml
apiVersion: joczbox.kieley.io/v1alpha1
kind: Workspace
metadata:
  name: joczbox
  namespace: joczbox
spec:
  org: github.com/joczbox
  sandbox:
    name: sandbox-1
  exposure:
    mode: service
    port: 15000
  secrets:
    runtime: joczbox-runtime
    github: joczbox-gh
```
