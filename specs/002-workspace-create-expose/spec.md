# Feature Specification: Create and expose a workspace

**Feature Branch**: `002-workspace-create-expose`

**Created**: 2026-11-25

**Status**: Delivered (live-verified 2026-11-26)

**Input**: "Create and expose a workspace from one manifest: create a sandbox for
a Workspace without a pin, apply credentials and policy at create, expose the
declared service through the gateway and own its route, and delete it only with
confirmation."

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Create a workspace from one manifest (Priority: P1)

A platform operator declares a new organization workspace as one `Workspace`
resource. Without any further command, the workspace's sandbox runs and the
resource reports `Ready`, the sandbox name, the resolved image digest, the
applied policy version and the gateway it came from.

**Why this priority**: This is the first increment that creates a workspace.
Every later capability — exposure, credentials, lifecycle, rollout — builds on a
sandbox that exists because a resource said so.

**Independent Test**: Apply a second `Workspace` (no sandbox pin) beside the
adopted one; it reaches `Ready` with its own sandbox, and the adopted workspace
keeps reporting `Ready`.

**Acceptance Scenarios**:

1. **Given** a `Workspace` with no sandbox pin and a resolvable image, **When**
   it is applied, **Then** a sandbox named after the resource is created with the
   declared image, policy and ownership markers, and status reports `Ready` with
   the sandbox name and image digest.
2. **Given** the same resource unchanged, **When** it is reconciled again,
   **Then** no sandbox is created or recreated and the status is unchanged.
3. **Given** a `Workspace` whose pin names an existing sandbox, **When** it is
   reconciled, **Then** it adopts and reports that sandbox without creating
   anything; a pin that names nothing reports not-found and still creates
   nothing.
4. **Given** an unrelated spec change (organization, size), **When** it is
   applied, **Then** the sandbox's identity does not change.

---

### User Story 2 - Expose the workspace service (Priority: P1)

The operator declares a service exposure and the workspace's OpenCode service is
reachable at a stable public hostname, without anyone creating routes by hand.
Removing the exposure removes the hostname.

**Why this priority**: A sandbox nobody can reach is not a usable workspace; the
exposure is the difference between "running" and "usable".

**Independent Test**: Apply a workspace with exposure mode `service`; the
reported endpoint answers. Remove the exposure block; the hostname stops
answering and nothing is left behind.

**Acceptance Scenarios**:

1. **Given** a running workspace with exposure mode `service` on port 15000,
   **When** it is reconciled, **Then** the gateway exposes the service, the
   public hostname answers, and status lists the endpoint.
2. **Given** the exposure is removed, **When** it is reconciled, **Then** the
   gateway service and the owned route objects are gone and no endpoint is
   reported.
3. **Given** the same exposure re-applied, **Then** nothing is duplicated and no
   error is reported.
4. **Given** the route cannot be created, **Then** `Exposed` is `False` with a
   reason, the sandbox stays running, and the operator retries without
   recreating it.

---

### User Story 3 - Credentials that survive a recreate (Priority: P2)

The workspace's runtime password is stable, the declared GitHub token reaches the
sandbox, and the sandbox can pull its image.

**Why this priority**: A rotating password breaks saved sessions and makes every
recreate a manual step; the S0 requirements recorded this as the cheapest
user-visible win.

**Independent Test**: Delete the sandbox while the resource stays, let it be
recreated, and confirm the password is unchanged; the image pull succeeds.

**Acceptance Scenarios**:

1. **Given** no runtime password exists, **When** a workspace is created,
   **Then** one is generated once, stored in a Secret, and used; re-applying does
   not rotate it.
2. **Given** the sandbox is deleted and recreated, **Then** the password is
   unchanged.
3. **Given** referenced credential Secrets, **Then** their values reach the
   sandbox as environment values and never appear in status, events, logs or
   captured fixtures.
4. **Given** the sandbox's service account cannot pull the image, **Then** the
   operator grants pull access in the image namespace and reports progress.

---

### User Story 4 - Delete safely (Priority: P2)

A platform operator can remove a workspace, but only deliberately: deletion
requires confirmation, and the sandbox, its storage, its exposure and the route
are gone afterwards.

