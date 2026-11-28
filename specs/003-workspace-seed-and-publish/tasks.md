---

description: "Task list for workspace seed and publish"
---

# Tasks: Workspace Seed and Publish

**Input**: Design documents from `/specs/003-workspace-seed-and-publish/`

**Prerequisites**: plan.md, spec.md, research.md, data-model.md, contracts/

**Tests**: Included. The repository's constitution makes a coverage strategy
mandatory, and the publish gates are the security-critical surface.

**Organization**: Tasks are grouped by user story. US1 (seed) and US2 (publish)
are P1; US3 (credential relief) is P2. Within each story, tests come first.

## Format: `[ID] [P?] [Story] Description`

- **[P]**: can run in parallel (different files, no ordering dependency)
- **[Story]**: US1, US2, US3
- Every task names the exact file or manifest it touches.

## Path Conventions

- Operator: `<workspace>`
- Image build: `<image-workspace>` (marked `[IMG]`)
- Spec artifacts: `specs/003-workspace-seed-and-publish/`

---

## Phase 1: Setup (shared types and schema)

- [X] T001 Add `Spec.Mode` (`interactive|task`, default `interactive`), `Spec.Seed` (`repos[]`, `context`), and a reserved `Spec.Task` to `api/v1alpha1/workspace_types.go`, with kubebuilder validation markers per `contracts/workspace-seed-publish.md` §1 (constraints: `WorkspaceSpec.mode`, `WorkspaceSpec.seed` — data-model.md L23-31).
- [X] T002 Add `Status.Seed` and `Status.Publish` structs (`SeedStatus`, `SeedRepoStatus`, `PublishStatus`) to `api/v1alpha1/workspace_types.go`, matching data-model.md.
- [X] T003 [P] Add `ConditionSeeded`, `ConditionPublished` and their reason constants to `api/v1alpha1/workspace_types.go` (condition types and reasons per data-model.md L49-52).
- [X] T004 [P] Add CRD print columns for `Seeded`/`Published` reason (optional) to the workspace kubebuilder markers.
- [X] T005 Run `make generate manifests` and commit `api/v1alpha1/zz_generated.deepcopy.go` and `config/crd/bases/joczbox.kieley.io_workspaces.yaml`.

---

## Phase 2: Foundational (blocks all stories)

- [X] T006 Add mode validation to `ValidateSpec` (`internal/controller/validation.go`): enum check, `task` rejected until implemented, `interactive` rejects `Spec.Task`.
- [X] T007 Add seed validation (`validateSeed`): repo name pattern, max 10, duplicates, revision format, context paths relative/clean (`WorkspaceSpec.seed.repos[].name` DNS label/≤10/unique; `.revision` ref-or-hex/default branch; `WorkspaceSpec.seed.context.paths` relative/no-`..`/≤50 — data-model.md L25-29).
- [X] T008 Add publish request validation (`validatePublishRequest`): one `:`, repo in the seeded set, valid ref, branch is not the default branch (`Metadata.annotations["joczbox.kieley.io/publish"]` — exactly one `:`, valid ref, not `WorkspaceSpec.seed.repos[].defaultBranch` — data-model.md L41-43).
- [X] T009 [P] Unit tests for T006–T008 in `internal/controller/validation_test.go` (table-driven, every branch).
- [X] T010 Define the Job-runner abstraction (`internal/publish/runner.go`: `Runner` interface with `Create(ctx, spec) (name, error)`, `Status(ctx, name)`, `Delete`, `Result(ctx, name)`), and a fake for tests.
- [X] T011 [P] Define the seed Job-runner abstraction (`internal/seed/runner.go`) with the same shape and a fake.
- [X] T012 Add `ServiceAccount`, `Role` and `RoleBinding` for `joczbox-seed` and `joczbox-publish` to `config/bootstrap/` (read `joczbox-gh` — read-only use, no push path in the seed Job — and the operator OIDC Secret; nothing else).
- [X] T013 Render the seed and publish Job manifests (`internal/publish/job.go`, `internal/seed/job.go`) with owner reference, labels, service accounts, deadlines and TTL per `contracts/workspace-seed-publish.md` §3 and §5 (requires T012).
- [X] T014 Add the Job create/delete permissions the operator needs to its namespaced Role (`config/rbac/role.yaml` via `hack/namespaced-rbac.sh` or the kustomize source).
- [X] T015 Wire condition/status writing for `Seeded`/`Published` into `internal/controller/workspace_controller.go` (status only changes when the record changes; condition types and reasons per data-model.md L49-52).
- [X] T016 [P] Add `joczbox_workspace_seed_total`, `joczbox_workspace_publish_total`, `joczbox_workspace_publish_duration_seconds` to `internal/controller/metrics.go`.
- [X] T017 [P] Contract tests for the shared Job runner interface and manifest schema in `internal/publish/runner_contract_test.go` (the seed and publish result schemas are covered by T021 and T033).

