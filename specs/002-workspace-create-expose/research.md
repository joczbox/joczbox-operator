# Phase 0 Research — Create and expose a workspace

Everything below was measured on the live `okd` cluster on 2026-11-25 with the
operator's own gateway credential (`openshell-user`). Nothing here is inferred
from documentation.

## Measured facts

| # | Fact | Evidence |
|---|---|---|
| R1 | `Sandboxes().Create(workspace, name, spec)` accepts image, command, restart policy, `Policy` (filesystem/landlock/network) and labels | throwaway `s0-probe-create` reached `Ready` in ~25 s with `policyPresent=true` |
| R2 | Create-time service exposure is accepted and returns the hostname | `serviceURLs=[svc:https://default--s0-probe-create--svc.gw.example.com:8080/]` |
| R3 | Creating a sandbox with an existing name returns `AlreadyExists`; the call is authorized | authorization probe |
| R4 | Stop/start/delete sandbox and expose/delete service are authorized | no-op probes returned `NotFound` on missing objects, not `PermissionDenied` |
| R5 | Workspace membership and sandbox-template creation are **admin-only** | `AddMember → PermissionDenied`, `Create template → PermissionDenied` |
| R6 | The gateway does **not** create the public route; the HTTPRoute and BackendTrafficPolicy must be written in the gateway namespace | `httproute/sandbox-1-services` exists only because `apply.sh` rendered it; the probe's host had no route |
| R7 | The service URL returned by the gateway carries the internal `:8080`; the public route listens on 443 | service `svc`: `domain=true`, `authorizationMode=1`, `url=…:8080/` |
| R8 | A first delete can time out while completing; a retry returns success and the object is gone | cleanup probe: `Unavailable: upstream request timeout`, then `delete attempt 1: err=<nil>`, `sandbox is gone` |
| R9 | There are no sandbox templates; the only OpenShell workspace is `default` | `SandboxTemplates.ListAll → null`, `Workspaces → [default/Active]` |
| R10 | `SandboxSpec` has no storage field; the live PVC is 2 Gi on `lvms-vg-md127-1`; sandbox pods have no resource requests | live sandbox spec, PVC, pod |
| R11 | Image pull is a RoleBinding in the image namespace to `system:serviceaccount:<gateway-ns>-example-workspace:openshell-gateway-sandbox` | puller RoleBindings present; SA exists in both namespaces |
| R12 | Credentials arrive as environment values at create; the runtime password is otherwise generated inside the sandbox and captured from `/sandbox/tokens.env` | `create-sandbox.sh`, `capture-runtime-secret.sh`, live env keys |
| R13 | The pairing link comes from `Exec` `/usr/local/bin/k8s-pair`; `OPENCODE_PAIR_URL` must be the public `--svc` host set at create | `pair.sh`, live env |
| R14 | The gateway's `server_sans` includes `*.gw.example.com`; the change is Helm-managed and may be dropped on upgrade | `openshell-gateway-config` |
| R15 | The gateway record gives namespace, endpoint, version; the workspace namespace is `<gateway-ns>-example-workspace` | live record and namespaces |

## Decisions

### D1 — Writes live behind a separate interface

**Decision.** A `gateway.Writer` interface, constructed only when
`--enable-writes` is set. The read-only `Gateway` interface is unchanged.

**Why.** S0's guarantee is structural. Reusing one interface for reads and writes
would make "read-only" a flag, not a property. **Alternative rejected:** adding
methods to `Gateway` and gating them at call sites.

### D2 — The gateway-namespace route grant is namespaced

**Decision.** A `Role`/`RoleBinding` in the discovered gateway namespace for
`httproutes` and `backendtrafficpolicies`, installed by the bootstrap.

**Why.** The route's backend is the `openshell-gateway` Service in that
namespace; routes cannot live elsewhere. Scoping to two resource kinds keeps it
least privilege. **Alternative rejected:** a ClusterRole (violates the model) or
asking the gateway to create routes (not supported today; an upstream ask).

### D3 — Policy profile is a ConfigMap in the project namespace

**Decision.** `spec.policyProfile` names a ConfigMap (default
`joczbox-sandbox-policy`) whose data is the existing policy YAML; the operator
maps it to the SDK policy type.

**Why.** The SDK has no YAML parser and `PolicyInterface` has no `Set`; the
create call takes the structured policy, so the profile must be available at
create. A ConfigMap keeps the source of truth reviewable. **Alternative
rejected:** embedding the policy in the operator (unreviewable) or waiting for
`EgressPolicy` (plan 0003).

### D4 — Image resolution order

**Decision.** `spec.image.digest` → `spec.image.stream` (ImageStream in
`joczbox`) → `--default-image`.

**Why.** Digests are reproducible; streams are convenient; a default keeps the
first run simple. Reading the ImageStream needs only namespaced `get`.

### D5 — Name semantics

**Decision.** Empty `spec.sandbox.name` = create `<cr-name>`. A set pin remains
adoption-only; set-but-missing is an error. A same-name sandbox without our
ownership label is a collision unless the Workspace opts in with
`joczbox.kieley.io/adopt-unmarked: "true"` (see D12).

