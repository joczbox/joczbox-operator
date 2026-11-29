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

> **Revision 2 (2026-11-28): the forge is the in-cluster Forgejo, not GitHub.**
> Stage 2 pushes to `forgejo.example.com` and opens the PR through the
> Forgejo API. Stage 3's provider is `joczbox-forgejo-push`; importing the
> custom profile requires workspace admin. T029 is re-scoped to the transport
> that actually exists.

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

- [X] T001 Add `Spec.Mode` (`interactive|task`, default `interactive`), `Spec.Seed` (`repos[]`, `context`), and a reserved `Spec.Task` to `api/v1alpha1/workspace_types.go`, with kubebuilder validation markers per `contracts/workspace-seed-publish.md` §1.
- [X] T002 Add `Status.Seed` and `Status.Publish` structs (`SeedStatus`, `SeedRepoStatus`, `PublishStatus`) to `api/v1alpha1/workspace_types.go`, matching data-model.md.
- [X] T003 [P] Add `ConditionSeeded`, `ConditionPublished` and their reason constants to `api/v1alpha1/workspace_types.go`.
- [X] T004 [P] Add CRD print columns for `Seeded`/`Published` reason (optional) to the workspace kubebuilder markers.
- [X] T005 Run `make generate manifests` and commit `api/v1alpha1/zz_generated.deepcopy.go` and `config/crd/bases/joczbox.kieley.io_workspaces.yaml`.
- [X] T005a Add `SeedSpec.ForgeURL` and `SeedSpec.Owner` (forge-neutral source base and repository owner) to `api/v1alpha1/workspace_types.go`, with validation markers; regenerate the CRD. Document the default: the last segment of `spec.org`.

---

## Phase 2: Foundational (blocks all stories)

- [X] T006 Add mode validation to `ValidateSpec` (`internal/controller/validation.go`): enum check, `task` rejected until implemented, `interactive` rejects `Spec.Task`.
- [X] T007 Add seed validation (`validateSeed`): repo name pattern, max 10, duplicates, revision format, context paths relative/clean.
- [X] T007a [P] Validate `spec.seed.forgeURL` (https URL, no trailing slash) and `spec.seed.owner` (path-safe owner) in `validateSeed`; unit tests in `validation_test.go`.
- [X] T008 Add publish request validation (`validatePublishRequest`): one `:`, repo in the seeded set, valid ref, branch is not the default branch.
- [X] T009 [P] Unit tests for T006–T008 in `internal/controller/validation_test.go` (table-driven, every branch).
- [X] T010 Define the Job-runner abstraction (`internal/publish/runner.go`) and a fake for tests.
- [X] T011 [P] Define the seed Job-runner abstraction (`internal/seed/runner.go`) with the same shape and a fake.
- [X] T012 Add `ServiceAccount`, `Role` and `RoleBinding` for `joczbox-seed` and `joczbox-publish` to `config/bootstrap/`: the seed SA reads `joczbox-forgejo-ro` and the operator OIDC Secret; the publish SA reads only the OIDC Secret. The write token is the gateway provider credential.
- [X] T013 Render the seed and publish Job manifests (`internal/publish/job.go`, `internal/seed/job.go`).
- [X] T014 Add the Job create/delete permissions the operator needs to its namespaced Role (`config/rbac/role.yaml` via `hack/namespaced-rbac.sh`).
- [X] T015 Wire condition/status writing for `Seeded`/`Published` into `internal/controller/workspace_controller.go`.
- [X] T016 [P] Add `joczbox_workspace_seed_total`, `joczbox_workspace_publish_total`, `joczbox_workspace_publish_duration_seconds` to `internal/controller/metrics.go`.
- [X] T017 [P] Contract tests for the shared Job runner interface and manifest schema in `internal/publish/runner_contract_test.go`.

**Checkpoint**: types, validation, runners, RBAC and status plumbing exist; both stories can start.

---

## Phase 3: User Story 1 — Seed an org workspace (P1)

**Goal**: a workspace materialises the declared repos, layout and context, and reports per-repo results.

