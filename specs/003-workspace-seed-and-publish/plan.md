# Implementation Plan: Workspace Seed and Publish

**Branch**: `003-workspace-seed-and-publish` | **Date**: 2026-11-27 | **Spec**: [spec.md](./spec.md)

**Status**: Implemented. The live run is recorded in [live-evidence.md](./live-evidence.md).

**Input**: Feature specification from `/specs/003-workspace-seed-and-publish/spec.md`

**Note**: This template is filled in by the `/speckit.plan` command; its definition describes the execution workflow.

## Summary

Add a purpose (`spec.mode`) to a workspace and implement the first purpose —
`interactive` — with two stages:

1. **Seed**: materialise the declared org repositories into the workspace PVC,
   install the oczjflow layout (AGENTS.md, `opencode.json`, worktrees) and stage
   the task context, so an agent session starts on the org project. Seeding is
   idempotent and receives no write credential.
2. **Publish**: a human annotation (`joczbox.kieley.io/publish=example-repo:<branch>`)
   makes the operator create a short-lived sandbox with the
   `joczbox-forgejo-push` provider. A gate Job downloads the repository from
   the workspace, sanitises it, scans for secrets, runs the repository's commit
   checks, validates branch and paths, and uploads a validated bundle. The
   operator executes `push.sh` in the provider sandbox; the gateway substitutes
   the real token at egress and the PR is opened. The workspace and the gate Job
   hold no forge credential.

The write credential is held by the gateway provider and is supplied only at
egress, reusing the pattern proven for the EnMaaS key.

## Technical Context

**Language/Version**: Go 1.26

**Primary Dependencies**: `sigs.k8s.io/controller-runtime` v0.25.0, `k8s.io/*`
v0.37.0, `github.com/ai-openshell/sdk-go` v0.1.7 (pinned), Ginkgo/Gomega
(envtest), the `openshell` CLI in the publish Job image

**Storage**: Kubernetes custom resources and status; the workspace PVC holds
repository content; the workspace and publish policies are ConfigMaps; the gate
Job reads only the OIDC Secret, the seed Job reads the read-only Forgejo Secret,
and the write token is the gateway provider credential

**Testing**: envtest for CRD/status behaviour; table-driven unit tests for
mode validation, seed planning, sanitisation and publish gates; interface
fakes for the gateway; a live OKD runbook for the end-to-end publish

**Target Platform**: OKD 4.x with the OpenShell v0.1.10 gateway; Kubernetes
`agents.x-k8s.io/v1beta1` sandboxes created through the gateway

**Project Type**: Kubernetes operator (single Go module)

**Performance Goals**: seed a two-repository org in under 60 s; publish a
branch in under 120 s; no measurable change to reconcile latency for
workspaces that do not seed or publish

**Constraints**: no new cluster-scoped RBAC and no new CRD kind; no forge
credential enters a workspace or the gate Job; deletion stays
confirmation-gated; the write credential is the gateway provider, applied only
at egress

**Scale/Scope**: one project namespace, up to 20 workspaces, up to 10
repositories per workspace, one publish target per request

## Constitution Check

*GATE: Must pass before Phase 0 research. Re-check after Phase 1 design.*

| Principle | Check | Result |
|---|---|---|
| I. Autonomous Collaboration | Seed and publish exchange state through the Workspace status and annotations, not runtime coupling. The publish Job consumes self-describing inputs and emits a self-describing result. | PASS |
| II. Composability First | The operator remains installable alone: seeding uses the sandbox upload path and publish uses the existing gateway provider. No new mandatory external component. | PASS |
| III. Observable Quality | Every outcome is a condition (`Seeded`, `Published`) plus machine-readable `status.seed`/`status.publish`. Metrics extend the existing reconcile/create counters. | PASS |
| IV. Testability | Unit tests cover validation and gates; envtest covers status transitions and annotation handling; fakes cover the gateway; coverage target ≥80% on new packages with all error branches exercised. | PASS |
| V. Security by Default | No forge credential enters the workspace or the gate Job; the seed Job uses a read-only token; the write token is the provider credential; inputs are validated and the gate Job RBAC is OIDC-only. No new module dependency. | PASS |

## Project Structure

### Documentation (this feature)

```text
specs/003-workspace-seed-and-publish/
├── plan.md              # This file (/speckit.plan command output)
├── research.md          # Phase 0 output (/speckit.plan command)
├── data-model.md        # Phase 1 output (/speckit.plan command)
├── quickstart.md        # Phase 1 output (/speckit.plan command)
├── contracts/           # Phase 1 output (/speckit.plan command)
└── tasks.md             # Phase 2 output (/speckit.tasks command - NOT created by /speckit.plan)
```

### Source Code (repository root)

```text
api/v1alpha1/
├── workspace_types.go          # mode, seed, publish fields; conditions; status
└── zz_generated.deepcopy.go

internal/controller/
├── validation.go               # mode/seed/publish validation
├── seed.go                     # seed planning, idempotence, status
├── publish.go                  # annotation handling, single-flight, result
├── create.go                   # mode-aware create (command, providers, env)
├── workspace_controller.go     # reconcile wiring
└── providers.go                # provider resolution (unchanged)

internal/seed/                  # seed transport (bundle/upload) and layout
internal/publish/               # sanitise, scan, validate, push/PR orchestration
internal/gateway/               # existing writer; download via the CLI in the Job

config/
├── crd/bases/joczbox.kieley.io_workspaces.yaml
├── overlays/write-mode/        # manager args, publish Job image/args
├── bootstrap/                  # policy profile, publish Job service account
└── samples/                    # seeded workspace example

test/guardrails/                # no-secrets, no-cluster-scoped-objects
```

**Structure Decision**: keep the existing single-module kubebuilder layout.
Seed and publish logic live in `internal/seed` and `internal/publish` with thin
controller wiring, so both are unit-testable without a cluster. The publish Job
is a rendered manifest under `config/` (created by the operator with bounded
TTL), not a new controller.

## Complexity Tracking

No constitution violations. The publish path is a gate Job plus a short-lived
provider sandbox; the Job keeps git/gitleaks out of the manager, and the
sandbox is the only place the gateway can substitute the write token. Both have
bounded lifecycles and no credential in the workspace.

## Phase 0 — Research

See [research.md](./research.md). Resolved unknowns: seed transport, seed
idempotence signal, publish execution vehicle, sanitisation set, single-flight
mechanism, credential staging (read-only seed token, provider-held write token), and the
ordering that avoids a window without push.

## Phase 1 — Design

- [data-model.md](./data-model.md): Workspace spec/status additions, condition
  types, annotation and Job input/output shapes.
- [contracts/workspace-seed-publish.md](./contracts/workspace-seed-publish.md):
  CRD field contract, annotation contract, publish result schema, Job
  interface.
- [quickstart.md](./quickstart.md): live seed and publish runbook with the
  refusal cases.
- Base branch: derived from the repository default observed at seed time and
  recorded in `status.publish.base`; there is no user-declared base in v1.

## Re-evaluated Constitution Check (post-design)

| Principle | Post-design result |
|---|---|
| I | PASS — status/conditions and the Job result file are the only interfaces. |
| II | PASS — the provider is the only delivery path; the existing gateway is the only external component. |
| III | PASS — conditions, status records and metrics defined in the data model. |
| IV | PASS — design keeps seed planning and publish gates pure functions. |
| V | PASS — no workspace or gate-Job credential; the read-only seed token and provider-held write token are explicit. |