**Why this priority**: Deleting a sandbox garbage-collects its PVC — verified
data loss. The confirmation gate is the difference between a controlled removal
and an accident.

**Independent Test**: Request deletion without confirmation; nothing changes.
Add the confirmation; the sandbox and its objects disappear and the resource
goes away.

**Acceptance Scenarios**:

1. **Given** a workspace without the confirmation annotation, **When** it is
   deleted, **Then** the operator refuses, reports why, and nothing is removed.
2. **Given** the confirmation annotation, **When** it is deleted, **Then** the
   sandbox, its storage, its service and the owned route objects are removed, and
   the resource is released only once the sandbox is verified gone.
3. **Given** a gateway delete that times out while completing (observed), **Then**
   the operator retries and verifies rather than failing permanently.

The deletion gate covers sandboxes the operator created. An **adopted**
workspace (a set pin, sandbox created elsewhere) has no finalizer: deleting its
`Workspace` releases the resource and leaves the sandbox running, so a manually
created sandbox is never destroyed by the operator.

---

### Edge Cases

- A sandbox with the target name exists but is labeled for another workspace or
  operator: refuse to adopt or overwrite it, and report the collision. A sandbox
  with no ownership markers at all is adoptable only with the explicit
  `joczbox.kieley.io/adopt-unmarked: "true"` opt-in; without it, report the
  collision and name the annotation.
- The gateway becomes unreachable during creation: retry without creating a
  second sandbox.
- The image cannot be pulled: report a distinct cause naming the service account
  and namespace, and keep retrying.
- The policy profile is missing or invalid: reject the generation (`Valid=False`
  with `ReadFailed` or `ValidationFailed`) and leave any running workspace
  untouched. The profile is read once per new generation, not on every resync.
- Exposure mode `none`: no service and no route are created.
- Two workspaces are created at the same time: both succeed independently, with
  no cross-claim.
- The gateway is reprovisioned: discovery refreshes, the sandbox and service
  reads follow the new endpoint, and the owned route objects are deleted from the
  previous gateway namespace and applied in the new one.
- The storage or scheduling capacity is exhausted: the sandbox's failure is
  surfaced, not retried in a hot loop.
- The resource is edited while creation is in flight: the operator converges on
  one sandbox, never two.

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001**: The system MUST create a sandbox for a `Workspace` that has no
  sandbox pin, named after the resource, and MUST keep a set pin as
  adoption-only (a set-but-missing sandbox is an error, never a create).
- **FR-002**: The system MUST refuse to create or adopt over a sandbox that it
  does not own, reporting the collision. A pinned sandbox that carries **no**
  ownership markers is adoptable only when the `Workspace` opts in with
  `joczbox.kieley.io/adopt-unmarked: "true"`; absent or any other value is a
  collision, and the message names the annotation.
- **FR-003**: The system MUST resolve the image from a pinned digest, else from
  the declared image stream, else from a configured default, and report the
  resolved digest in status.
- **FR-004**: The system MUST apply the declared policy profile when the sandbox
  is created and report the observed policy version.
- **FR-005**: The system MUST generate the runtime password exactly once when it
  is absent, persist it, and reuse it for later creates and recreates.
- **FR-006**: The system MUST pass referenced credential values to the sandbox at
  creation and MUST NOT expose any value in status, events, logs or fixtures.
- **FR-007**: The system MUST ensure the sandbox's service account can pull the
  image from the image namespace.
- **FR-008**: The system MUST expose the declared service through the gateway
  and own the associated public route and streaming policy; removing the
  exposure MUST remove them.
- **FR-009**: The system MUST make the one-time pairing link available to an
  operator in a secret-bearing object, never in status or logs.
- **FR-010**: The system MUST be idempotent: re-applying an unchanged resource
  causes no gateway writes, no recreate and no status churn; unrelated spec
  changes MUST NOT change the sandbox's identity.
- **FR-011**: The system MUST require explicit confirmation before deleting, MUST
  remove the objects it owns, and MUST tolerate a slow gateway delete by retrying
  and verifying.
- **FR-012**: The system MUST gate every new write path behind an explicit
  enablement, and MUST hold only namespaced permissions needed for its own
  resource, the image namespace and the gateway namespace's route objects.
