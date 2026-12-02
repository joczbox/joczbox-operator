# Implementation plan: provider credential at boot

**Spec**: [spec.md](./spec.md) — **Research**: [research.md](./research.md) —
**Data model**: [data-model.md](./data-model.md)

## Approach

One operator increment. No image change is required by this release: the
existing image provides the `opencode` service commands, and the operator starts
the service through the provider-aware exec session.

1. Expose the gateway sandbox ID in `internal/gateway.Sandbox` (`toSandbox`).
2. Add `status.sandboxID`, `status.providerEnvDeliveredFor`, and the
   `ProviderEnv` condition/reasons.
3. Add `ensureProviderEnvironment` and the restart command in
   `internal/controller/provider_env.go`.
4. Call it after provider reconciliation and before exposure/pairing in the
   converge path.
5. On success, remove the stale pairing Secret so a fresh link is minted.
6. Tests: once per sandbox/provider set, re-delivery on change, local/task skip,
   read-only non-blocking, exec failure, pairing reset.
7. Live proof: a fresh remote workspace reaches hosted inference without a
   manual restart; the exec value is an `openshell:` handle, not the real key.

## File map

| File | Change |
|---|---|
| `api/v1alpha1/workspace_types.go` | status fields, condition, reasons |
| `internal/gateway/gateway.go`, `sdk.go` | sandbox ID |
| `internal/controller/provider_env.go` | delivery method and service command |
| `internal/controller/workspace_controller.go` | set sandbox ID; call delivery before exposure |
| `internal/controller/provider_env_test.go` | unit tests |
| `specs/008-...` | spec, research, plan, tasks, data model |
| `CHANGELOG.md`, `releases/` | patch release at the version decision |

## Risks

| Risk | Mitigation |
|---|---|
| Provider env not ready at first Ready | exec fails on the missing key; short requeue and retry |
| Service restart invalidates the session | delivery runs before exposure/pairing; pairing Secret removed |
| Re-delivery on every reconcile | keyed on sandbox ID + provider set |
| Image command drift | documented image contract; paired release; exec failure is visible |
| Real key leakage | only the exec environment handle is used; tests compare hash/length and substring |
| Adopted sandbox with a custom app | exec failure reports the condition; the workspace is not failed |

## Verification

- Unit: delivery once, re-delivery on sandbox/provider change, local/task skip,
  read-only, failure, pairing reset.
- Envtest: a remote workspace reaches `ProviderEnv=True` before `Exposed`.
- Live: fresh remote workspace hosted chat without restart; inspect the exec
  value and main env; recreate the sandbox and confirm one fresh delivery.
- Gates: `make generate manifests`, `make test`, `make test-race`, `make lint`,
  coverage, `hack/crd-compat.sh v0.4.0-rc.0`, release test.