**Independent Test**: declare one repo with a forge base, reconcile, find it at the revision with `AGENTS.md` and worktrees present; re-reconcile and observe no change.

### Tests

- [X] T018 [P] [US1] Unit tests for the seed planner in `internal/seed/plan_test.go`: new repo, unchanged revision, changed revision, duplicate, over-limit, invalid revision.
- [X] T019 [P] [US1] Unit tests for layout generation and hashing in `internal/seed/layout_test.go`.
- [X] T020 [P] [US1] envtest for the `Seeded` transitions in `internal/controller/seed_test.go`.
- [X] T021 [P] [US1] Contract test for the seed result file in `internal/seed/contract_test.go` (`joczbox.seed/v1`).
- [X] T021a [P] [US1] Unit test for forge-neutral clone URL construction in `internal/seed/plan_test.go`: explicit base+owner, default owner from org, GitHub base.

### Implementation

- [X] T022 [US1] Implement the seed planner in `internal/seed/plan.go` (declared vs recorded revision; per-repo plan; record the observed default branch).
- [X] T022a [US1] Add the forge-neutral clone URL (`<forgeURL>/<owner>/example-repo.git`) to `seed.RepoSpec` and the Job environment.
- [X] T023 [US1] Implement layout generation in `internal/seed/layout.go`.
- [X] T023a [US1] Implement context staging: in `images/publish/seed.sh` copy `WorkspaceSpec.seed.context.paths` into `/sandbox/context/<task>/` and write `task.json`.
- [X] T023b [P] [US1] Unit/contract test: declared context paths are present under `/sandbox/context/<task>/` with a valid `task.json`.
- [X] T024 [US1] Implement the seed Job builder in `internal/seed/job.go`.
- [X] T025 [US1] Implement seed orchestration in `internal/controller/seed.go`.
- [X] T026 [US1] Call seed from the reconcile path after ownership/readiness checks, before exposure.
- [X] T026a [US1] Register the org root as an OpenCode project after seed. **Decision (final):** the project API requires a browser session (401 for password auth) and the in-directory CLI registration needs a bootstrap model. FR-004/SC-001 are amended to say the project is present and selecting the org root once is the documented fallback; the quickstart records it.
- [X] T027 [IMG] Add `Containerfile.publish` (joczbox-image base + OpenShell CLI) and `images/publish/seed.sh`.
- [X] T028 [US1] Add a seeded-workspace sample and document the fields in `docs/crd-reference.md`.
- [X] T028a [US1] Make `seed.sh` mint the OpenShell CLI token from the injected OIDC Secret (`OIDC_ISSUER`, `OIDC_CLIENT_ID`, `OIDC_CLIENT_SECRET`, `OIDC_AUDIENCE`, `OIDC_TOKEN_ENDPOINT`) so the Job can upload without an interactive login; add it to the stub-driven shell test.
- [X] T029 [US1] Live seed on a fresh workspace (`example-workspace`) with the read-only Forgejo Secret; `Seeded=True/Seeded`, repo and layout verified in the sandbox. Evidence in `live-evidence.md`. the current `legacy-workspace` content came from the host-side upload script (recorded in `specs/003-workspace-seed-and-publish/live-evidence.md`); run the operator seed Job on a fresh workspace with `spec.seed` set and record the result. No secrets.

**Checkpoint**: US1 works independently; a workspace is work-ready without manual steps.

---

## Phase 4: User Story 2 — Publish a task branch to Forgejo (P1)

**Goal**: an annotation turns a validated task branch into a Forgejo pull request, with every refusal case delivering nothing.

**Independent Test**: publish a valid branch and see the PR; publish `main`, a diverged branch and a secret-bearing branch and see named refusals with no push.

### Tests