- **FR-013**: The system MUST report `Valid`, `Deployed`, `Ready`,
  `GatewayReachable` and `Exposed`, each with an observed generation, and MUST
  explain a not-ready workspace with a reason and message.
- **FR-014**: The system MUST mark every sandbox it creates with ownership
  information sufficient to distinguish it from an adopted or foreign sandbox.

### Key Entities

- **Workspace**: the declared organization workspace; now also carries the image
  intent, the policy profile reference, the exposure base domain and the secret
  references.
- **Created sandbox**: the live instance, identified by name, image digest,
  policy version and ownership markers.
- **Exposure**: the gateway service plus the public route and streaming policy
  that make it reachable.
- **Credential reference**: the names of the Secrets whose values reach the
  sandbox; values are never part of the resource.
- **Pairing link**: a short-lived, secret-bearing URL that grants a browser
  session; it is stored outside status.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: One manifest creates a second workspace that reaches `Ready` with a
  reachable service hostname, while the adopted workspace continues to report
  `Ready`.
- **SC-002**: Re-applying an unchanged manifest produces no gateway writes and no
  status change (identical resource version and status).
- **SC-003**: The runtime password is byte-identical across a sandbox
  delete-and-recreate cycle.
- **SC-004**: Without the confirmation annotation, deletion removes nothing;
  with it, the sandbox, its storage, its service and the owned route are gone.
- **SC-005**: No secret value appears in status, events, logs or captured
  fixtures, verified by an automated scan.
- **SC-006**: An unrelated spec edit leaves the sandbox identity (pod identity)
  unchanged.
- **SC-007**: Two workspaces coexist and each reports only its own sandbox,
  endpoint and policy.

## Assumptions

- The operator is deployed with its write path explicitly enabled and with the
  bootstrap grants: a namespaced role for route objects in the gateway's
  namespace, and permission to grant image pull in the image namespace.
- The gateway's service domain is configured to accept the public wildcard; this
  is an install-time prerequisite and is checked before exposure is declared
  usable.
- One OpenShell workspace (`default`) hosts all organization workspaces; per-org
  gateway workspaces are out of scope.
- Storage is the gateway's default (2 Gi); per-workspace sizing is not available.
- The gateway identity already in use may create, expose and delete sandboxes
  (verified 2026-11-25).
- The relay and OIDC user access are a later increment; this one exposes the
  pairing link for an operator.

## Out of Scope

- Live policy updates, seeding/bootstrap and image rollout (plan 0003).
- Relay, user OIDC groups, pairing-token API and per-org workspaces (plan 0004).
- Moving a live workspace between sandboxes. A confirmed pin change switches
  adoption; the previous sandbox is left running and is not deleted by the
  operator. Image and policy changes are create-time inputs and do not recreate a
  running sandbox (rollout is plan 0003).
- The public web client port, per-workspace storage sizing, sandbox templates and
  multi-cluster placement.

## Delivery status

All four user stories are delivered on branch
`002-workspace-create-expose`, with live evidence in
[`live-results.md`](./live-results.md):

- **US1 create** — a manifest with no pin creates its sandbox; adoption,
  collisions and idempotent re-apply are covered.
- **US2 expose** — the gateway service plus the `HTTPRoute` and
  `BackendTrafficPolicy` in the gateway namespace; `Exposed` reports the truth;
  the public host answers 200.
- **US3 credentials** — the runtime password and the controlled environment
  survive a recreate; the Secret is not rewritten.
- **US4 delete** — confirmation-gated, verified absence, route/Secret/grant
  cleanup; an adopted workspace keeps its sandbox.

**Pairing link:** verified live. The service mints links that work once and
expire in five minutes; a freshly minted link answers `200` with a token. The
Secret initially went stale because the operator refreshed it every thirty
minutes, which is longer than the link lives. It is now minted on request via
`joczbox.kieley.io/pair: <nonce>` (and once when the sandbox becomes ready), and
the Secret records `refreshed-at`/`expires-at`. Exposing only `svc` is
sufficient: the service also serves the web UI and the pairing endpoint on the
same host.
