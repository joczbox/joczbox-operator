# Feature Specification: Task-mode workspaces

**Feature Branch**: `004-task-mode-workspaces`

**Created**: 2026-12-01

**Status**: Draft

**Input**: User description: "Task-mode workspaces: declare a workspace with a task mode naming a repository and an OpenSpec change; the platform prepares the change's branch, runs the coding agent unattended, commits the result and publishes it as a pull request, with no human attached."

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Apply an OpenSpec change unattended (Priority: P1)

An operator declares a workspace in task mode for one repository and one
OpenSpec change. The platform prepares the change's branch, runs the coding
agent with nobody attached, records the agent's commit, and publishes it so a
pull request appears. The operator learns the outcome — including the address of
the pull request — from the workspace status.

**Why this priority**: This is the feature. Everything else exists to protect
this journey or to keep it honest.

**Independent Test**: Declare one task workspace for a small, self-contained
change in a prepared repository. Without attaching to the workspace, confirm it
reports success with a pull-request address, and that the pull request contains
exactly one commit on the change's branch.

**Acceptance Scenarios**:

1. **Given** a repository whose change exists on the change's branch, **When** a
   task workspace is declared for it, **Then** the workspace ends in a
   successful state with a pull-request address and no human interaction.
2. **Given** the run finishes with a commit, **When** the pull request is
   inspected, **Then** it targets the repository's default branch and contains
   only the agent's commit.
3. **Given** the run finishes without changing any file, **Then** the workspace
   reports that there was nothing to publish and no pull request exists.

---

### User Story 2 - Fail safely and explainably (Priority: P2)

When a task cannot produce a reviewable change, the operator needs a terminal,
specific reason and an untouched remote — not a half-pushed branch or a silent
stall. The workspace must stay inspectable so a person can take over.

**Why this priority**: An unattended mode is only usable if its failures are
trustworthy and diagnosable without cluster access.

**Independent Test**: Run a task against a change that cannot be completed, and
against a missing change; confirm each ends in a distinct terminal state with a
reason, that no pull request exists, and that the workspace can still be opened.

**Acceptance Scenarios**:

1. **Given** the agent cannot finish the work, **When** it exceeds its time
   budget, **Then** the workspace reports a timeout outcome with no pull
   request.
2. **Given** the model backing the agent is unavailable, **Then** the workspace
   reports a distinct model-unavailable outcome with no pull request.
3. **Given** the agent exits unsuccessfully for another reason, **Then** the
   workspace reports an agent-failure outcome carrying the reason.
4. **Given** the change does not exist on the prepared branch, **Then** the task
   is refused with a reason that names the missing change, before the agent
   starts.
5. **Given** the publication step refuses the change, **Then** the workspace
   reports a refusal that is distinct from an agent failure and nothing is
   pushed.
6. **Given** any of the above, **Then** the workspace remains inspectable and
   states how to continue manually.

---

### User Story 3 - Retry a failed task a bounded number of times (Priority: P3)

A transient failure — a busy model, a flaky network — should not force the
operator to rebuild the workspace. A retry re-runs the same task in the same
workspace from a clean checkout, a bounded number of times.

**Why this priority**: Without a retry, every transient failure costs a fresh
workspace and a fresh preparation cycle.

**Independent Test**: Force a failure, retry, and confirm the checkout was reset
and the agent ran again in the same workspace; repeat until the cap and confirm
the next request is refused.

**Acceptance Scenarios**:

1. **Given** a failed task, **When** it is retried, **Then** the checkout is
   reset to the change's branch and the agent runs again in the same workspace.
2. **Given** three failed retries, **When** a fourth is requested, **Then** it is
   refused and the task is terminal.
3. **Given** a retry is triggered, **Then** the attempt number is recorded before
   the run starts, so an interruption cannot double-count it.

---

### User Story 4 - Operational hygiene (Priority: P4)

Task workspaces must not leave residue: no orphaned sandboxes after deletion, no
forge write credential inside the workspace, and no behavioural change for
existing interactive workspaces.

**Why this priority**: Protects cost, security and the existing workflow while
the feature lands.

**Independent Test**: Delete a task workspace and confirm its sandbox and the
short-lived publication sandbox are gone; inspect a task workspace environment
for forge credentials; open an existing interactive workspace and confirm it is
unchanged.

**Acceptance Scenarios**:

1. **Given** a task workspace is deleted, **Then** its sandbox and the
   short-lived publication sandbox are removed and nothing is orphaned.
2. **Given** a task workspace is running, **Then** its environment contains no
   real forge credential.
3. **Given** an existing interactive workspace, **Then** its behaviour, status
   and credentials are unchanged, and task fields are rejected on it.

### Edge Cases

- The repository has no OpenSpec tree at all, or the change exists only on a
  different branch.
- The agent modifies files but produces nothing committable (empty diff).
- The agent leaves the checkout on the wrong branch.
- The model endpoint is reachable but queued behind other work ("loading"), so
  the run starts slowly rather than failing.
- The same change already has an open pull request (it must be reused, not
  duplicated).
- The change's pull request was closed by hand (a new one may be created).
- The repository cannot accept pull requests at all.
- Preparation (seeding) fails before the agent starts.
- The workspace is deleted while a publication is in flight.
- A retry is requested while a run is still in flight.

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001**: A workspace MUST be declarable in a task mode; task-specific
  fields MUST be rejected outside that mode.
