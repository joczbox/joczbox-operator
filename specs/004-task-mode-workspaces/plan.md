# Implementation Plan: Task-mode workspaces

**Branch**: `004-task-mode-workspaces` | **Date**: 2026-12-01 | **Spec**: [spec.md](./spec.md)

**Input**: Feature specification from `/specs/004-task-mode-workspaces/spec.md`, with technical notes from plan 0005 (`/wip/src/github.com/joczbox/.opencode/plans/plan-0005-task-mode-workspaces.md#technical-notes`).

## Summary

Add `spec.mode: task` to the operator. A task workspace declares a repository and
an OpenSpec change; the operator seeds the change branch, uploads a versioned
payload into the sandbox, and the sandbox supervisor runs the coding agent
unattended under a platform-owned deadline. The supervisor writes a versioned
result document; the operator reads it back through the gateway, commits the
working tree on `opsx/<change>`, then drives the **existing** publish step so a
pull request appears. Failures are classified (timed out, model unavailable,
agent failure, no changes, publish refused), retryable in place at most three
times, and reported with a bounded, redacted excerpt. Interactive workspaces are
untouched.

The work is: relax two mode guards (seed and publish), trim `TaskSpec` to three
fields, add a new `internal/task` package for the payload/result contract and the
runner seam, extend `gateway.Writer` with the file transfer the SDK already
provides, and add `status.task` plus task conditions.

## Technical Context

**Language/Version**: Go 1.26

**Primary Dependencies**: `sigs.k8s.io/controller-runtime` v0.25.0, `k8s.io/*`
v0.37.0, `github.com/ai-openshell/sdk-go` **v0.1.7** (pinned). No new module
dependencies: the SDK's `Files().Upload/Download` supplies the file transfer.

**Storage**: Kubernetes custom-resource status for task and publish state; the
sandbox filesystem for the payload and result documents; no new datastore.

**Testing**: envtest (Ginkgo/Gomega) for CRD and status behaviour; table-driven
unit tests per behaviour; interface fakes (`gateway.FakeWriter` extended with
upload/download); golden fixtures for the payload and result documents with a
normalised parity diff; shell contract test for the entrypoint side.

**Target Platform**: OKD/OpenShift cluster with the OpenShell gateway
(Kubernetes driver), one project namespace.

**Project Type**: Kubernetes operator (kubebuilder v4, single project).

**Performance Goals**: task deadline default 1800 s, enforced by the operator
within one minute of expiry; reconcile resync 60 s; one task per workspace;
payload and result transfers are kilobytes, not repositories.

**Constraints**: sandbox names ≤ 19 characters (hash-derived); writes are
opt-in (`--enable-writes`) — a task workspace in a read-only deployment is
refused with a condition, never half-run; fail closed on ambiguous gateway
state; no secrets in status, events, logs or fixtures; no `exec` into sandboxes
— the task contract uses file transfer only; agent output is bounded (1 KiB) and
redacted; the agent runs in the default output format, not streaming JSON.

**Scale/Scope**: one task per workspace, no queue; tens of workspaces per
cluster; single project namespace.

## Constitution Check

*GATE: Must pass before Phase 0 research. Re-check after Phase 1 design.*

| Principle | Gate | Verdict |
|---|---|---|
| I. Autonomous Collaboration | A task runs with nobody attached and reports machine-parseable state (`status.task` + conditions) | **PASS** |
| II. Composability First | Reuses the delivered seed and publish steps; task logic isolated in `internal/task` behind a `Runner` seam; no new dependencies | **PASS** |
| III. Observable Quality | Every terminal outcome is recorded with provenance (attempt, commit, payload hash, timestamps) and counted by a metric | **PASS** |
| IV. Testability | Coverage strategy defined (unit + envtest + shell contract); `internal/task` is a new package with an ≥ 80 % floor; fakes for every external call | **PASS** |
| V. Security by Default | No write credential in the workspace; publish keeps the provider path; output redacted and bounded; pinned SDK; sanitised checkout before push | **PASS** |

Repository non-negotiables:

