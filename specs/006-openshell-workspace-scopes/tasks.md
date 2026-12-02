# Tasks: one OpenShell workspace scope per installation

`[P]` marks tasks that touch different files and can run in parallel.

## Phase 1: Setup

- [x] T001 Add `--openshell-workspace` (default `default`) to `cmd/main.go` and the wiring config; pass it into the reconciler
- [x] T002 [P] Unit test for the flag's default and environment form in `cmd/main_test.go`
- [x] T003 Replace the `gateway.Workspace` constant with a scope parameter on `SDK` and `SDKWriter`; every call site takes it
- [x] T004 [P] Adapter test: a fake client records the scope passed to each call

## Phase 2: Foundational

- [x] T005 Hold the scope on the reconciler and render it in the exposure host template (`<scope>--<sandbox>--<service>`)
- [x] T006 [P] Exposure unit test for the hostname template, including the `default` case
- [x] T007 Report the scope in `status.openshellWorkspace`
- [x] T008 [P] Status test for the new field

## Phase 3: User Story 1 — two installations, no shared names (P1)

- [ ] T009 [US1] **Deferred to the live proof (T028)**: the fake gateway has no scope dimension, so a two-scope envtest would be tautological. The scope is proven per call by `TestSDKScope` and cross-scope isolation by T028
- [ ] T010 [P] [US1] **Deferred to the live proof (T028)** with T009
- [ ] T011 [P] [US1] **Deferred to the live proof (T028)** with T009

## Phase 4: User Story 2 — the scope enforces the provider (P1)

- [x] T012 [US2] Preflight `Workspaces().Get(ctx, scope)` and report `Ready=False/GatewayScopeMissing` naming the scope, before any write
- [x] T013 [US2] Run the preflight on the converge path too, so an adopted sandbox is covered
- [x] T014 [P] [US2] envtest: a remote-class workspace in a scope without the remote provider is refused by the gateway, with no sandbox
- [x] T015 [P] [US2] envtest: a missing scope reports the condition and writes nothing

## Phase 5: User Story 3 — jobs follow the installation (P2)

- [x] T016 [US3] Add the scope to `seed.JobSpec` and `publish.JobSpec`, and set `OPENSHELL_WORKSPACE` on both Jobs
- [x] T017 [US3] Image: pass `--workspace "$OPENSHELL_WORKSPACE"` to every `openshell` resource command in the seed, publish and task scripts; never hardcode `default`
- [x] T018 [P] [US3] Image contract test: the variable reaches every call and no script hardcodes `--workspace default`
- [x] T019 [P] [US3] Operator test: the Job spec carries the configured scope

## Phase 6: User Story 4 — missing scope diagnosed (P2)

- [x] T020 [US4] Distinguish `GatewayScopeMissing` from a gateway outage in the failure taxonomy, so the retry behaviour differs
- [x] T021 [P] [US4] Unit test for the classification

## Phase 7: User Story 5 — retiring an environment (P3)

- [x] T022 [US5] Runbook: scope creation, membership, decommissioning by scope delete, the warning that a scope name is permanent (no rename exists), and a scope with no inference provider as a supported configuration
- [x] T023 [P] [US5] Install overlays set `--openshell-workspace` per environment
- [x] T024 [P] [US5] Document that the `d-`/`p-` prefix retires while the 19-character limit stays

## Phase 8: Polish and release

- [x] T025 Remove the prefix convention from `config/install/README.md`, `config/install/{dev,prod}` and spec 005's install notes
- [ ] T026 Release note: hostnames change for an installation that adopts a scope; a wildcard certificate covers the names
- [x] T027 Run `make generate manifests && make test && make test-race && make lint && hack/coverage.sh`; image `hack/test.sh`
- [ ] T028 Live proof: two scopes, identical names, provider refusal, a scope carrying no provider, Job locality, hostname, missing scope; then `releases/<version>.yaml` and tag

## Dependencies

- T003 blocks T004–T015.
- T005/T007 depend on T003.
- US3 (T016–T019) depends on T016 only for the operator side; the image side
  (T017/T018) can proceed in parallel in `joczbox-image`.
- US5 is documentation; it can proceed once the flag exists (T001).
- T028 needs a release decision (the version) and both scopes created.

## Parallel example

```text
# After T003:
T004 adapter test | T006 exposure test | T008 status test

# Image side, in joczbox-image:
T017 scripts | T018 contract test

# Documentation:
T022 runbook | T023 overlays | T024 prefix retirement
```