- **FR-002**: A task MUST declare a repository and a change, and MAY declare a
  time budget. The branch MUST be derived from the change name and MUST NOT be
  overridable.
- **FR-003**: A task MUST be rejected with a distinct reason when the change
  does not exist on the prepared branch, before the agent starts. The platform
  MUST enforce the branch and the change's presence itself; an agent-side
  command MUST NOT be the only check.
- **FR-004**: The workspace MUST prepare the change's branch before the agent
  starts, and MUST NOT start the agent unless preparation succeeded.
- **FR-005**: The agent MUST run unattended under a platform-enforced time
  budget. The outcome MUST be classified as succeeded, timed out, model
  unavailable, or agent failure. Status MUST carry the classification, the
  commit and a length-bounded, redacted excerpt of the agent's output — never
  the full log.
- **FR-006**: The commit MUST be created by the platform on the change's branch,
  and only when the work tree is non-empty.
- **FR-007**: An empty work tree MUST be a terminal "no changes" outcome, not a
  failure and not an empty commit.
- **FR-008**: Publication MUST happen only after a finished run that produced a
  commit. The platform MUST derive the publication request itself, record the
  pull-request address, and map a publication refusal to a distinct task
  outcome.
- **FR-009**: The workspace MUST report its current phase and the conditions
  that justify it.
- **FR-010**: A workspace MUST run at most one task at a time. A failed task MAY
  be retried at most three times; the attempt MUST be recorded before the retry
  starts; a fourth failure MUST be terminal.
- **FR-011**: A task workspace MUST NOT receive a write credential; publishing
  MUST be the only step that writes to the forge.
- **FR-012**: A failed or timed-out task MUST leave the workspace inspectable and
  MUST state how to continue manually.
- **FR-013**: A failed or refused publication MUST be retryable for the same
  change once the cause is corrected; a successful publication MUST be final.
- **FR-014**: Push and pull-request failures MUST record the forge's status and
  message in the reported reason, with credentials redacted.
- **FR-015**: Publication MUST verify that the repository accepts pull requests
  before pushing, and MUST refuse with a reason that names the setting.
- **FR-016**: A retry MUST reset the work tree to the change's branch before the
  agent runs again, and MUST record the attempt number.
- **FR-017**: The agent's outcome MUST reach the platform as a machine-readable
  result that the platform validates. An unreadable result, an unknown result
  version, or a missing result past the deadline MUST be a terminal failure.
- **FR-018**: Publication MUST reuse an open pull request for the same branch,
  and MUST NOT reuse a closed one.
- **FR-019**: Deleting a task workspace MUST remove its sandbox and the
  short-lived publication sandbox. The platform MUST enforce its own task
  deadline independently of the sandbox, and finished task workspaces MAY be
  reaped by a time-to-live.

### Key Entities *(include if feature involves data)*

- **Task request**: the repository, the change, and the optional time budget.
  One request is single-flight per workspace.
- **Task run**: one attempt at a request. Carries the attempt number, start and
  finish, outcome classification, exit status and commit.
- **Task outcome**: one of succeeded, no changes, timed out, model unavailable,
  agent failure, publication refused.
- **Published change**: the branch, the base branch and the pull-request
  address.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: From a single task declaration, an operator obtains a pull request
  for an OpenSpec change with zero manual steps between declaration and the
  pull-request address appearing in status.
- **SC-002**: The pull request contains exactly one commit on the change's
  branch, and every gate check that ran is visible in the workspace status.
- **SC-003**: A change the agent cannot complete ends in a terminal failure with
  a reason, and no pull request is created.
- **SC-004**: A change that requires no edits ends in a "no changes" outcome and
  no pull request is created.
- **SC-005**: Re-applying an unchanged task request starts no second run.
- **SC-006**: Interactive workspaces show no change in behaviour, status or
  credentials after the feature ships.
- **SC-007**: No task workspace environment contains a real forge credential.
- **SC-008**: A publication that fails at pull-request creation reports the
  forge's status and message, and the same request succeeds on retry after the
  cause is fixed, with no branch change.
- **SC-009**: A repository that cannot accept pull requests is refused before
  any push, with a reason that names the repository setting.
- **SC-010**: A task that fails three times is terminal; no fourth run starts.
- **SC-011**: A run that exceeds its time budget is reported as timed out within
  one minute of the budget elapsing.
- **SC-012**: No publication sandbox survives deletion of its workspace.

## Assumptions

- The repository already contains the OpenSpec change on its change branch; task
  mode applies changes, it does not author them.
- The first increment targets OpenSpec changes only; a free-form objective is out
  of scope.
- One task runs per workspace at a time; there is no queue or scheduling across
  workspaces.
- The branch that the workspace observed as the repository default during
  preparation is the publication base; a base branch is not a task field.
- The forge is Forgejo-compatible for the first increment.
- The default time budget is thirty minutes, overridable per task.
- Operators who declare task workspaces already have permission to create
  workspaces and to read the resulting pull requests.
- The existing publication path, including its gates and credential handling, is
  reused unchanged; task mode only decides *when* to publish.
- Interactive workspaces keep their current behaviour and are not migrated.
- Out of scope for this increment: multi-step or multi-agent orchestration,
  model escalation on retry, autonomous merging of pull requests, and
  scheduling or queuing across workspaces.
