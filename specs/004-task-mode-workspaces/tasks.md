# Tasks: Task-mode workspaces

**Feature**: `004-task-mode-workspaces`
**Input**: [spec.md](./spec.md), [plan.md](./plan.md), [data-model.md](./data-model.md), [contracts/](./contracts/), [research.md](./research.md), [quickstart.md](./quickstart.md)

**Prerequisites**: plan.md ✅, spec.md ✅, research.md ✅, data-model.md ✅, contracts/ ✅

**Tests**: Included by default. The repository constitution (Testability) and
AGENTS.md both require them: coverage ≥ 80 % on new packages, 100 % of
error-classification branches, and every external call behind a fake.

## Format: `[ID] [P?] [Story] Description`

- **[P]**: Can run in parallel (different files, no dependency on an incomplete task)
- **[Story]**: Which user story the task serves (US1–US4)
- Every task names the file it touches

## Path Conventions

Single-project kubebuilder layout at the repository root:
`api/v1alpha1/`, `internal/task/`, `internal/gateway/`, `internal/controller/`,
`config/`, `test/guardrails/`. Two tasks touch the sibling repository
`joczbox-image` and are marked with their absolute path.

---

## Phase 1: Setup (Shared Infrastructure)

**Purpose**: Scaffolding that is not behaviour.

- [x] T001 Create the `internal/task` package with a package doc and the `Runner` seam interface in `internal/task/runner.go`
- [x] T002 Add golden fixtures derived from the contract schemas in `internal/task/testdata/task-payload.golden.json` and `internal/task/testdata/task-result.golden.json`

---

## Phase 2: Foundational (Blocking Prerequisites)

**Purpose**: The contract types, the gateway file transfer, and the mode
validation every story depends on.

- [x] T003 [P] Add `Upload` and `Download` to the `Writer` interface in `internal/gateway/writer.go`
- [x] T004 [P] Implement `Upload`/`Download` on `SDKWriter` via the SDK `Files()` client in `internal/gateway/sdk_writer.go`
- [x] T005 [P] Implement `Upload`/`Download` on `FakeWriter` with call recording in `internal/gateway/writer_fake.go`
- [x] T006 Define `TaskPayload` v1 with build, validate and content hash in `internal/task/payload.go` (constraints: `data-model.md` `TaskSpec.repo`, `TaskSpec.change`, `TaskSpec.timeoutSeconds`; schema `contracts/task-payload.schema.json`)
- [x] T007 Define `TaskResult` v1 with atomic-write parse and validate in `internal/task/result.go` (schema `contracts/task-result.schema.json`)
- [x] T008 Map exit status, `timedOut` and `failureKind` to a task outcome in `internal/task/outcome.go` (table in `contracts/task-api.md` “Exit mapping”)
- [x] T009 [P] Unit-test the payload golden, hash stability and schema bounds in `internal/task/payload_test.go`
- [x] T010 [P] Unit-test result parsing (valid, non-zero, timed out, missing, unknown version, stale attempt) and the outcome mapping in `internal/task/result_test.go` and `internal/task/outcome_test.go`
- [x] T011 Trim `TaskSpec` to `repo`, `change`, `timeoutSeconds` and add `TaskStatus` in `api/v1alpha1/workspace_types.go` (constraints: `data-model.md` `TaskSpec.repo`, `TaskSpec.change`, `TaskSpec.timeoutSeconds`, `TaskStatus.phase`, `TaskStatus.reason`, `TaskStatus.attempt`, `TaskStatus.commit`, `TaskStatus.payloadHash`, `TaskStatus.message`)
- [x] T012 Accept `mode: task` in validation, enforce task field rules, and replace the hand-written emptiness check with `reflect.DeepEqual` in `internal/controller/validation.go` (rules 1–3 in `data-model.md` “Validation rules”)
- [x] T013 Relax the interactive-only guard in the seed reconciler in `internal/controller/seed.go`
- [x] T014 Regenerate the CRD and manifests into `config/crd/bases/joczbox.kieley.io_workspaces.yaml` with `make generate manifests`
- [x] T015 [P] Unit-test task-mode validation (accept `task`, reject task fields in `interactive`, reject an unseeded repo) in `internal/controller/validation_task_test.go`

**Checkpoint**: contract types compile, the gateway can move files, and a task
workspace validates — no story can start before this.

---

## Phase 3: User Story 1 - Apply an OpenSpec change unattended (Priority: P1) 🎯 MVP

**Goal**: one declaration produces one commit on `opsx/<change>` and one pull
request, with nobody attached.

**Independent Test**: declare a task workspace for a small change; confirm
`Succeeded`, a commit on the derived branch, and a pull request containing
exactly that commit.

### Implementation for User Story 1

