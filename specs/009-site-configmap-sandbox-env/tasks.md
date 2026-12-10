# Tasks: inject site configuration from a ConfigMap into the agent sandbox

`[P]` marks tasks that touch different files and can run in parallel.

## Phase 1: Setup

- [x] T001 Add `spec.siteConfigMap` (optional string, same name pattern as `spec.policyProfile`) and `status.siteConfig` (`name`, `resourceVersion`) to `api/v1alpha1/workspace_types.go`
- [x] T002 Regenerate CRD and deepcopy: `make generate manifests`
- [x] T003 [P] Add public example `config/samples/joczbox_siteconfigmap.yaml` with placeholder endpoints and models

## Phase 2: Foundational

- [x] T004 Add `SiteConfigMissing` and `SiteConfigInvalid` reasons to `internal/controller/errors.go`
- [x] T005 [P] Implement `internal/controller/site_config.go`: `siteConfigName(ws)`, `loadSiteConfig(ctx, namespace, name)` — read, CRLF-reject, whitelist `HOSTED_LLM_BASE_URL_SITE`, `HOSTED_MODEL`, `OPENCODE_LLM_BASE_URL_SITE`, `OPENCODE_LLM_MODEL`, `DEWEY_EMBEDDING_ENDPOINT_SITE`, `DEWEY_EMBEDDING_MODEL`; ignore unknown keys with a warning; fail closed on missing/invalid map
- [x] T006 [P] Unit tests for `site_config.go`: absent ConfigMap, override present, override missing, CRLF value, unknown key ignored, valid read
- [x] T007 Add `status.siteConfig` write path in `internal/controller/status.go` (name + observed resourceVersion), emitted only on a successful create

## Phase 3: User Story 1 — one image, installation supply (P1) 🎯 MVP

**Goal**: a site ConfigMap is the only per-installation knob; every workspace resolves it without an image rebuild.

**Independent Test**: with the ConfigMap applied, `agent-dev` recreated and a hosted prompt roundtrip succeeds with no image rebuild; a second namespace with a different ConfigMap resolves different endpoints under the same digest.

- [x] T008 [US1] Merge site values into the sandbox environment at create (`internal/controller/create.go`, `credentials.go`): site first, operator-computed last
- [x] T009 [US1] Unit test: operator-computed values win on key collision (runtime password, `JOCZBOX_INFERENCE`, devcontainer marker, pairing URL)
- [x] T010 [P] [US1] Unit test: injection order with all six whitelisted keys present; values are exactly the ConfigMap's values
- [x] T011 [US1] Envtest: `agent-dev` created with the ConfigMap reaches `Ready=True` and `Exposed=True`; `status.siteConfig.name`/`resourceVersion` are set
- [x] T012 [US1] Live proof: recreate `agent-dev` in `joczbox-prod` with no image rebuild; hosted prompt succeeds; scratch-namespace workspace with a different ConfigMap resolves different endpoints under the same digest

## Phase 4: User Story 2 — fail closed by name (P1)

**Goal**: a missing or invalid ConfigMap blocks the create with a named condition before any sandbox exists.

**Independent Test**: remove/corrupt the ConfigMap, apply the Workspace, observe `Valid=False` with the named reason and zero sandbox; repair, reconcile, sandbox is created.

- [x] T013 [US2] Envtest: missing ConfigMap → no sandbox; `Valid=False/SiteConfigMissing` naming the ConfigMap
- [x] T014 [P] [US2] Envtest: value containing CR or LF → `Valid=False/SiteConfigInvalid`, no sandbox, condition names the key without the value
- [x] T015 [P] [US2] Unit test: override `spec.siteConfigMap` naming a nonexistent ConfigMap → `SiteConfigMissing` naming the override
- [x] T016 [US2] Unit test: a whitelisted key present but empty string → `SiteConfigInvalid`; an unsupported key present → ignored with a warning; no non-whitelisted value in the sandbox env

## Phase 5: User Story 3 — drift visible, change deliberate (P2)

**Goal**: running sandboxes are not mutated in place; `status.siteConfig.resourceVersion` records what the sandbox was created with.

**Independent Test**: edit one ConfigMap value, reconcile, assert the running sandbox is unchanged and `status.siteConfig.resourceVersion` still records the create-time generation; deleting and recreating picks up the new value.

- [x] T017 [US3] Unit test: `status.siteConfig` carries `name` and `resourceVersion` after create; absent before
- [x] T018 [US3] Apply the same ConfigMap change and recreation flow as US1 live proof in a scratch namespace; record the outcome
- [x] T019 [P] [US3] Document the change semantics and the override field in `config/install/README.md` (or new `docs/site-configmap.md`); mention the untracked site ConfigMap path

## Phase 6: Polish and gates

- [x] T020 Ensure logs never carry site ConfigMap values (grep the new code paths; events only name the ConfigMap and key set)
- [x] T021 Run full gates: `make generate manifests && make test && make test-race && make lint`; coverage ≥80 % on new files; `hack/crd-compat.sh v0.8.0-rc.0` if a release is cut later
- [x] T022 Update `CHANGELOG.md`; the version/release decision is deferred to the owner at the end

## Dependencies & execution order

- Phase 1 → Phase 2 → Phases 3/4 → Phase 5 → Phase 6
- Phases 3 and 4 share Phase 2; they can run in either order
- No cross-story dependencies beyond Phase 2

## Implementation strategy

MVP is User Story 1 (Phases 1–3): a prod `agent-dev` created with the ConfigMap and a hosted prompt that answers without an image rebuild. User Story 2 lands in the same increment (same create path). User Story 3 is a documentation + test verification pass; the status field is written in Phase 2 anyway.

## Verification

- `make generate manifests && make test && make test-race && make lint`
- Envtest covers create-with/without/invalid ConfigMap
- Live: hosted prompt on `agent-dev` with no image rebuild; scratch-namespace override
- Gates per `AGENTS.md`

## Completion notes (2026-12-10)

- **T012**: recreated `agent-dev` in `joczbox-prod` with operator image `009-site-20261210-r1` (uncached ConfigMap read fix committed as `7ecc4e1`). Sandbox created by the create path (`Deployed=SandboxCreated`); `status.siteConfig.name=joczbox-site`, `resourceVersion=208597163`; sandbox env carries the ConfigMap values (hosted enmaas URL, the lab endpoints from the ConfigMap, models); OpenCode answered a hosted prompt (`ok`) against the hosted model; handed fresh pairing link and zellij token. Prerequisite discovered in prod: the regenerated CRD had not been applied — image code validated fine but `status.siteConfig` was silently pruned until `config/crd/bases/joczbox.kieley.io_workspaces.yaml` was applied (additive only).
- **T018**: created `site-alt-proof` Workspace in `joczbox-prod` (same digest `fd19e8585…`, `spec.siteConfigMap=joczbox-site-alt`) — sandbox env resolved the override ConfigMap's placeholder endpoints (`https://alt.llm.example.test/v1`, `10.255.255.1`), `status.siteConfig.name=joczbox-site-alt`. Proof workspace and ConfigMap deleted after verification. Note: the prod operator is namespace-pinned to `joczbox-prod`, so "another namespace" was proven as a same-namespace `spec.siteConfigMap` override instead of a second namespace.