- [X] T030 [P] [US2] Unit tests for sanitisation in `internal/publish/sanitise_test.go`: hooks removed, absolute/escaping symlinks rejected, replace refs disabled, grafts removed, commit graph disabled, trailers stripped.
- [X] T031 [P] [US2] Unit tests for the gates in `internal/publish/gates_test.go`: default branch, not ahead, disallowed path, secret detected (tree and `base..branch` history), pre-commit failure.
- [X] T031a [P] [US2] Unit test: a secret committed then removed on the branch is refused with `secret-in-history`.
- [X] T032 [P] [US2] envtest for annotation handling and single-flight in `internal/controller/publish_test.go`: new value starts a Job, same value does not, invalid value refuses, in-flight refuses.
- [X] T033 [P] [US2] Contract test for `joczbox.publish/v1` in `internal/publish/contract_test.go`, including "succeeded without PR URL is a failure".
- [X] T033a [P] [US2] Unit test for the Forgejo Job environment: `FORGE_URL`, `FORGE_API_URL`, `FORGEJO_TOKEN` from `joczbox-forgejo`, and the OIDC keys from `joczbox-operator-oidc`; no literal token.

### Implementation

- [X] T034 [US2] Implement sanitisation in `internal/publish/sanitise.go`.
- [X] T035 [US2] Implement the gates in `internal/publish/gates.go` (branch, ahead, paths, secret, commit checks), each returning a `reason`.
- [X] T036 [US2] Implement the publish Job builder in `internal/publish/job.go` per contract §3, retargeted to Forgejo; default push Secret `joczbox-forgejo`.
- [X] T037 [US2] Implement publish orchestration in `internal/controller/publish.go`: annotation → validation → single-flight → Job → result → status/metrics; invalid values refuse without a Job; record `WorkspaceStatus.publish.base` from the seeded default branch.
- [X] T038 [IMG] Implement `images/publish/publish.sh`: mint the CLI token from the OIDC env, `openshell sandbox download`, sanitise, gates, push to Forgejo with `FORGEJO_TOKEN`, open the PR through `POST /api/v1/repos/<owner>/example-repo/pulls`, write `RESULT_PATH`; exit non-zero on any refusal. Secret scan covers `base..branch` and the final tree; redact the token.
- [X] T038a [P] [US2] Unit test: a sentinel token passed to the publish script never appears in its stdout/stderr, the result file, events or status.
- [X] T038b [P] [IMG] Shell test `images/publish/test/publish-test.sh`: a local bare remote + stub gateway/forge API proves the branch gate, the path gate, the push and the PR call.
- [X] T039 [US2] Wire the reconcile path: publish only when the workspace is `Ready` and seeded; a publish never blocks exposure.
- [X] T040 [US2] Add the publish annotation and refusal reasons to `docs/write-mode.md` and `docs/crd-reference.md`.
- [X] T041 [US2] **Security flip**: stop injecting `FORGEJO_TOKEN` at create (`internal/controller/credentials.go`) and keep the `forgejo` egress rule; update `internal/controller/create_test.go` and `credentials_test.go` expectations. The publish Job remains the only writer.
- [X] T042 [US2] Live publish per quickstart §2–§3 (`legacy-workspace`, valid branch + each refusal); record evidence in the feature directory.

**Checkpoint**: US2 works; the long-lived workspace no longer holds a write credential.

---

## Phase 5: User Story 3 — Credential relief (P2)

**Goal**: the push credential lives in the gateway; the publish environment holds a placeholder only.

**Independent Test**: inspect the publish environment and the gateway; the environment has a placeholder, the gateway reports the credential, and a publish still succeeds.

### Tests

- [X] T043 [P] [US3] Unit test for provider selection and placeholder assertion in `internal/publish/credential_test.go`.
- [X] T044 [P] [US3] envtest assertion that the create path injects no credential and the publish provider is attached only to the publish sandbox (`publish_test.go` provider-only case: provider in `CreateSpec.Providers`, no `PUSH_TOKEN` in the gate Job, publish SA OIDC-only).

### Implementation