- [x] T016 [P] [US1] **Dropped (2026-12-01)**: one workspace sandbox spans every attempt, so there is no per-task sandbox name to derive; the attempt token resets the checkout.
- [x] T017 [P] [US1] Add deadline and attempt helpers in `internal/controller/task_helpers.go`
- [x] T018 [US1] Upload the attempt token and then the payload after `Seeded=True`, refusing when the change directory is absent, in `internal/controller/task.go` (operator obligations in `contracts/task-api.md`)
- [x] T019 [US1] Download and validate the result document, ignoring a stale attempt, in `internal/controller/task.go`
- [x] T020 [US1] Reconcile task phases, conditions and the commit into status in `internal/controller/task.go` (constraints: `data-model.md` `TaskStatus.phase`, `TaskStatus.commit`, `TaskStatus.startedAt`, `TaskStatus.finishedAt`)
- [x] T021 [US1] Wire the task step after seed and before publish in `internal/controller/workspace_controller.go`
- [x] T022 [US1] Derive the publish request from the task and gate publish on a finished run with a commit in `internal/controller/publish.go` (decision R8 in `research.md`)
- [x] T023 [US1] envtest the happy path: e2e reconcile produces `Succeeded` and a derived publish request in `internal/controller/task_test.go`
- [x] T024 [US1] envtest that publish waits for task completion in `internal/controller/task_test.go`
- [x] T025 [US1] Implement the payload inbox, attempt watcher and result writer in `/wip/src/github.com/joczbox/joczbox-image/scripts/k8s-entrypoint.sh` (supervisor obligations in `contracts/task-api.md`)
- [x] T026 [US1] Add the sandbox contract test with a stub `opencode` on `PATH` in `/wip/src/github.com/joczbox/joczbox-image/images/task/test/task-payload-test.sh`

**Checkpoint**: US1 is demoable end to end; US2–US4 add failure handling, retry
and hygiene without changing this path.

---

## Phase 4: User Story 2 - Fail safely and explainably (Priority: P2)

**Goal**: every failure is terminal, specific, and leaves the remote untouched.

**Independent Test**: drive a timeout, an unavailable model, an agent failure, a
missing change and a publish refusal; each ends in a distinct terminal state with
no pull request, and the workspace stays inspectable.

### Implementation for User Story 2

- [x] T027 [US2] Enforce the operator-owned deadline with a requeue at expiry, recording `TimedOut` in `internal/controller/task.go` (decision R11 in `research.md`)
- [x] T028 [US2] Map failure kinds to `TaskStatus.reason` codes and redacted, bounded messages in `internal/controller/task.go` (constraints: `data-model.md` `TaskStatus.reason`, `TaskStatus.message`)
- [x] T029 [US2] Refuse a task whose change directory is absent with a distinct reason before the agent starts in `internal/controller/task.go`
- [x] T030 [US2] Map a publish refusal to `Failed(PublishRefused)` without re-running the agent in `internal/controller/publish.go`
- [x] T031 [P] [US2] envtest each failure mode (timeout, model unavailable, agent failure, missing change, publish refusal) asserting no pull request and a stable reason in `internal/controller/task_failure_test.go`

**Checkpoint**: US1 and US2 together make the feature trustworthy unattended.

---

## Phase 5: User Story 3 - Retry a failed task a bounded number of times (Priority: P3)

**Goal**: a transient failure costs an attempt, not a workspace.

**Independent Test**: force a failure, retry, observe attempt 2 and a reset
checkout; repeat to the cap and confirm the fourth request is refused.

### Implementation for User Story 3

- [x] T032 [US3] Handle `joczbox.kieley.io/task-retry`: require a new token, persist the attempt before triggering, and refuse beyond attempt 4 in `internal/controller/task.go` (constraints: `data-model.md` annotations `joczbox.kieley.io/task-retry`, `TaskStatus.attempt`)
- [x] T033 [US3] Write the incremented attempt token so the supervisor resets the work tree in `internal/controller/task.go` (decision R6 in `research.md`)
- [x] T034 [P] [US3] envtest the attempt boundary (1–3 retry, 4th refused) and same-token no-op in `internal/controller/task_retry_test.go`

**Checkpoint**: retries are bounded and crash-safe.

---

## Phase 6: User Story 4 - Operational hygiene (Priority: P4)

**Goal**: no orphaned sandboxes, no forge credential in the workspace, no change
for interactive users.

**Independent Test**: delete a task workspace and confirm both sandboxes are
gone; inspect a task workspace environment; reconcile an interactive workspace
and confirm identical behaviour.

### Implementation for User Story 4

- [x] T035 [US4] Delete the short-lived publish sandbox before releasing the finalizer in `internal/controller/delete.go` (decision R12 in `research.md`)
- [x] T036 [P] [US4] Add `observeTask(outcome, attempt, seconds)` to the metrics in `internal/controller/metrics.go` (Principle III provenance)
- [ ] T037 [P] [US4] **Deferred (decision, 2026-12-01)**: an automatic delete contradicts the
  confirmation-gated deletion rule. Recorded as an open question instead.
- [x] T038 [P] [US4] Add a guardrail test asserting task fixtures and status carry no forge credential in `test/guardrails/task_test.go`
- [x] T039 [P] [US4] envtest deletion cleanup and the interactive regression (SC-006) in `internal/controller/task_lifecycle_test.go`

