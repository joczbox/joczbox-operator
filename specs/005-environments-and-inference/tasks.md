# Tasks: environments and inference classes

Task list for spec 005 / plan 0006. Work in order; tests before implementation
within a user story. `[P]` marks tasks that touch different files and can run in
parallel.

## Phase 1: Setup

- [x] T001 Add `InferenceClass`, `WorkspaceSpec.Inference` and `WorkspaceStatus.Inference` (optional, enum `local|remote`) in `api/v1alpha1/workspace_types.go`; run `make generate manifests`
- [x] T002 Add reasons `InferenceForbidden`, `ProviderNotAllowed`, `InferenceImmutable`, `ProviderRejected` to the condition vocabulary
- [x] T003 [P] Extend `docs/crd-reference.md` and the README with the inference field, the allowlist flags and the naming convention (pending implementation notes)

## Phase 2: Foundational

- [x] T004 Add `--allowed-inference-providers` (default `local-llm,remote-rh-enmaas`, comma-tolerant; constrains inference providers only) and `--require-inference` (empty|local|remote) to `cmd/main.go` and the reconciler
- [x] T005 [P] Unit tests for flag parsing and the default allowlist in `cmd/main_test.go`
- [x] T006 [P] Table tests for `ValidateInference` and `ValidateProviders` (allowed, forbidden, unlisted, absent-therefore-local, name too long) in `internal/controller/validation_inference_test.go`
- [x] T007 Resolve the inference provider from the class in `internal/controller/providers.go`; keep `spec.providers` for extras only

## Phase 3: User Story 1 — declare the class (P1)

- [x] T008 [US1] Reject a forbidden effective class and an unlisted inference provider, before create, in `internal/controller/validation.go`
- [x] T009 [US1] Attach exactly one inference provider at create and converge an adopted sandbox to the same set in `providers.go`
- [x] T010 [US1] Report `status.inference` and the sorted `status.providers` the sandbox actually carries in `internal/controller/status.go` (or the reconciler tail)
- [x] T011 [P] [US1] envtest: local workspace carries `local-llm` and not `remote-rh-enmaas`, and the reverse, in `internal/controller/inference_test.go`
- [x] T012 [P] [US1] envtest: an unlisted provider and a forbidden class each report `Valid=False` and create no sandbox
- [x] T013 [P] [US1] envtest: a workspace without the field reconciles as local, carries `local-llm`, and reports `InferenceImplicit`

## Phase 4: User Story 2 — both modes on both classes (P1)

- [x] T014 [US2] Set `JOCZBOX_INFERENCE` in `buildEnvironment` from the effective class (`local` when absent) in `internal/controller/credentials.go`
- [x] T015 [US2] Refuse a class change on a workspace whose sandbox exists (`InferenceImmutable`), leaving the sandbox untouched, in `internal/controller/validation.go` or the reconcile guard
- [x] T016 [P] [US2] envtest: `JOCZBOX_INFERENCE` is present at create for both classes and for a task workspace
- [x] T017 [P] [US2] envtest: the four shapes reconcile with the same assertions except provider and class
- [x] T018 [US2] Image: entrypoint default model follows `JOCZBOX_INFERENCE` in `scripts/k8s-entrypoint.sh`
- [x] T019 [US2] Image: task runner derives `--model` from `JOCZBOX_INFERENCE`, keeping `TASK_MODEL` as the override, in `scripts/k8s-task-run.sh`
- [x] T020 [P] [US2] Image contract test: local selects `lab/…`, remote selects `hosted/…`, `TASK_MODEL` wins, and no `hosted/…` model appears for a local sandbox

## Phase 5: User Story 3 — pin an installation (P2)

- [ ] T021 [US3] Define the release manifest schema and a checked-in `releases/0.1.0-rc.0.yaml`
- [ ] T022 [US3] `hack/apply-release.sh`: CRD → operator → job image → verify, idempotent, refuses a digest the registry does not serve
- [ ] T023 [P] [US3] Document the two-namespace layout in `config/install/{dev,prod}/README.md` (flags, secrets, naming) and that production carries the publish flags, policy profile and job image
- [ ] T024 [P] [US3] Test: applying the manifest twice makes no change, and the recorded digests match the deployment

## Phase 6: User Story 4 — refuse what is not allowed (P2)

- [ ] T025 [US4] Surface a gateway provider rejection as a condition instead of a half-configured sandbox, in `internal/controller/providers.go`
- [ ] T026 [P] [US4] Guardrail: a local-class policy has no hosted endpoint and a remote-class policy has no lab endpoint, in `test/guardrails/inference_test.go`

## Phase 7: Polish and release

- [ ] T027 `hack/crd-compat.sh` with the four rules (removed property, type change, new required, nested default) plus fixtures; wire into `ci.yaml`
- [x] T028 Naming validation: reject a resolved sandbox name over 19 characters (`SandboxNameTooLong`) and document the `d-`/`p-` convention
- [ ] T029 Run `make generate manifests && make test && make test-race && make lint && hack/coverage.sh`; image `hack/test.sh`
- [ ] T030 Update the plan and spec status, add the release note for the stream that carries the feature, and tag the pair

## Dependencies

- Phase 2 blocks Phases 3–6.
- US2's image tasks (T018–T020) do not depend on US1's controller work beyond the
  environment variable existing (T014).
- US3 and US4 are independent of each other; US3 depends on nothing in US1/US2
  except the manifest naming the images.
- T027 must land before the first CRD change that touches a released field.

## Parallel example

```text
# Foundational, after T004:
T005 flags tests      | T006 validation tests | T007 provider selection

# User Story 1:
T011 envtest provider set | T012 refusal cases | T013 legacy workspace

# User Story 2 image side, in the image repository:
T018 entrypoint | T019 task runner | T020 contract test
```
- [ ] T031 Create `remote-rh-enmaas` from the `enmaas` profile in every scope the operator uses (credential from the `joczbox-enmaas` Secret via `hack/bootstrap-providers.sh`), switch the installation flag and the specs, then retire `enmaas` (R11, R14, R16)
- [ ] T033 Replace the fullsend-flavoured `local-llm` instance with one created from `joczbox-local-llm`, so the local class does not inherit a profile marked `inference=false`; the admin probe (two throwaway profiles) decides whether the profile may also be marked inference-capable — the split does not depend on the answer
- [x] T034 Checked-in profile templates with placeholder endpoints plus a site overlay for the real ones; `hack/verify-providers.sh` asserts both instances exist in every scope and declares the expected endpoint
- [ ] T035 Operator preflight: `Providers().Get` reports `ProviderMissing` (or `ProviderMisconfigured`) before a model call instead of a late attach error. The operator identity has no workspace admin role, so read-only is the whole of its provider responsibility
- [ ] T032 Document the required egress per class by role and port in the installation README and the quickstart; assert the profile contains both and the repository contains neither address
- [x] T036 `hack/bootstrap-providers.sh`: default to `joczbox-bootstrap/joczbox-enmaas` (creating the namespace if absent), accept `--from-env` only as an explicit opt-in, create or refresh both providers idempotently, verify each with `provider get`, and refuse to print the credential
- [x] T037 Reject a resolved sandbox name over 19 characters in validation and cover it with a unit test and an envtest
- [x] T038 `InferenceImplicit` condition on a workspace whose class was inferred as local, with an envtest
- [x] T039 Guardrail: the deploy bundle grants the operator no RoleBinding, Role or ClusterRole that reaches `joczbox-bootstrap`
