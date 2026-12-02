# Tasks: provider credential at boot

`[P]` marks tasks that touch different files and can run in parallel.

## Phase 1: Setup

- [x] T001 Add `status.sandboxID`, `status.providerEnvDeliveredFor`, the `ProviderEnv` condition and its reasons to the API
- [x] T002 [P] Expose the sandbox ID from `internal/gateway.Sandbox` and `toSandbox`

## Phase 2: Delivery

- [x] T003 Add `ensureProviderEnvironment` and the provider-aware service restart command
- [x] T004 Set the sandbox ID and call delivery after provider reconciliation, before exposure/pairing
- [x] T005 Remove the stale pairing Secret after a successful service restart

## Phase 3: Tests

- [x] T006 [P] Unit tests: once per sandbox/provider set, re-delivery on change, local/task skip, read-only, exec failure
- [x] T007 [P] Test that a failed delivery does not record success and retries
- [x] T008 Envtest: a remote workspace reaches `ProviderEnv=True` before `Exposed`

## Phase 4: Live proof

- [x] T009 Build and deploy the operator; create a fresh remote workspace
- [x] T010 Confirm `ProviderEnv=True/ProviderEnvDelivered`, hosted chat works without a manual restart, and a steady reconcile issues no second exec
- [x] T011 Confirm the exec value is an `openshell:` handle, differs from the real key by hash/length, and the main container env has no real key
- [ ] T012 Recreate the remote sandbox; confirm one fresh delivery and a fresh pairing link (unit/envtest covers re-delivery; live recreate deferred to avoid another session reset)

## Phase 5: Release

- [x] T013 Update the image/operator contract notes and the runbook
- [x] T014 Gates: `make generate manifests`, `make test`, `make test-race`, `make lint`, coverage, CRD gate, release test
- [x] T015 Release note/version at the version decision

## Dependencies

- T003/T004 depend on T001/T002.
- T009–T012 need the remote provider and the final operator image.
- T014 is last before the release note.
