# Feature Specification: Read-only Workspace Operator (S0)

**Feature Branch**: `001-workspace-operator-s0`

**Created**: 2026-11-24

**Status**: **Delivered — shadow-verified 2026-11-25.** Evidence, platform
bootstrap and findings: [shadow-results.md](./shadow-results.md).

**Input**: User description: "Read-only Workspace operator: declare a joczbox organization workspace as a Kubernetes custom resource and report its live state from the OpenShell gateway and the hypershell API without mutating anything (shadow mode)."

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Trustworthy read-only status (Priority: P1)

A platform operator needs to answer "what is the state of this workspace?" from
Kubernetes alone, without running the OpenShell CLI or reading gateway logs, and
must be able to trust the answer enough to automate on it.

**Why this priority**: Every later increment (exposure, credentials, lifecycle,
rollout) builds on a correct, cheap status read. If the reported state is wrong
or opaque, the operator cannot be adopted at all.

**Independent Test**: Deploy the operator, create one workspace resource that
names the live sandbox, and confirm the reported phase, endpoint, gateway
version and conditions match a hand-captured baseline, twice in a row.

**Acceptance Scenarios**:

1. **Given** a deployed operator and a workspace resource naming an existing
   sandbox, **When** the resource is read, **Then** the reported phase is
   `Ready`, the exposed service endpoint is listed, and the status and
   conditions explain gateway reachability, sandbox presence, policy state and
   exposure.
2. **Given** the same resource, **When** it is reconciled twice with no
   underlying change, **Then** the second report is identical to the first.
3. **Given** the gateway becomes unreachable, **When** the resource is read,
   **Then** a gateway-reachability condition is `False` and the last known
   phase is preserved rather than flapping to an unknown value.
4. **Given** the gateway credential expires, **When** the next reconcile runs,
   **Then** the credential is renewed automatically and the reachability
   condition returns to `True` without restarting the operator.
5. **Given** two workspace resources name the same sandbox, **When** both
   reconcile, **Then** both report a duplicate-claim condition and neither
   reports a healthy state.

---

### User Story 2 - Provably safe shadow mode (Priority: P1)

A platform operator needs to run this first increment beside the existing shell
workflow and be certain it changes nothing in the cluster or the gateway.

**Why this priority**: The operator is being introduced next to a working,
hand-driven system. A read-only increment that cannot mutate anything is the
only way to gather trust and evidence without risking the live workspace.

**Independent Test**: Deploy with the shipped permissions, run a full smoke
cycle, and confirm from the audit trail that the operator performed no create,
update, patch or delete against any resource except the status of its own
resource.

**Acceptance Scenarios**:

1. **Given** the operator's service account, **When** its permissions are
   inspected, **Then** it holds no write verb on any workload resource.
2. **Given** a full reconcile cycle, **When** the audit trail is inspected,
   **Then** there are zero writes other than status updates on the workspace
   resource.
3. **Given** the operator is stopped, **When** the workspace is inspected,
   **Then** nothing about the sandbox, its exposure or its policy has changed.

---

### User Story 3 - Declared workspace convergence (Priority: P2)

A platform operator declares a workspace (organization, image, exposure,
egress, credentials) in one resource and the system converges the gateway and
cluster to it, with re-declaring an unchanged workspace causing no action.

**Why this priority**: This is the actual destination of the migration, but it
depends on the read-only contract and on the incremental steps that follow it.

**Independent Test**: Not delivered by this increment. Covered by later
increments after the read-only contract is proven.

**Acceptance Scenarios**:

1. **Given** a declared workspace, **When** it is applied, **Then** the
   workspace becomes usable with the declared exposure and credentials.
2. **Given** an unchanged declared workspace, **When** it is applied again,
   **Then** no gateway or cluster mutation occurs.

---

### User Story 4 - Second-organization onboarding (Priority: P3)

A platform operator onboards another organization by adding one manifest and
issuing one access token, with no manual commands inside a sandbox.

**Why this priority**: Multi-org breadth is the platform goal, but it is only
meaningful after a single organization is fully declarative.

**Independent Test**: Not delivered by this increment.

**Acceptance Scenarios**:

1. **Given** a second organization, **When** its workspace manifest is applied
   and a pairing token issued, **Then** its team can reach the workspace with no
   cluster or sandbox manual step.

---

### Edge Cases

- The gateway is reachable but returns an authentication failure: report an
  authentication condition and do not retry in a tight loop.
- Discovery returns no gateway or more than one: fail closed with an explicit
  condition instead of proceeding with a partial configuration.
- The named sandbox no longer exists while a name is pinned: report a
  not-found condition and do not silently create a differently named sandbox.
- The sandbox exists but its workload is still terminating: report progress,
  not failure.