**Checkpoint**: types, validation, runners, RBAC and status plumbing exist; both stories can start.

---

## Phase 3: User Story 1 — Seed an org workspace (P1)

**Goal**: a workspace materialises the declared repos, layout and context, and reports per-repo results.

**Independent Test**: declare one repo, reconcile, find it at the revision with `AGENTS.md` and worktrees present; re-reconcile and observe no change.

### Tests

- [X] T018 [P] [US1] Unit tests for the seed planner in `internal/seed/plan_test.go`: new repo, unchanged revision, changed revision, duplicate, over-limit, invalid revision.
- [X] T019 [P] [US1] Unit tests for layout generation and hashing in `internal/seed/layout_test.go` (AGENTS.md, `opencode.json`, worktree dir; stable hash).
- [X] T020 [P] [US1] envtest for the `Seeded` transitions in `internal/controller/seed_test.go`: in-progress, seeded, partial, failed, skipped; status fields.
- [X] T021 [P] [US1] Contract test for the seed result file in `internal/seed/contract_test.go` (`joczbox.seed/v1`).

### Implementation

- [X] T022 [US1] Implement the seed planner in `internal/seed/plan.go` (declared vs recorded revision; per-repo plan; record the observed default branch as `WorkspaceStatus.seed.repos[].defaultBranch`).
- [X] T023 [US1] Implement layout generation in `internal/seed/layout.go` (AGENTS.md, `opencode.json`, worktrees; hash for idempotence).
- [X] T023a [US1] Implement context staging: in `images/publish/seed.sh` copy `WorkspaceSpec.seed.context.paths` from the checked-out repo into `/sandbox/context/<task>/` and write `task.json` (objective, branch, allowed paths, output schema).
- [X] T023b [P] [US1] Unit/contract test: declared context paths are present under `/sandbox/context/<task>/` with a valid `task.json`.
- [X] T024 [US1] Implement the seed Job builder in `internal/seed/job.go` (env, volumes, service account, deadlines) per contract §5.
- [X] T025 [US1] Implement seed orchestration in `internal/controller/seed.go`: plan → create Job → observe → parse result → conditions/metrics.
- [X] T026 [US1] Call seed from the reconcile path after ownership/readiness checks, before exposure, so a `Ready` workspace seeds once and a failing seed does not disturb a running sandbox.
- [ ] T026a [US1] Register the org root as an OpenCode project after seed: use the documented in-directory registration step against the running service and verify the project is listed; if the service exposes no registration path, record the documented one-time selection as the fallback and note it in status.
- [X] T027 [IMG] Add `Containerfile.publish` (joczbox-image base + the OpenShell CLI) and `images/publish/seed.sh` to `joczbox-image`; pin the built digest in `config/overlays/write-mode`. The publish toolchain additions (gitleaks, pre-commit) ride with T038.
- [X] T028 [US1] Add a seeded-workspace sample to `config/samples/` and document the fields in `docs/crd-reference.md`.
- [ ] T029 [US1] Live seed on `legacy-workspace` per quickstart §1; record evidence in `specs/003-workspace-seed-and-publish/` (no secrets).

**Checkpoint**: US1 works independently; a workspace is work-ready without manual steps.

---

## Phase 4: User Story 2 — Publish a task branch (P1)

**Goal**: an annotation turns a validated task branch into a PR, with every refusal case delivering nothing.

**Independent Test**: publish a valid branch and see the PR; publish `main`, a diverged branch and a secret-bearing branch and see named refusals with no push.

### Tests

- [ ] T030 [P] [US2] Unit tests for sanitisation in `internal/publish/sanitise_test.go`: hooks removed, absolute/escaping symlinks rejected, replace refs disabled, grafts removed, commit graph disabled, trailers stripped.
- [ ] T031 [P] [US2] Unit tests for the gates in `internal/publish/gates_test.go`: default branch, not ahead, disallowed path, secret detected (tree and `base..branch` history), pre-commit failure.
- [ ] T031a [P] [US2] Unit test: a secret committed then removed on the branch is refused with `secret-in-history`.
- [ ] T032 [P] [US2] envtest for annotation handling and single-flight in `internal/controller/publish_test.go`: new value starts a Job, same value does not, invalid value refuses, in-flight refuses.
- [ ] T033 [P] [US2] Contract test for `joczbox.publish/v1` in `internal/publish/contract_test.go`, including "succeeded without PR URL is a failure".

### Implementation

