# Feature Specification: Workspace Seed and Publish

**Feature Branch**: `003-workspace-seed-and-publish`

**Created**: 2026-11-27

**Status**: Implemented

**Input**: User description: "Seed a workspace with the org's source and oczjflow layout, publish a task branch to the forge through a deterministic host-side step triggered by an annotation, and move the push credential from the environment into the gateway credential model."

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Seed an org workspace (Priority: P1)

A workspace owner declares which organisation repositories a workspace needs. After reconciliation the workspace contains those repositories in the expected organisation layout, the organisation's agent instructions are present, and the organisation project is available to the agent runtime so a session opened there loads the organisation's instructions rather than an empty directory. Where the runtime exposes no registration API, selecting the org root once is the documented fallback.

**Why this priority**: Without seeding, every workspace needs manual cloning and layout work, and the agent has no project instructions. This is the entry condition for all work in a workspace.

**Independent Test**: Create a workspace that declares one repository and the organisation; confirm the repository is present at the declared revision, the agent instructions and worktree layout exist, and opening the org root (or selecting it once from the picker) loads its instructions.

**Acceptance Scenarios**:

1. **Given** a workspace that declares two repositories and their revisions, **When** the workspace is reconciled, **Then** both repositories are present in the organisation layout at the declared revisions and the workspace reports that seeding succeeded.
2. **Given** an already-seeded workspace, **When** reconciliation runs again with unchanged inputs, **Then** no repository is re-written and the workspace reports no change.
3. **Given** a workspace that declares a repository that cannot be materialised, **When** reconciliation runs, **Then** the other repositories are still seeded, the failure names the repository, and the workspace remains usable.
4. **Given** a workspace that declares context paths, **When** the workspace is reconciled, **Then** those files are present under a known context directory together with a task descriptor.

---

### User Story 2 - Publish a task branch (Priority: P1)

A human marks a task branch in a workspace for publication. The system validates the branch and its content, delivers it to the forge, opens a change proposal, and records the outcome on the workspace. Nothing is delivered unless every validation passes.

**Why this priority**: Work produced in a workspace has no value until it reaches review. This is the first path by which sandbox work becomes a reviewable change.

**Independent Test**: In a seeded workspace, commit a change on a task branch, request publication, and confirm a change proposal appears against the repository's base branch and the workspace shows its link; then repeat with a default-branch target and confirm nothing is delivered.

**Acceptance Scenarios**:

1. **Given** a seeded workspace with commits on a task branch, **When** publication is requested for that branch, **Then** the branch is delivered, a change proposal is opened against the repository's base branch, and the workspace records the proposal link.
2. **Given** a request that names the default branch, **When** publication runs, **Then** nothing is delivered and the workspace explains why.
3. **Given** a branch that contains a detected secret or fails the repository's commit checks, **When** publication runs, **Then** nothing is delivered and the failure is reported on the workspace.
4. **Given** a publication already running, **When** a second request arrives, **Then** no second delivery starts and the in-flight target is reported.

---

### User Story 3 - Keep the push credential out of the workspace (Priority: P2)

The credential that delivers work never exists in the workspace environment. Where the workspace needs read access, it is a placeholder; the credential that can write is held by the platform and applied only at the moment of delivery.

**Why this priority**: Work in a workspace processes untrusted content; any credential present there must be assumed exfiltratable. This closes the remaining raw credential in the workspace.

**Independent Test**: Inspect a workspace environment after the change and confirm no working write credential is present; perform a publication and confirm it still succeeds while the environment held only a placeholder.

**Acceptance Scenarios**:

1. **Given** a workspace, **When** it is created after this change, **Then** its environment contains no forge credential; where read access is required, only a read-only placeholder.
2. **Given** publication requires a write credential, **When** the publication step runs, **Then** the credential is supplied by the platform at that step and is absent from the workspace before and after.
3. **Given** a publication failed, **When** the workspace is inspected, **Then** no credential material from the attempt remains in the workspace.

### Edge Cases