**Why.** The S0 contract already treats a pin as an assertion about an existing
sandbox. Creating on a set pin would make "missing is an error" untestable and
turn a typo into a new sandbox.

### D6 — Pairing link is a Secret

**Decision.** `joczbox-pairing-<name>` holds a one-time URL minted when the
sandbox becomes ready and whenever the `Workspace` carries a new
`joczbox.kieley.io/pair` value. It is never refreshed on a timer.

**Why.** The URL grants a session; it must not be in status or logs. A Secret is
the smallest mechanism; the relay (0004) removes the need. The service mints
links that work once and expire in five minutes (measured), so a periodic
refresh is either too slow (a dead link, which is what the first implementation
shipped: thirty-minute refresh against a five-minute TTL) or needlessly churns
a single-use credential. On-demand minting matches the lifetime.

### D7 — Conditions

**Decision.** Keep `Valid`/`Deployed`/`Ready`/`GatewayReachable`, add `Exposed`;
policy remains `status.policyVersion`.

**Why.** Exposure is a user-visible axis distinct from readiness (a sandbox can
be ready and unreachable). **Alternative rejected:** a condition per gateway
object (condition sprawl).

### D8 — Delete is confirmation-gated

**Decision.** Finalizer plus `joczbox.kieley.io/confirm-delete: "<name>"`; delete
the service first, then the sandbox with `AllowMissing` and retries; verify
absence before releasing the finalizer.

**Why.** R8 shows deletes can time out while completing, and sandbox deletion
garbage-collects the PVC (verified in S0). A naive delete would either strand a
finalizer or destroy data on a typo.

### D9 — Writes are one-way until plan 0003

**Decision.** This increment creates with a policy profile and does not change a
running sandbox's policy. Live policy changes (`EgressPolicy`, CLI fallback) and
rollout are plan 0003.

**Why.** They need different inputs and a different risk profile; bundling them
would delay the first usable workspace.

### D10 — Storage and capacity

**Decision.** Accept the 2 Gi gateway default; `spec.size` stays reported-only.

**Why.** R10: there is no per-sandbox size field. The operator cannot promise a
size it cannot set.

### D11 — Route objects carry labels, not owner references

**Decision.** The `HTTPRoute` and `BackendTrafficPolicy` in the gateway namespace
carry ownership labels (`joczbox.kieley.io/workspace`, `joczbox.kieley.io/sandbox`,
`app.kubernetes.io/managed-by`) and are deleted by the `Workspace` finalizer. They
have no owner reference.

**Why.** Kubernetes garbage collection does not follow an owner into another
namespace, and a cross-namespace owner reference is invalid: the dependent is
collected as orphaned while its owner is alive. The original design said "owner
reference to the Workspace" without accounting for the namespace split; the
objects live in the gateway namespace and the `Workspace` in the operator's. The
labels keep the ownership decidable, and the finalizer (US4) owns deletion.
Server-side apply with field manager `joczbox-operator` still prevents drift.

The same-namespace dependents (pairing Secret, pull RoleBinding) are also
deleted explicitly by the finalizer rather than through an owner reference.
OpenShift's `OwnerReferencesPermissionEnforcement` requires `delete` on the
dependent to set an owner reference at all, so the reference buys nothing over
an explicit delete, and an explicit delete is verifiable in the same reconcile
that releases the resource. `delete` is therefore granted on exactly those two
kinds in the operator's namespace; the workload kinds remain read-only.

### D12 — Adopting an unmarked sandbox is opt-in

**Decision.** A pinned sandbox with no ownership markers is adopted only when the
`Workspace` carries `joczbox.kieley.io/adopt-unmarked: "true"`. Absent or any
other value is a collision, and the message names the annotation.

**Why.** The spec's FR-002 and its edge case refuse to adopt a sandbox the
operator does not own. The legacy `sandbox-1` predates the ownership labels and
must stay adoptable, but hardcoding that name would be worse than an explicit
per-workspace assertion. The annotation is local to the Workspace, auditable,
and does not require mutating the sandbox. The live workspace is annotated
before the behaviour is deployed.

### D13 — Reprovisioning cleans the previous namespace

**Decision.** When the discovered gateway namespace changes, the operator deletes
its `HTTPRoute` and `BackendTrafficPolicy` from the previous namespace before
applying them in the new one.

**Why.** The route objects live beside the gateway, so they do not follow a
reprovisioned gateway on their own. Leaving the old route behind can leave two
objects claiming the same hostname. The previous namespace is read from
`status.gateway.namespace` before it is overwritten, so no extra state is needed.

## Open items resolved by this plan

- Which identity may write: the existing `openshell-user` (R3/R4). No new gateway
  role, no admin credential.
- Where routes live: the gateway namespace (R6), via a bootstrap grant.
- How policy reaches a new sandbox: at create (R1), not by a later apply.
- How the pairing link is surfaced: a Secret (D6), not status.
- Whether templates are used: no templates exist (R9); the create spec is
  explicit.

## Assumptions carried into the design

- The gateway's service wildcard is installed (R14) and checked before exposure
  is declared usable.
- One OpenShell workspace (`default`) hosts all organization sandboxes.
- Sandbox pods have no resource requests; capacity is an operational check, not
  an operator decision.