**Checkpoint**: all four stories are independently satisfied.

---

## Phase 7: Polish & Cross-Cutting Concerns

- [x] T040 Rebuild the sandbox image and pin its digest in `config/overlays/write-mode/manager-write-args.yaml` after the entrypoint change
- [x] T041 Run `make generate manifests && make test && make lint` and confirm the `internal/task` coverage floor
- [x] T042 Execute the live proof in `specs/004-task-mode-workspaces/quickstart.md` against Forgejo: happy path (`fs-task-1`, commit `0c414689`, PR #3), a missing change (`Failed(MissingChange)`), the retry ladder to the fourth refusal, a real publish refusal (`fs-task-0`, `Failed(PublishRefused)`) and the cleanup of both sandboxes
- [x] T043 Update `README.md` and `docs/` with task mode, its retry annotations and the payload/result contract version
- [x] T044 Record the spec directory with `oczjflow plan link github.com/joczbox 0005 specs/004-task-mode-workspaces`

---

## Dependencies & Execution Order

### Phase Dependencies

- **Setup (Phase 1)**: no dependencies.
- **Foundational (Phase 2)**: depends on Setup; **blocks every story**.
- **US1 (Phase 3)**: depends on Foundational. Delivers the MVP.
- **US2 (Phase 4)**: depends on Foundational; touches the same files as US1, so it follows US1 in practice.
- **US3 (Phase 5)**: depends on US1 and US2 (a retry needs a terminal failure).
- **US4 (Phase 6)**: depends on Foundational; the delete and metrics tasks are independent of US1–US3.
- **Polish (Phase 7)**: depends on all four stories.

### User Story Dependencies

- **US1** — independent once Foundational completes.
- **US2** — independent of US1's happy path, but shares `internal/controller/task.go`; sequence it after US1 to avoid file conflicts.
- **US3** — requires a terminal failure to retry, so it comes after US2.
- **US4** — independent; can run in parallel with US1–US3 except for `delete.go` overlap with nothing else.

### Within Each User Story

Tests are authored with their implementation; a test must fail before its
implementation is written (repository rule). Contract types precede controller
use; controller reconciliation precedes envtest assertions.

### Parallel Opportunities

- Phase 2: T003–T005 (gateway), T009–T010 (task units), T015 (validation tests) are separate files.
- Phase 3: T016 and T017 share `task_helpers.go`; sequence them. T023/T024 share `task_test.go`.
- Phase 6: T036, T037 (different files) and T038, T039 (different files) are parallel.

---

## Parallel Example: User Story 1

```text
# Contract-side units first (Phase 2, after T001):
Task T009: internal/task/payload_test.go
Task T010: internal/task/result_test.go + outcome_test.go

# Then gateway transfer (Phase 2):
Task T003: internal/gateway/writer.go
Task T004: internal/gateway/sdk_writer.go
Task T005: internal/gateway/writer_fake.go
```

## Implementation Strategy

### MVP First (User Story 1 Only)

1. Phase 1 + Phase 2 (contract, transfer, validation).
2. Phase 3 US1: payload, result, reconcile, publish derivation, entrypoint.
3. **Stop and validate**: run quickstart Level 4 for the happy path.

### Incremental Delivery

1. US1 → demo an unattended pull request.
2. US2 → demo each failure mode (Level 4 “Failure and retry”).
3. US3 → demo the retry cap.
4. US4 → demo cleanup and the interactive regression (Level 5).
5. Polish → live proof and documentation.

### Parallel Team Strategy

After Foundational, one developer takes US1 + US2 (shared `task.go`), a second
takes US4 (delete, metrics, TTL, guardrails), and a third takes the image-side
entrypoint (T025/T026) — the only cross-repository work, which can proceed
against the written contract without waiting for the controller.

---

## Notes

- `[P]` marks different files with no incomplete dependency.
- Every constrained field cites `data-model.md` and its `Entity.field`; tasks do
  not restate the constraints.
- Tests must fail before implementation (repository rule).
- Commit after each task or logical group; `make generate manifests test lint`
  before any commit that claims a task.
- T025/T026 touch `joczbox-image`; everything else is in this repository.

## Post-review corrections (2026-12-02)

The review after the live proof found three behaviour gaps and three records that
had drifted. All are delivered and tested.

- [x] G1 FR-017: an unreadable or unknown-version result is `Failed(InvalidResult)` at once; a missing result still waits for the deadline and a transport error stays transient
- [x] G2 FR-012: a failure with attempt budget left names `joczbox.kieley.io/task-retry`; the last attempt does not
- [x] G3 SC-011: operator deadline slack is 30s, so a wedged run is reported within a minute of its budget
- [x] G4 T040 made true: the write-mode overlay pins a real publish digest
- [x] G5 data model and contract: `retryToken`, `InvalidResult`, `MissingChange`, `RetryRefused`, refusal at attempt 4
- [x] G6 plan delivery table and open questions rewritten (revision 7)
- [x] Rerun policy: an open PR tracking a different commit is refused before the push (`existing-pull-request`, naming the PR); identical content republishes with no push
