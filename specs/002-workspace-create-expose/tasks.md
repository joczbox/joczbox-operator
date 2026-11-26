# Tasks: Create and expose a workspace

**Input**: Design documents from `/specs/002-workspace-create-expose/`

**Prerequisites**: spec.md, plan.md, research.md, data-model.md, contracts/

**Tests**: Required. The constitution's Testability principle and the plan's
layers (unit, envtest, recording client, live end-to-end) apply.

**Organization**: Tasks are grouped by user story. US1 and US2 are P1 and
comprise the usable-workspace MVP; US3 and US4 are P2 and make it durable and
safe. Plan 0003 (policy updates, seeding, rollout) and 0004 (relay, second org)
are later increments and are not tasked here.

## Format: `[ID] [P?] [Story] Description`

- **[P]**: can run in parallel (different files, no dependencies)
- **[Story]**: US1 create, US2 expose, US3 credentials, US4 delete
- Paths are repository-relative.

## Path Conventions

Single Go module: `cmd/`, `api/`, `internal/`, `config/`, `hack/`, `test/`.

---

## Phase 1: Setup

- [x] T001 Create the feature branch and artifacts (`specs/002-workspace-create-expose/`) from plan 0002
- [x] T002 Extend `api/v1alpha1/workspace_types.go`: `exposure.baseDomain`, `exposure.serviceName`, `policyProfile`, `status.imageDigest`, `ConditionExposed`, reasons (`ExposureReady`, `ExposureDisabled`, `GatewayExposeFailed`, `RouteNotApplied`, `BaseDomainMissing`, `WritesDisabled`, `DeleteConfirmationRequired`, `ImagePullDenied`), annotation `confirm-delete`; regenerate deepcopy and CRD
- [x] T003 Add `--enable-writes` (default false), `--gateway-base-domain`, `--gateway-listener` (default `example-gateway-listener`), `--default-image`; build the writer in `internal/wiring` only when enabled; a nil writer yields `WritesDisabled`
- [x] T004 Extend RBAC markers: `rolebindings` (get/list/watch/create/update/patch), `secrets` (get/list/watch/create/update/patch), `configmaps` get, `imagestreams`/`imagestreamtags` get; regenerate and assert the role stays namespaced
- [x] T005 `config/bootstrap/gateway-route-role.yaml`: Role + RoleBinding in the gateway namespace for `httproutes` and `backendtrafficpolicies`, with a README explaining why and when to apply
- [x] T006 Policy profile: loader structs for the YAML and a sample ConfigMap manifest

## Phase 2: Foundational

- [x] T007 `internal/gateway/writer.go`: `Writer` interface and `CreateSpec`, separate from `Gateway`
- [x] T008 `internal/gateway/sdk_writer.go`: SDK implementation (create/delete/stop/start/expose/unexpose/exec) with the taxonomy mapping and timeouts
- [x] T009 Writer fake and unit tests: `AlreadyExists`, `AllowMissing`, idempotent expose, delete-timeout retry, exec failure
- [x] T010 Policy loader tests: YAML → SDK struct, including parity against `joczbox-image`'s `scripts/k8s-sandbox-policy.yaml` field by field
- [x] T011 Image resolution tests and implementation: digest → stream → default; report the digest
- [x] T012 Credential manager tests and implementation: generate-once password, read runtime/GitHub Secrets, build env, redaction
- [x] T013 Image-pull RoleBinding reconciler and tests for the workspace-namespace service account
- [x] T014 envtest baseline: writes disabled refuses create/delete with `WritesDisabled`; the recording client records zero writes

## Phase 3: User Story 1 — Create from one manifest (P1)

- [x] T015 [P] [US1] envtest: empty pin creates `<cr>` with image, policy and ownership labels
- [x] T016 [P] [US1] envtest: set pin adopts; set-but-missing errors; a foreign same-name sandbox is refused
- [x] T017 [P] [US1] envtest: re-apply is a no-op; unrelated spec edits do not recreate
- [x] T018 [US1] Implement name, ownership and collision resolution
- [x] T019 [US1] Implement the create flow (password, pull grant, `CreateSandbox`, `imageDigest`)
- [x] T020 [US1] Implement the adopt path and the create/adopt conditions
- [x] T021 [US1] Status and metrics for create outcomes
- [x] T022 [US1] Live: create a second workspace and verify `Ready`; leave it for the delete task