- [X] T045 [US3] Define the `joczbox-forgejo-push` provider profile (Forgejo `443`, `rest`, read-write, git remote helpers + curl) in `config/bootstrap/forgejo-push-profile.yaml`; document import, provider creation from `joczbox-forgejo`, and rotation. **Admin hand-off:** `openshell profile import` requires workspace admin.
- [X] T046 [US3] Replace the publish Job's delivery step with a short-lived publish sandbox that has the provider attached (keep the semantic gates before the sandbox).
- [X] T047 [US3] Remove `PUSH_TOKEN` from the Job environment and its Role grant; the provider sandbox holds the placeholder. The direct Job fallback was removed, so this is unconditional.
- [X] T048 [US3] Live publish through the placeholder per quickstart §4; record evidence, including the gateway credential holder. Blocked until an admin imports `joczbox-forgejo-push`.
- [X] T049 [US3] Update `docs/write-mode.md` and `specs/003-workspace-seed-and-publish/contracts/workspace-seed-publish.md` with the final credential flow and the admin hand-off.

**Checkpoint**: all three stories complete; no long-lived environment holds a usable write credential.

---

## Phase 7: Merge readiness (final decisions)

- [X] T055 Remove the raw `GH_TOKEN` injection from workspace create; update tests, docs and samples. No forge credential enters a new workspace; `legacy-workspace` is a pre-change exception.
- [X] T056 Make the provider sandbox the only publish path; remove the direct Job push and `PUSH_TOKEN`, and reduce the publish SA to the OIDC Secret.
- [X] T057 Add the write-mode deployment config: `--publish-provider`, `--publish-policy-profile`, pinned `--job-image`, and the `joczbox-publish-policy` ConfigMap manifest.
- [X] T058 Harden the seed read token: pass it through `GIT_CONFIG_*`, not the git argv; update the shell test.
- [X] T059 Amend FR-004/SC-001 for the one-time UI registration fallback and FR-013/SC-005/SC-006 for the seeded-snapshot read model.
- [X] T060 Rewrite `spec.md`, `plan.md`, `research.md`, `data-model.md`, `quickstart.md`, `contracts/` and this ledger to the Forgejo/provider design.
- [X] T061 Merge `003-workspace-seed-and-publish` into `main` locally and run `make test`/`make lint` on `main`.
- [ ] T062 Push `main` to the operator remote and `joczbox-image` `main` to gogs. The operator `origin` push is a normal fast-forward; the operator **gogs** remote still has the pre-rewrite `main`, so it needs `--force-with-lease`. Both remotes require credentials: the GitHub token is invalid and gogs prompts for a username. The local `main` merges are complete and green.

## Phase 6: Polish and cross-cutting

- [X] T050 [P] Update `README.md` (flags, lifecycle), `docs/write-mode.md` (seed/publish runbook), `docs/crd-reference.md` (new fields/conditions).
- [X] T051 [P] Extend `test/guardrails` for: no credential in status/events/logs/**result file**, no cluster-scoped objects, Job manifests labelled and owned.
- [X] T052 Run `make test` and `make lint`; confirm controller coverage ≥80% on new packages and every refusal branch exercised.
- [X] T053 Full quickstart on a fresh workspace: seed (`example-workspace`), verify the layout, publish `agent/example-workspace` through the provider sandbox (PR #4), clean up. Evidence in `live-evidence.md`.
- [X] T054 `oczjflow plan link github.com/joczbox 0003 specs/003-workspace-seed-and-publish` and update the plan's revision history.

---

## Dependencies & Execution Order

- Phase 1 → Phase 2 → US1/US2 (parallel after Phase 2) → US3 (after US2) → Polish.
- T041 (security flip) MUST follow T037–T038 (publish working).
- T045–T047 (US3) MUST follow T041 and a successful live publish.
- T027/T038 (image scripts) are prerequisites for the live tasks T029/T042/T048.
- T028a unblocks the operator seed Job (T029).
- T031a runs with T031; T037 records the base from `status.seed.repos[].defaultBranch` (T022).

## Parallel Opportunities

- T003/T004, T009–T011, T016/T017.
- US1 tests T018–T021 and T021a; US2 tests T030–T033a and T038a/T038b.
- US1 T022/T022a and US2 T034/T035 are independent until their orchestration tasks.

## Implementation Strategy

1. Phases 1–2, then **US1** (MVP: a work-ready workspace), validate live.
2. **US2** (Forgejo publish + security flip), validate every refusal live.
3. **US3** (credential relief), validate the placeholder live after the admin hand-off.
4. Polish: docs, guardrails, coverage, plan link.