| Rule | Verdict |
|---|---|
| 1. Writes opt-in and structural | **PASS** — task creation needs the writer; without it the workspace records a condition and stops |
| 2. Namespaced by construction | **PASS** — no new cluster-scoped object |
| 3. OpenShell owns Sandbox/PVC/Service | **PASS** — file transfer goes through `gateway.Writer`, never the Kubernetes API |
| 4. No secrets in status/events/logs/fixtures | **PASS** — payloads carry no credentials; output is redacted and capped |
| 5. Fail closed | **PASS** — unreadable/unknown-version results and ambiguous gateway state are terminal failures |
| 6. Deletion confirmation-gated and verified | **PASS** — the publish sandbox is removed before the finalizer is released |
| 7. No CRD deletion or re-apply | **PASS** — the CRD gains additive fields only |

No violations, so no Complexity Tracking entries are required beyond the table
below.

## Project Structure

### Documentation (this feature)

```text
specs/004-task-mode-workspaces/
├── plan.md              # This file
├── research.md          # Phase 0 output
├── data-model.md        # Phase 1 output
├── quickstart.md        # Phase 1 output
├── contracts/           # Phase 1 output
│   ├── task-payload.schema.json
│   ├── task-result.schema.json
│   └── task-api.md      # CRD fields, annotations, gateway additions
└── tasks.md             # Phase 2 output (/speckit.tasks — not created here)
```

### Source Code (repository root)

```text
api/v1alpha1/
└── workspace_types.go            # TaskSpec trimmed; PublishStatus.Retry kept; TaskStatus added

internal/task/                    # NEW package (coverage floor 80 %)
├── payload.go                    # TaskPayload v1: build, validate, hash
├── payload_test.go
├── result.go                     # TaskResult v1: parse, validate, classify
├── result_test.go
├── outcome.go                    # exit-code → outcome mapping
├── outcome_test.go
├── runner.go                     # Runner interface + supervisor-backed implementation
├── runner_test.go
└── testdata/
    ├── task-payload.golden.json
    └── task-result.golden.json

internal/gateway/
├── writer.go                     # Upload/Download added to the Writer interface
├── sdk_writer.go                 # implemented via SDK Files()
└── writer_fake.go                # UploadFn/DownloadFn + call recording

internal/controller/
├── validation.go                 # task mode accepted; task field rules; taskSpecEmpty via reflect
├── seed.go                       # interactive-only guard relaxed
├── publish.go                    # publish derived in task mode; terminal retry unchanged
├── task.go                       # NEW: reconcile the task lifecycle
├── task_helpers.go               # naming, attempt, deadline
├── task_test.go
└── workspace_controller.go       # task step wired after seed, before publish

config/crd/bases/                  # regenerated
```

**Structure Decision**: kubebuilder v4 single-project layout. Task behaviour
lives in a new `internal/task` package so it is unit-testable without a cluster
and carries its own coverage floor; the controller orchestrates and owns status.
No new controller is added — the existing `WorkspaceReconciler` gains one
ordered step, keeping the single-source-of-truth status model.

## Complexity Tracking

| Addition | Why needed | Simpler alternative rejected because |
|---|---|---|
| `internal/task` package | Contract + runner must be unit-testable and coverage-gated | Inline controller code cannot be tested without envtest and would not satisfy the ≥ 80 % floor |
| `gateway.Writer.Upload/Download` | The operator must place the payload and read the result | Exec was rejected: it bypasses the sandbox egress proxy and is not a file channel; a Job per transfer adds a pod and a race |
| `status.task` sub-structure | Terminal outcomes must survive reconciles and restarts | Re-deriving from the sandbox would re-run the agent after a restart |

## Phase 0 → Phase 1

Phase 0 decisions are recorded in [research.md](./research.md). Phase 1 design is
in [data-model.md](./data-model.md), [contracts/](./contracts/), and
[quickstart.md](./quickstart.md).

### Post-design constitution re-check

Re-evaluated after Phase 1 with the same table: the design adds one package, two
writer methods, and additive CRD fields. No principle changes verdict; no new
dependency was introduced, and every external call remains behind a fake-able
interface.