- A credential, token or pairing secret is present in the environment: it must
  never appear in status, events, logs or captured fixtures.
- The workspace resource is deleted: no gateway or sandbox object is removed by
  this increment.

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001**: The system MUST expose a workspace as a Kubernetes custom
  resource with a declared organization identity and a way to reference an
  existing sandbox by name.
- **FR-002**: The system MUST report observed state — phase, sandbox name,
  exposed endpoint, gateway version, policy version and conditions — derived
  only from reads of the gateway, the platform API and the cluster.
- **FR-003**: The system MUST NOT create, update, patch or delete any gateway
  object, workload, route, secret or role while running this increment; the only
  permitted write is the status subresource of its own resource.
- **FR-004**: The system MUST obtain and renew its platform credential
  automatically, with no human step and no dependence on a CLI-installed token.
- **FR-005**: The system MUST tolerate the gateway being reprovisioned (its
  namespace and endpoint changing) without manual reconfiguration.
- **FR-006**: The system MUST classify failures (not found, unauthenticated,
  unavailable, invalid) and surface them as conditions, and MUST NOT proceed on
  a partial or empty discovery result.
- **FR-007**: The system MUST detect duplicate claims on one sandbox and refuse
  to report a healthy state for either claimant.
- **FR-008**: The system MUST keep credentials, tokens and secret values out of
  status, events, logs and any test fixtures.
- **FR-009**: The system MUST run with permissions that make the read-only
  guarantee structural rather than a matter of code review.

Traceability to later increments (explicitly out of scope for this
specification): exposure reconciliation, credential provisioning, egress
policy reconciliation, sandbox lifecycle, bootstrap/seeding, image rollout and
multi-organization onboarding.

### Key Entities *(include if feature involves data)*

- **Workspace**: the declared organization workspace. Carries the organization
  identity, an optional pinned sandbox name, and the observed state.
- **Observed sandbox**: the live workspace instance owned by the gateway. This
  increment only reads it: identity, phase, conditions, policy version.
- **Gateway record**: the platform's record of the gateway that hosts the
  sandbox — namespace, endpoint, version and phase.
- **Exposure**: the published service endpoint for the workspace, reported as
  observed state.
- **Credential reference**: names/references of credentials the operator may
  use; values are never part of the resource.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: Reading a live workspace yields a `Ready` phase and the correct
  endpoint, and two consecutive reconciles produce byte-identical status.
- **SC-002**: During a shadow period, the operator's audit trail contains zero
  write operations other than status updates.
- **SC-003**: Letting the platform credential expire produces no failed
  reachability condition and no process restart: the credential is renewed
  before expiry. A credential the server rejects anyway is renewed and the
  condition returns to `True` within two reconcile intervals, with no other
  condition churn. (The rejection path is proven in envtest; the live run held
  `GatewayReachable=True` for more than 45 minutes against 300 s tokens.)
- **SC-004**: Removing gateway availability produces an explicit condition
  within one reconcile interval while the last known phase remains unchanged.
  Evidence is envtest: the gateway is never stopped on the single node, and the
  same read path is exercised by the blackholed-platform run recorded under
  SC-006.
- **SC-005**: No secret value appears in status, events, logs or fixtures —
  verified by an automated scan in continuous integration.
- **SC-006**: The operator starts and reports readiness in under five seconds
  with the gateway unreachable.

## Assumptions

- A hypershell-managed OpenShell gateway already exists on the target cluster
  and hosts at least one live workspace sandbox (`sandbox-1`) to adopt.
- The operator runs inside the cluster and reaches the platform API and the
  gateway over in-cluster or published endpoints.
- A platform credential for the operator is provisioned before deployment; it
  is not created by this increment.
- The existing shell workflow remains the only thing that mutates the workspace
  while this increment is active.
- The public web client port and a browser-facing relay are out of scope; this
  increment reports the service endpoint only.
- Workspace persistence, sizing and rollout semantics are out of scope here and
  are handled by later increments.
- The target cluster supports the Kubernetes API features the platform already
  uses (status subresource, custom resource validation).

## Delivery status (2026-11-25)

The P1 scope of this specification — US1 and US2 — is delivered and
shadow-verified on the `okd` cluster: 8 of 8 acceptance scenarios have evidence,
and the success criteria are covered as described above. The evidence, the
platform bootstrap and the findings that changed the code are in
[shadow-results.md](./shadow-results.md).

US3 and US4 remain out of scope for this increment, as stated in their own
sections. Two items are carried forward **by decision** rather than left open:
credential provisioning (the four platform acts, in the S4 increment) and events
(until a component consumes them). Both are recorded in
[tasks.md](./tasks.md).