- A declared repository or revision does not exist, or the workspace cannot reach the source of the content.
- A workspace is seeded while an agent is writing to the same directory.
- A publication is requested for a branch with no commits ahead of its base.
- A branch history contains a secret that was later removed in a subsequent commit.
- The delivered branch is rejected by the forge (protected branch, required checks, permissions).
- The workspace is deleted while a publication is in flight.
- The write credential expires or is revoked between validation and delivery.
- A repository is larger than the available workspace storage.
- The organisation contains more repositories than the request names.

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001**: A workspace MUST declare its purpose, and the declared purpose MUST select the behaviour, access and lifecycle appropriate to that purpose. Only the interactive purpose is available in this release.
- **FR-002**: A workspace MUST accept a declaration of the organisation repositories and revisions to materialise.
- **FR-003**: Seeding MUST place each declared repository in the organisation layout and record per-repository success or failure.
- **FR-004**: Seeding MUST install the organisation's agent instructions, project configuration and worktree layout so the organisation project is present; a session opened there MUST load the organisation's instructions. Where the runtime exposes no registration API, selecting the org root once is the documented fallback.
- **FR-005**: Seeding MUST be idempotent: unchanged inputs cause no repository rewrite.
- **FR-006**: Seeding MUST stage the task context (objective, referenced material, target branch, allowed paths) where an agent can read it.
- **FR-007**: Seeding MUST NOT place a forge credential in the workspace; the seed step runs outside the workspace and may use the platform's host-side credential for read-only access only.
- **FR-008**: Publication MUST be requested by a human action on the workspace and MUST be single-flight per workspace.
- **FR-009**: Publication MUST retrieve the candidate content from the workspace and reject unsafe content before any delivery: executable hooks, absolute or workspace-escaping symlinks, ancestry-rewriting references (replace refs, grafts, commit graph), and agent-added sign-off trailers.
- **FR-010**: Publication MUST run secret scanning, the repository's commit checks, branch validation and path validation before delivery; any failure MUST abort without delivering. Secret scanning MUST cover every commit in the base..branch range and the final tree, so a secret added and later removed on the same branch is still refused.
- **FR-011**: Publication MUST deliver the validated branch to the forge, open a change proposal against the repository's base branch (the default branch observed at seed time and recorded in status), and record the link on the workspace.
- **FR-012**: Publication MUST NOT place a write credential in the workspace or persist it there, and MUST redact it from every output sink: Job and container logs, the result file, Kubernetes events, and Workspace status.
- **FR-013**: The workspace environment MUST NOT contain any forge credential. The interactive workspace uses the seeded snapshot and does not require standalone forge read access; where read access is required, it MUST be provided through a placeholder that the platform resolves outside the workspace.
- **FR-014**: The write credential used for delivery MUST be held by the platform and supplied only to the delivery step.
- **FR-015**: A failed seeding or publication MUST be reported on the workspace with the failing target and reason, and MUST leave the workspace usable.

### Key Entities

- **Workspace**: A declared unit of work with a purpose, an organisation, seeding inputs, and a publication record. Its observed state includes per-repository seed results and the latest publication outcome.
- **Seed target**: A repository and revision to materialise, with its observed result.
- **Publication request**: A human request naming a repository and branch, with the base branch it targets (default: the repository's default branch observed at seed time).
- **Publication result**: The outcome of a request: target, phase, change-proposal link, and failure reason when applicable.
- **Credential provider**: A platform-held credential exposed to a workspace only as a placeholder, resolved outside the workspace.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: A newly created workspace is work-ready without manual cloning or layout work: the organisation project is present, and a session opened in it loads its instructions. Selecting the org root once is the documented fallback when the runtime exposes no registration API.
- **SC-002**: Re-running seeding with unchanged inputs completes as a no-op and changes no repository content.
- **SC-003**: A task branch with a valid change is turned into a reviewable change proposal in a single publication request, with the link visible on the workspace.
- **SC-004**: Every refused publication (default branch, diverged branch, detected secret, failed commit checks, disallowed path) delivers nothing and names the reason; measured over the refusal cases, 100% deliver nothing.
- **SC-005**: No workspace environment contains a forge credential, verified by inspection after creation and after a publication.
- **SC-006**: A publication succeeds while the workspace environment holds no forge credential and the publish sandbox holds only a placeholder, proving the credential is resolved outside the workspace.

## Assumptions

- The workspace purpose is declared on the workspace itself; a separate task resource is out of scope for this release.
- The source of repository content is reachable from the platform, even when the workspace itself has no forge egress.
- The forge provides pull/merge requests and branch protection; the platform cannot enforce branch protection on its own.
- A single publication request names one repository and one branch; publishing several targets in one request is out of scope.
- The interactive workspace is long-lived and persists across tasks; per-task sandboxes are out of scope.
- The gateway provider is the holder of the write credential; no workspace or gate-Job credential is required for delivery.
- The terminal/WebSocket access path is not required for seeding or publishing.
