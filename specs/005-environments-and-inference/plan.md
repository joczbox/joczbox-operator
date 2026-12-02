# Implementation plan: environments and inference classes

**Spec**: [spec.md](./spec.md) — **Research**: [research.md](./research.md) —
**Data model**: [data-model.md](./data-model.md) — **Contracts**:
[contracts/inference-contract.md](./contracts/inference-contract.md)

## Approach

Five increments, each independently shippable and each gated by the existing
suites. The first two are operator-only; the third is image-only; the last two
are configuration and release mechanics.

### Increment 1 — the declaration (operator)

1. `WorkspaceSpec.Inference` + `WorkspaceStatus.Inference`, both optional and
   additive (R2, R9, R10).
2. `--allowed-providers` and `--require-inference` flags; validation reasons
   `InferenceForbidden`, `ProviderNotAllowed`, `InferenceImmutable`.
3. `desiredProviders` selects the class provider instead of relying on the
   deployment default; `spec.providers` keeps its extra-provider meaning.
4. Status reports the class the sandbox carries.

### Increment 2 — the sandbox carries the class (operator)

5. `JOCZBOX_INFERENCE` in `buildEnvironment`, derived from the declared class
   (or `remote` when unclassified).
6. Immutability check at reconcile time: a class change on a workspace with a
   sandbox is a validation failure, never a re-point (R5).

### Increment 3 — the image honours it (image)

7. Entrypoint reads `JOCZBOX_INFERENCE` for the default model.
8. Task runner derives `--model` from it; `TASK_MODEL` stays the escape hatch.
9. Contract tests for both classes, including "never `hosted/…` when local".

### Increment 4 — the installation is reproducible

10. `releases/<version>.yaml` schema and the apply script (`hack/apply-release.sh`):
    CRD → operator → job image → verify, idempotent.
11. `config/install/dev` and `config/install/prod` overlays documenting the two
    namespaces (secrets names, flags, naming convention).

### Increment 5 — the guardrails

12. CRD compatibility gate (`hack/crd-compat.sh`) wired into CI, with the four
    rules from R6 and fixtures for each.
13. Naming validation warning above the length threshold; the convention
    documented in the README and the quickstart.
14. A policy assertion in `test/guardrails` that a local-class policy carries no
    hosted endpoint and a remote-class policy carries no lab endpoint.

## File map

| File | Change |
|---|---|
| `api/v1alpha1/workspace_types.go` | `Inference` spec/status, reasons |
| `internal/controller/validation.go` | allowlist, lock, immutability |
| `internal/controller/providers.go` | class → provider, extra providers |
| `internal/controller/credentials.go` | `JOCZBOX_INFERENCE` in the environment |
| `internal/controller/create.go` | pass the class at create |
| `cmd/main.go` | new flags |
| `config/manager/manager.yaml`, write-mode overlay | flag examples |
| `hack/crd-compat.sh`, `.github/workflows/ci.yaml` | gate |
| `hack/apply-release.sh`, `releases/` | manifest |
| `config/install/{dev,prod}/` | installation docs/manifests |
| image: `scripts/k8s-entrypoint.sh`, `scripts/k8s-task-run.sh`, tests | model selection |
| `test/guardrails/` | policy assertions |

## Risks

| Risk | Mitigation |
|---|---|
| A provider rename invalidates specs | the class is an enum, not a provider name; only the mapping table changes |
| Two installations collide in the gateway | naming convention + a create-time collision is already a hard error |
| The CRD gate is too strict for a legitimate change | breaking changes go through a new API version, which the gate allows |
| An unclassified workspace is silently treated as remote | `status.inference` is empty and the README says so |
| Local inference is slower, so task budgets fail | `task.timeoutSeconds` is already per workspace; the quickstart calls it out |
| The provider rename half-applies | documented migration order: gateway → deployment flag → specs; the add-only union keeps the old name working until removed |
| Production needs publishing too | the production installation carries the same publish flags, policy profile and job image as development; only the digests are pinned |

## Verification

Every increment ends with `make test`, `make test-race`, `make lint`,
`hack/coverage.sh`, and (for image changes) `hack/test.sh`. The release
candidate is re-tagged with the image/operator pair recorded in the manifest.
