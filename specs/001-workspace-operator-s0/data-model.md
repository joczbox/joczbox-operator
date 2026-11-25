# Phase 1 Data Model: Read-only Workspace Operator (S0)

## Workspace (custom resource, `joczbox.kieley.io/v1alpha1`)

Namespaced. The CR is the durable identity of an organization workspace; the
sandbox is an instance it references.

### spec

| Field | Type | Required | Rules |
|---|---|---|---|
| `org` | string | yes | Full organization path, e.g. `github.com/joczbox`; last segment SHOULD equal `metadata.name` |
| `sandbox.name` | string | no | Pins an existing sandbox (adoption). When set, a missing sandbox is an error, never a create |
| `image.stream` | string | no | Image stream name for later increments; reported only in S0 |
| `image.digest` | string | no | Optional pin; reported only in S0 |
| `size` | string | no | Requested workspace size; reported only in S0 |
| `exposure.mode` | enum(`service`,`none`) | no | Default `service`; reported only in S0 |
| `exposure.port` | integer | no | Service port, default 15000; reported only |
| `egressPolicyRefs` | []string | no | Reported only in S0 |
| `secrets.runtime` / `secrets.github` | string | no | Secret **names**, never values |

Immutability: `sandbox.name` is immutable except via a confirmed move (see
state transitions). `org` is immutable.

### status

| Field | Type | Meaning |
|---|---|---|
| `phase` | enum | `Pending`, `Ready`, `Degraded`, `Stopped` derived from the source conditions |
| `sandboxName` | string | The observed sandbox instance (pinned name or CR name) |
| `gateway` | object | `{name, namespace, endpoint, version, reachable}` from the Gateway record |
| `exposedServices` | []object | `{name, port, url}` observed from the gateway |
| `policyVersion` | integer | Current policy version observed from the gateway |
| `boundSpec` | object | Last validated spec + `generation` (firewall) |
| `conditions` | []metav1.Condition | See below |
| `observedGeneration` | integer | Generation reflected by `phase` |

### Conditions

| Type | Question it answers | Set by |
|---|---|---|
| `Valid` | Did this generation pass validation? | spec validation |
| `Deployed` | Does a spec (possibly older) match what is running? | remote comparison |
| `Ready` | Is the workspace usable? | combined operational state |
| `GatewayReachable` | Can the gateway and platform API be reached and authenticated? | remote reads |

Each condition carries `observedGeneration`. The gap between `Valid` and
`Deployed` is the user-visible signal (reference-operator convention). A failed
validation preserves `Deployed` and `boundSpec` so the running workspace is
never disturbed.

## Observed entities (read-only in S0)

| Entity | Source | Attributes used |
|---|---|---|
| Sandbox | OpenShell gateway (`ai-openshell/sdk-go`) | name, phase, conditions, policy version, labels |
| Sandbox CR | `agents.x-k8s.io/v1beta1` | **Not read in S0.** It lives in the gateway namespace and the operator is contained to one project namespace; the gateway API carries the same state. Revisit only with a second namespaced grant. |
| Service endpoint | gateway `Services().ListAll` | service name, target port, URL, authorization mode |
| Gateway record | hypershell API | namespace, endpoint, version, phase |
| Credential | hypershell `OpenShellGatewayServiceAccount` | client id/secret/issuer/audience/token endpoint (used by the adapter, never in status) |

## State transitions (S0, read-only)

```text
(none) --create CR--> Pending
Pending --gateway reachable + sandbox found--> Ready
Ready --gateway unreachable--> Degraded (last phase preserved in status.phase? see rules)
Ready --sandbox missing while pinned--> Degraded (SandboxNotFound)
Ready --validation failure--> Valid=False, Deployed/Ready preserved
Degraded --recovery--> Ready
```

Rules:

1. `phase` is derived; it is never set from speculation. When the gateway is
   unreachable, `GatewayReachable=False` and the last observed `phase` is
   preserved (no flapping to `Unknown`).
2. A pinned sandbox that is missing yields `SandboxNotFound` and waits for a
   human; the operator never creates a differently named sandbox.
3. Two CRs claiming one sandbox yield `DuplicateClaim` on both, and neither is
   `Ready`.
4. No transition mutates the gateway, sandbox, exposure or policy.

## Validation rules

- `org` required and non-empty; last path segment SHOULD equal `metadata.name`.
- `sandbox.name`, when set, must be a valid DNS label.
- `exposure.port`, when set, must be a valid TCP port.
- Changing `sandbox.name` on a live CR requires annotation
  `joczbox.kieley.io/confirm-move` naming the new sandbox.
- Deleting a CR does nothing in S0 (no finalizer); later increments add the
  confirmation gate.
