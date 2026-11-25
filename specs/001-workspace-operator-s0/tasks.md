# Tasks: Read-only Workspace Operator (S0)

**Input**: Design documents from `/specs/001-workspace-operator-s0/`

**Prerequisites**: plan.md, spec.md, research.md, data-model.md, contracts/

**Tests**: Included — the specification and constitution require them
(Testability principle), and the plan defines unit/envtest/golden layers.

**Organization**: Tasks are grouped by user story. US1 and US2 are both P1 and
comprise this increment; P2/P3 from the spec are later increments and are not
tasked here.

**Status (2026-11-25)**: every S0 task is complete. Two items are **deferred by
decision** rather than open work — T012 (re-scoped into S4 credential
provisioning) and T034 (events, until a consumer exists). They are recorded at
the end of this file so the phases read as history, not a backlog.

## Format: `[ID] [P?] [Story] Description`

- **[P]**: Can run in parallel (different files, no dependencies)
- **[Story]**: US1 (trustworthy status) or US2 (provable read-only)
- Paths are repository-relative.

## Path Conventions

Single Go module at the repository root (kubebuilder v4.16): `cmd/main.go`,
`api/`, `internal/`, `config/`, `hack/`, `test/`.

---

## Phase 1: Setup (Shared Infrastructure)

**Purpose**: Module scaffold, pinned dependencies, build and CI plumbing.