## Phase 4: User Story 2 — Expose the service (P1)

- [x] T023 [P] [US2] envtest: exposure applies the gateway service and the route objects; `Exposed=True`; endpoint reported
- [x] T024 [P] [US2] envtest: removing exposure deletes both; re-applying is idempotent; a route failure keeps the sandbox
- [x] T025 [US2] Implement `Expose`/`Unexpose` and server-side apply of `HTTPRoute`/`BackendTrafficPolicy` with owner references
- [x] T026 [US2] Implement the `Exposed` condition and base-domain validation
- [x] T027 [US2] Pairing Secret: `Exec` `k8s-pair` when ready, write `joczbox-pairing-<name>`, never log the URL
- [x] T028 [US2] Live: verify the host answers and the route exists; capture the pairing link — evidence in `live-results.md`

## Phase 5: User Story 3 — Credentials survive a recreate (P2)

- [x] T029 [P] [US3] Unit/envtest: password generated once, unchanged across recreate, absent from status and logs
- [x] T030 [P] [US3] envtest: the pull RoleBinding is created and updated for the sandbox service account
- [x] T031 [US3] Implement generation, persistence, env building and the pull grant
- [x] T032 [US3] Live: delete the test sandbox out of band, verify it is recreated with the same password — evidence in `live-results.md`

## Phase 6: User Story 4 — Delete safely (P2)

- [x] T033 [P] [US4] envtest: delete without confirmation refuses and changes nothing; with confirmation removes and releases the finalizer only on verified absence
- [x] T034 [US4] Implement the deletion flow: order, retries, verification, route/Secret cleanup
- [x] T035 [US4] Live: delete the test workspace with confirmation; verify the sandbox, PVC, service and route are gone and `sandbox-1` is untouched — evidence in `live-results.md`

## Phase 7: Polish & Cross-Cutting

- [x] T036 [P] Metrics for write outcomes and the `Exposed` state; docs for each series
- [x] T037 [P] Golden fixture for a created workspace; parity diff against the live status
- [x] T038 [P] Docs: README, shadow/creation runbook, CRD reference, write-mode warning, bootstrap instructions
- [x] T039 [P] Coverage floors and CI guards: no writes when disabled, no ClusterRole, no secret in status/logs/fixtures, the route Role lives only in `config/bootstrap`
- [x] T040 Record the results in the feature directory and link the spec to plan 0002

## Dependencies & Execution Order

- Setup → Foundational → US1 → US2 → US3 → US4 → Polish.
- US2 depends on US1 (a sandbox must exist to expose).
- US3 can start after US1; it only needs a created sandbox to verify.
- US4 depends on US1; it does not depend on US2, but the live test wants a fully
  created and exposed workspace.
- T022/T028/T032/T035 are the live checkpoints; they require the cluster and the
  bootstrap grants.

## Parallel Opportunities

- T002–T006 (setup) are mostly independent; T005 and T006 are files.
- T010–T013 (policy, image, credentials, pull) can run in parallel after T007.
- T015–T017 and T023–T024 are tests-first and parallel within their stories.

## Implementation Strategy

1. **MVP**: Setup + Foundational + US1 + US2 — one manifest creates and exposes a
   workspace.
2. **Durability**: US3 — the password survives recreates and the image pulls.
3. **Safety**: US4 — confirmation-gated deletion.
4. Stop at each live checkpoint and validate independently. Do not implement
   policy updates, seeding or rollout here (plan 0003).

## Notes

- Never create a sandbox when a pin is set; never adopt a foreign same-name
  sandbox.
- Never write outside `joczbox` and the gateway namespace's two route kinds.
- Never delete a PVC, Service or Sandbox CR through the Kubernetes API.
- Commit after each task or logical group; keep branch
  `002-workspace-create-expose`.