- [ ] T034 [US2] Implement sanitisation in `internal/publish/sanitise.go`.
- [ ] T035 [US2] Implement the gates in `internal/publish/gates.go` (branch, ahead, paths, secret, commit checks), each returning a `reason`.
- [ ] T036 [US2] Implement the publish Job builder in `internal/publish/job.go` per contract §3.
- [ ] T037 [US2] Implement publish orchestration in `internal/controller/publish.go`: annotation → validation → single-flight → Job → result → status/metrics; invalid values refuse without a Job; record `WorkspaceStatus.publish.base` from the seeded default branch (single-flight key `WorkspaceStatus.publish.request` — data-model.md L81); redact the credential from status and events.
- [ ] T038 [IMG] Implement `images/publish/publish.sh`: `openshell sandbox download`, sanitise, gates, push with `PUSH_TOKEN`, `gh pr create`, write `RESULT_PATH`; exit non-zero on any refusal. Secret scan covers the `base..branch` history (`gitleaks --log-opts`) and the final tree. Redact `PUSH_TOKEN` from stdout/stderr and from `RESULT_PATH`.
- [ ] T038a [P] [US2] Unit test: a sentinel token passed to the publish script never appears in its stdout/stderr, the result file, events or status.
- [ ] T039 [US2] Wire the reconcile path: publish only when the workspace is `Ready` and seeded; a publish never blocks exposure.
- [ ] T040 [US2] Add the publish annotation and refusal reasons to `docs/write-mode.md` and `docs/crd-reference.md`.
- [ ] T041 [US2] **Security flip**: stop injecting `GH_TOKEN` at create (`internal/controller/credentials.go`) and attach `github-ro` instead; update `internal/controller/create_test.go` expectations.
- [ ] T042 [US2] Live publish per quickstart §2–§3 (`legacy-workspace`, valid branch + each refusal); record evidence.

**Checkpoint**: US2 works; the workspace no longer holds a write credential.

---

## Phase 5: User Story 3 — Credential relief (P2)

**Goal**: the push credential lives in the gateway; the publish environment holds a placeholder only.

**Independent Test**: inspect the publish environment and the gateway; the environment has a placeholder, the gateway reports the credential, and a publish still succeeds.

### Tests

- [ ] T043 [P] [US3] Unit test for provider selection and placeholder assertion in `internal/publish/credential_test.go`.
- [ ] T044 [P] [US3] envtest assertion that the create path injects no credential and attaches the read-only provider in stage 2, and the push provider only in the publish sandbox.

### Implementation

- [ ] T045 [US3] Define the `joczbox-github-push` provider profile (write access to `github.com`/`api.github.com` for `git`/`gh`), store the PAT as a gateway credential, and document the rotation.
- [ ] T046 [US3] Replace the publish Job's delivery step with a short-lived publish sandbox that has the provider attached (keep the semantic gates before the sandbox).
- [ ] T047 [US3] Remove `PUSH_TOKEN` from the Job environment and its Role grant; assert the placeholder in the sandbox env.
- [ ] T048 [US3] Live publish through the placeholder per quickstart §4; record evidence, including the gateway credential holder.
- [ ] T049 [US3] Update `docs/write-mode.md` and `specs/003-workspace-seed-and-publish/contracts/workspace-seed-publish.md` with the final credential flow.

**Checkpoint**: all three stories complete; no environment holds a usable write credential.

---

## Phase 6: Polish and cross-cutting

- [ ] T050 [P] Update `README.md` (flags, lifecycle), `docs/write-mode.md` (seed/publish runbook), `docs/crd-reference.md` (new fields/conditions).
- [ ] T051 [P] Extend `test/guardrails` for: no credential in status/events/logs/**result file**, no cluster-scoped objects, Job manifests labelled and owned.
- [ ] T052 Run `make test` and `make lint`; confirm controller coverage ≥80% on new packages and every refusal branch exercised.
- [ ] T053 Run the full quickstart on a fresh workspace and attach the evidence to the feature directory.
- [ ] T054 `oczjflow plan link github.com/joczbox 0003 specs/003-workspace-seed-and-publish` and update the plan's revision history.

---

## Dependencies & Execution Order

- Phase 1 → Phase 2 → US1/US2 (parallel after Phase 2) → US3 (after US2) → Polish.
- T041 (security flip) MUST follow T037–T038 (publish working); otherwise the workspace loses its only delivery path.
- T045–T047 (US3) MUST follow T041 and a successful live publish.
- T027/T038 (image scripts) are prerequisites for the live tasks T029/T042/T048.
- T023a/T023b and T026a are prerequisites for the US1 live check T029 (context staged, project registered).
- T031a runs with T031; T037 records the base from `status.seed.repos[].defaultBranch` (T022).

## Parallel Opportunities

- T003/T004, T009–T011, T016/T017.
- US1 tests T018–T021 and T023b; US2 tests T030–T033, T031a and T038a.
- US1 T022/T023 and US2 T034/T035 are independent until their orchestration tasks.

## Implementation Strategy

1. Phases 1–2, then **US1** (MVP: a work-ready workspace), validate live.
2. **US2** (publish + security flip), validate every refusal live.
3. **US3** (credential relief), validate the placeholder live.
4. Polish: docs, guardrails, coverage, plan link.
