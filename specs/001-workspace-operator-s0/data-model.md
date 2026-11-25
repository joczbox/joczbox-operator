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
| `gateway` | object | `{name, namespace, endpoint, address, version, reachable}`. `endpoint` is the platform's published URL; `address` is the dial target derived from it. |
| `exposedServices` | []object | `{name, port, url}` observed from the gateway. `url` is reported verbatim; the operator does not rewrite the port to the routed listener. |
| `policyVersion` | integer | Current policy version observed from the gateway |
| `boundSpec` | object | Last validated spec + `generation` (firewall) |
| `conditions` | []metav1.Condition | See below |
| `observedGeneration` | integer | Generation reflected by `phase` |

### Conditions

| Type | Question it answers | Set by |
|---|---|---|
| `Valid` | Did this generation pass validation? | spec validation |
| `Deployed` | Does a sandbox exist for this workspace? | remote read |
| `Ready` | Is the workspace usable? | combined operational state |
| `GatewayReachable` | Can the gateway and platform API be reached and authenticated? | remote reads |

Each condition carries `observedGeneration`. The gap between `Valid` and
`Deployed` is the user-visible signal (reference-operator convention): `Valid`
answers for the *declared* generation, `Deployed` for the *running* sandbox. A
failed validation therefore writes `Valid=False` at the new generation and
leaves `Deployed`, `Ready`, `phase` and `boundSpec` describing the last accepted
one; `status.observedGeneration` stays at `boundGeneration` so the gap is
explicit. A missing sandbox sets both `Deployed=False` and `Ready=False` with
`SandboxNotFound`.

`phase` is derived, not guessed: `Ready` when `Ready` is true; `Stopped` for a
suspended/stopped sandbox; `Pending` while provisioning, terminating or before
adapters exist; `Degraded` for a missing sandbox, a duplicate claim, an error
sandbox or a rejected credential. A gateway outage preserves the last value.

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
Pending --gateway reachable + sandbox Ready--> Ready
Pending --gateway unreachable + sandbox unknown--> Pending (GatewayReachable=False)
Ready --gateway unreachable--> Ready (phase preserved; GatewayReachable=False)
Ready --credential rejected--> Ready (phase preserved; GatewayUnauthenticated, retry 30s)
Ready --sandbox missing while pinned--> Degraded (SandboxNotFound)
Ready --sandbox suspended/stopped--> Stopped
Ready --second CR claims the sandbox--> Degraded (DuplicateClaim, both claimants)
Ready --validation failure--> Valid=False; Deployed/Ready/phase/boundSpec preserved
Degraded|Stopped --recovery--> Ready
```

Rules:

1. `phase` is derived; it is never set from speculation. When the gateway is
   unreachable, `GatewayReachable=False` and the last observed `phase` is
   preserved (no flapping to `Unknown`).
2. A pinned sandbox that is missing yields `SandboxNotFound` and waits for a
   human; the operator never creates a differently named sandbox.
3. Two CRs claiming one sandbox yield `DuplicateClaim` on both, and neither is
   `Ready`. Claim detection lists `Workspace` resources in the operator's
   namespace only: the CR is namespaced and one installation owns one namespace,
   which is also exactly what its `Role` permits. A claim outside that namespace
   is invisible by design.
4. No transition mutates the gateway, sandbox, exposure or policy.

## Validation rules

- `org` required and non-empty; last path segment SHOULD equal `metadata.name`.
- `sandbox.name`, when set, must be a valid DNS label (max 63 characters).
- `exposure.port`, when set, must be a valid TCP port.
- Changing `sandbox.name` on a live CR requires annotation
  `joczbox.kieley.io/confirm-move: <new-name>`; without it the generation is
  rejected with `SandboxMoveUnconfirmed` and the running workspace is untouched.
- Deleting a CR does nothing in S0 (no finalizer); later increments add the
  confirmation gate.
- The CR must live in the operator's namespace (`--namespace`, default
  `joczbox`): the manager cache is scoped there, so a CR elsewhere is invisible.