- [x] T001 Initialize the kubebuilder v4 project (`go.mod`, `PROJECT`, `main.go` skeleton) for module `github.com/joczbox/joczbox-operator`
- [x] T002 [P] Pin dependencies in `go.mod`: controller-runtime v0.24.1, k8s.io/* v0.36.3, `github.com/ai-openshell/sdk-go` v0.1.7, `github.com/openshift-online/hypershell/components/sdk-go`, ginkgo/gomega
- [x] T003 [P] Add `Makefile` targets (generate, manifests, install, test, lint, docker-build, deploy, undeploy) and `.golangci.yml`
- [x] T004 [P] Add CI workflow: build, vet, lint, unit + envtest, golden parity, no-secret scan, SDK/gateway compatibility spike
- [x] T005 [P] Create `config/{crd,rbac,manager,samples,default}` kustomize skeleton with read-only RBAC markers

**Checkpoint**: `make build` and `make test` run (empty suites).

---

## Phase 2: Foundational (Blocking Prerequisites)

**Purpose**: Types, error taxonomy, status helpers and both external adapters.
**⚠️ CRITICAL**: No user-story work starts until this phase is complete.

- [x] T006 [P] `api/v1alpha1/workspace_types.go`: Spec/Status structs per data-model, `conditions`, `boundSpec`, printer columns (`Ready`, `Sandbox`, `Age`), validation markers
- [x] T007 Generate deepcopy and CRD manifests (`make generate manifests`); commit `zz_generated.deepcopy.go` and `config/crd`
- [x] T008 [P] `internal/controller/errors.go`: `ValidationError`/`TransientError` with `ConditionReason`, `New*` constructors
- [x] T009 [P] `internal/controller/status.go`: condition helpers (`SetStatusConditionWithGeneration`), phase derivation, `boundSpec` snapshot helpers
- [x] T010 [P] `internal/hypershell/client.go`: interface + SDK client (base URL, service-account token, timeouts)
- [x] T011 [P] `internal/hypershell/discovery.go`: `FindGateway` (name/namespace), fail closed on 0/>1, config override + grpcroutes fallback switch
- [x] T013 [P] `internal/gateway/gateway.go`: read-only interface (`Status`, `GetSandbox`, `ListSandboxes`, `ListServices`, `PolicyStatus`) and types
- [x] T014 `internal/gateway/sdk.go`: SDK adapter, typed error mapping to the controller taxonomy, per-call timeout, no logging of credentials
- [x] T015 [P] Fakes for both adapters in `internal/{gateway,hypershell}/fake` (or SDK fake wrapper) used by unit and envtest
- [x] T016 `main.go`: manager wiring, `--read-only` (default true), `--resync` (60s), probes, leader election off, startup probe calling `FindGateway`
- [x] T017 [P] envtest suite `internal/controller/suite_test.go`: install CRDs, start manager, helpers for fake adapters
- [x] T018 [P] RBAC markers: a `Role` with `secrets` get, `workspaces` get/list/watch and `workspaces/status` get/patch/update. `hack/namespaced-rbac.sh` rewrites the generated ClusterRole and refuses cluster-scoped rules; the grpcroutes fallback and its ConfigMap/Secret grants were removed with decision Q1.

**Checkpoint**: Manager starts with fakes, CRD installs, adapters unit-tested.

---

## Phase 3: User Story 1 — Trustworthy read-only status (P1) 🎯 MVP

**Goal**: Report phase, sandbox, endpoint, gateway/policy versions and
conditions from reads only; idempotent and honest under failure.

**Independent Test**: Apply a sample `Workspace` adopting `sandbox-1`; verify
status and conditions against a captured baseline twice.

### Tests first (must fail before implementation)

- [x] T019 [P] [US1] envtest: Ready baseline for an adopted sandbox (`spec.sandbox.name`)
- [x] T020 [P] [US1] envtest: two reconciles produce identical status (no churn)
- [x] T021 [P] [US1] envtest: gateway unreachable → `GatewayReachable=False`, last phase preserved
- [x] T022 [P] [US1] unit: credential expiry → refresh once → condition returns True
- [x] T023 [P] [US1] envtest: two CRs claim one sandbox → both `DuplicateClaim`, neither Ready
- [x] T024 [P] [US1] envtest: pinned sandbox missing → `SandboxNotFound`, no create attempted

### Implementation

- [x] T025 [US1] `internal/controller/workspace_controller.go`: Reconcile skeleton (fetch CR, resolve sandbox name, early-return on generation no-op)
- [x] T026 [US1] Watch `Workspace` and read-only `agents.x-k8s.io` `Sandbox` with `EnqueueRequestForOwner`/name mapping; predicates for generation and annotation
- [x] T027 [US1] Status derivation: phase, `sandboxName`, `gateway{name,namespace,endpoint,version,reachable}`, `exposedServices`, `policyVersion`
- [x] T028 [US1] Conditions `Valid`, `Deployed`, `Ready`, `GatewayReachable` with `observedGeneration` and reason mapping from the error taxonomy
- [x] T029 [US1] `status.boundSpec` snapshot on successful validation; never overwrite on validation failure
- [x] T030 [US1] Duplicate-claim detection across `Workspace` resources; `DuplicateClaim` condition
- [x] T031 [US1] Pinned-but-missing handling; never create a differently named sandbox
- [x] T032 [US1] Idempotent status write: compare before update; no event noise on unchanged state
- [x] T033 [US1] Resync `RequeueAfter` and `reconcile` annotation trigger

**Checkpoint**: US1 demonstrable on the live sandbox with the shell untouched.

---

## Phase 4: User Story 2 — Provably safe shadow mode (P1)

**Goal**: Make read-only structural, and prove it.

**Independent Test**: Deploy with shipped RBAC, run a smoke cycle, show zero
writes except status.

- [x] T035 [P] [US2] Test: rendered RBAC contains no create/update/patch/delete verbs beyond status
- [x] T036 [P] [US2] Test: gateway interface has no write methods (compile-time assertion + reflection scan)
- [x] T037 [P] [US2] Test: `--read-only=false` is rejected in S0 builds; default is true
- [x] T038 [US2] envtest recording client: assert only status subresource writes occur during a full reconcile
- [x] T039 [US2] `hack/no-secrets.sh`: scan status/events/logs/fixtures for secret-like values; wire into CI
- [x] T040 [US2] Test: deleting the CR removes nothing (no finalizer, no remote delete)
- [x] T041 [US2] Startup self-test: failure yields `GatewayReachable=False` without crash-loop

**Checkpoint**: Audit evidence recorded; shadow deployment approved.

---

## Phase 4a: Namespaced deployment model

- [x] T050 Document cross-namespace access target by target (`docs/cross-namespace-access.md`): hypershell and the OpenShell gateway are network + credential, needing no Kubernetes RBAC; the agent-sandbox `Sandbox` is the only foreign object and S0 does not read it. The optional grant is namespaced, `get`-only, inert by default, and guarded by tests.

- [x] T049 Contain the operator to one project namespace with Role/RoleBinding only: `hack/namespaced-rbac.sh` rewrites the generated ClusterRole to a Role and refuses cluster-scoped rules; the deploy bundle is Deployment/ServiceAccount/Role/RoleBinding/Service in `joczbox`; the cache is scoped with `--namespace`; metrics move to plain HTTP `:8080` (authn/authz needs cluster scope); leader election, metrics-auth and human-role ClusterRoles removed; the Sandbox CR is no longer watched or permitted; guardrail tests assert every part of this.

## Phase 4b: Credential and gateway lifetime (FR-004, FR-005, SC-006)

- [x] T052 [US1] Two platform grants: the management API (`aud=hypershell-api`) and the gateway (`aud=<gateway client>`) cannot share a Keycloak client — the platform's reconciler owns its clients' mappers. `hypershell.Credentials` reads both from one Secret; the wiring builds each client from its own grant; `normalizeEndpoint` converts the record URL to `host:port`; `Status` proves reachability with a sandbox list instead of the admin-only health RPC.
- [x] T051 [US1] Renewable platform credential and gateway re-discovery: shared `internal/token` source (leeway renewal, invalidation, redaction) used by both the gateway and platform clients; the platform client mints per call and drops a rejected token; the gateway adapter exposes `Retarget`, separate from the read-only `Gateway` interface; the controller re-resolves on a failed read and every 5 minutes, retargets when the endpoint moves, and bounds failure-driven re-discovery. Adapters now resolve in the background with exponential backoff, so health and readiness answer immediately and an unavailable platform is a condition, not a delayed rollout (SC-006). Envtest proves endpoint A→B without a restart; a real HTTP OIDC+platform fake proves fail-closed discovery, dedupe and token reuse — and caught a nil `ListOptions` panic in the SDK's `ListAll`.

## Phase 4c: Bootstrap durability and fixture shape

- [x] T053 `verify` subcommand plus an optional `verify` CronJob (`config/verify`): the check performs exactly the reconciler's reads with the operator's own ServiceAccount, so a realm rebuild, a revoked service account, a lost binding or membership is visible without an admin credential.
- [x] T054 Report both the platform endpoint and the dial address (`gateway.endpoint` vs `gateway.address`); golden redaction now preserves scheme and port, with `hack/check-golden-scripts.sh` proving that a port change fails parity and a host change does not. Fixture re-captured deliberately.
- [x] T055 `hack/bootstrap-platform.sh`: idempotent platform bootstrap (client + audience, viewer binding, gateway service account + Secret, workspace membership) with the two platform-side writes gated on `PLATFORM_ADMIN=yes`. Re-scope note for T012: credential provisioning in S4 is these four acts, not one `EnsureServiceAccount`.

## Phase 5: Polish & Cross-Cutting Concerns

- [x] T042 [P] `hack/capture-golden.sh` and `hack/parity-diff.sh` with redaction and normalisation: status-only capture, volatile fields dropped, lists sorted, hostnames redacted with `--redact-hosts`, `--from-file` for offline validation, and parity exit codes 0/1/2. Validated offline against identical and drifted fixtures; the live capture happens with T047
- [x] T043 [P] Metrics (`reconcile_total`, `gateway_request_duration_seconds`, `gateway_auth_failures_total`) and health endpoints
- [x] T044 [P] Documentation: operator README, shadow runbook, CRD reference
- [x] T045 [P] Coverage ratchet in CI (≥80% new packages, 100% error-classification branches)
- [x] T046 [P] SDK/gateway and hypershell compatibility test (read-only spike) in CI
- [x] T047 Validate `quickstart.md` end to end in the `joczbox` namespace: CRD, namespaced bundle from the in-cluster ImageStream reference, adoption, four conditions True, live gateway reads (version, policy 1, one exposed service), RBAC and audit checks, and the behavioural exercises. Image `sha256:5ef2652c…`.
- [x] T048 Record shadow results (SC-001…SC-006) in `specs/001-workspace-operator-s0/shadow-results.md`: five PASS with live evidence, SC-004 covered by envtest (not induced live), the platform bootstrap, and the six findings that changed the code (audience split, endpoint URL normalisation, admin-only health RPC, workspace membership, buildah `.dockerignore`, nil `ListOptions`).

---

## Deferred by decision (carried forward, not open S0 work)

- **T012 → S4 credential provisioning.** `LoadCredential`/`LoadCredentials` is
  implemented and live (two grants, redacted errors). The second half,
  `EnsureServiceAccount`, was too small a frame: the live run showed it is four
  acts with different owners and privileges — create the platform client with the
  `hypershell-api` audience, grant `gateway:viewer`, provision the gateway
  service account and Secret, and grant gateway workspace membership. Two of the
  four need an identity the operator must never hold. They are scripted in
  `hack/bootstrap-platform.sh`; S4 turns that into a manifest plus rotation.

- **T034 → events, when a consumer exists.** S0 emits no events, which keeps the
  audit claim exactly "status-only writes" (SC-002). The only consumer today is
  `kubectl describe`; the console and relay read status. Revisit when a component
  consumes events: the change needs `events` create/patch in the project Role,
  the recording-client test extended to allow exactly those writes, and the audit
  wording updated to "status + events".

## Dependencies & Execution Order

- **Setup (Phase 1)** → **Foundational (Phase 2)** → **US1 (Phase 3)** → **US2
  (Phase 4)** → **Polish (Phase 5)**.
- US1 and US2 may run in parallel once Phase 2 completes, but US2's recording
  test relies on US1's reconciler existing; sequence them if staffed by one pair.
- Within US1: tests T019–T024 first; then T025–T027; conditions/`boundSpec`
  (T028–T029) before duplicate/pinned handling (T030–T031); idempotency and
  resync last.
- Polish tasks are independent except T047/T048, which require US1+US2.

## Parallel Opportunities

- T002–T005 (setup) in parallel.
- T006–T015 (types/adapters) largely parallel: API types, error/status helpers,
  both adapter packages, fakes.
- All US1 tests T019–T024 in parallel; all US2 guard tests T035–T037 in parallel.
- Golden scripts, metrics, docs and coverage tasks (T042–T046) in parallel.

## Implementation Strategy

1. **MVP**: Phases 1–3 — a trustworthy read-only status for `sandbox-1`.
2. **Safety proof**: Phase 4 — RBAC/audit evidence; this is the adoption gate.
3. **Hardening**: Phase 5 — fixtures, metrics, docs, coverage, compatibility.

Stop at each checkpoint and validate independently; do not start S1 work
(conditions/events/metrics beyond S0, or any write path) in this feature.

## Notes

- [P] = different files, no dependencies.
- Tests precede implementation within each story.
- Commit after each task or logical group; keep the branch
  `001-workspace-operator-s0`.
- Never add write verbs, finalizers, or gateway write calls in this feature.
