# Implementation Plan: Read-only Workspace Operator (S0)

**Branch**: `001-workspace-operator-s0` | **Date**: 2026-11-24 | **Spec**: [spec.md](./spec.md)

**Input**: Feature specification from `/specs/001-workspace-operator-s0/spec.md`,
plan brief `plan-0001-operator-migration` (`## Technical Notes`), and the
reference-operator review (`joczbox-image/docs/reference-operator-review.md`).

## Summary

Deliver the first increment of the joczbox operator: a `Workspace` custom
resource that reports the live state of an organization workspace — phase,
sandbox name, exposed endpoint, gateway version, policy version and conditions —
derived only from reads of the OpenShell gateway, the hypershell API and the
cluster. The increment is read-only by construction: no write verbs in RBAC, no
finalizers, no gateway mutations, status subresource writes only. It adopts the
existing `sandbox-1` sandbox by name and runs in shadow mode beside the shell
workflow, proving the contract that every later increment builds on.

Technical approach: kubebuilder v4 controller-runtime manager; `ai-openshell/sdk-go`
v0.1.7 for the gateway (typed errors, renewing in-memory credentials,
pagination); the hypershell Go SDK for gateway discovery, with **two grants** —
the management API (`aud=hypershell-api`) and the gateway (`aud=<gateway
client>`) — because one Keycloak client cannot satisfy both audiences; the
reference operator's reconciliation conventions (owner-ref watches,
desired-vs-deployed diff, Validation/Transient error split, Valid/Deployed/Ready
status with `observedGeneration` and a `boundSpec` firewall).

## Technical Context

**Language/Version**: Go 1.26 (SDK requires `go 1.26.0`; reference uses 1.26.4)

**Primary Dependencies**: `sigs.k8s.io/controller-runtime` v0.25.0, `k8s.io/*`
v0.37.0 (kubebuilder v4.16 scaffold), `github.com/ai-openshell/sdk-go` v0.1.7,
`github.com/openshift-online/hypershell/components/sdk-go`
v0.0.0-20261125001101-207f016ae0d0, `onsi/ginkgo/v2` + `onsi/gomega`. The
Prometheus client arrives through controller-runtime; `golang.org/x/oauth2` is
transitive.

**Storage**: Kubernetes API only (the `Workspace` resource and its status).
Remote state lives in the OpenShell gateway and hypershell; no database of our
own, no credentials persisted by the operator beyond reading referenced Secrets.

**Testing**: `envtest` + Ginkgo/Gomega for CRD/status behaviour; table-driven
unit tests per behaviour; our own fakes behind the adapter interfaces (the SDK
ships none usable here); golden fixtures with a normalised parity diff; coverage
floors per package enforced by `hack/coverage.sh`, and 100% of the error
classification branches in `internal/gateway/sdk_test.go`.

**Target Platform**: OKD/OpenShift 4.x, `linux/amd64`, one cluster; operator
deployed in the `joczbox` namespace.

**Project Type**: Kubernetes operator (CRD + controller; OLM bundle later)

**Performance Goals**: reconcile p95 < 1 s excluding remote calls; startup and
readiness < 5 s with the gateway unreachable; ≤ 4 remote calls per reconcile;
resync interval 60 s; no unbounded loops or hot requeues.

**Constraints**: read-only S0 (no write verbs, no finalizers, no gateway
mutations); external systems behind interfaces; SDK pinned at v0.1.7; hypershell
credential provisioned out of band (phase 1 bootstrap YAML); no NetworkPolicy
exceptions into sandbox pods; no CRD deletion or re-apply; secrets never in
status, events, logs or fixtures.

**Scale/Scope**: one `Workspace` per organization; tens of workspaces; one
gateway per cluster; a single controller replica in S0 (leader election
disabled).

## Constitution Check

*GATE: Must pass before Phase 0 research. Re-check after Phase 1 design.*

| Principle | Gate | Status |
|---|---|---|
| I. Autonomous Collaboration | The operator communicates through artifacts/contracts (CRD status and conditions; events only once a consumer exists — see T034), not synchronous coupling; the status is self-describing (gateway version, policy version, `observedGeneration`) | PASS |
| II. Composability First | The operator delivers value alone; no dependency on the relay or later increments; gateway and hypershell sit behind interfaces. Hypershell is the only discovery path (Q1), so there is no second source to fall back to — by design, not by omission | PASS |
| III. Observable Quality | Machine-readable status (`kubectl -o json`) plus conditions with reasons and metrics; provenance in status; parity fixtures in CI | PASS |
| IV. Testability | External clients are interfaces with fakes; envtest + unit + golden layers; coverage strategy stated above and enforced by CI | PASS |
| V. Security by Default | Read-only guarantee is structural (RBAC + interface + flag); least privilege; secrets never logged; dependencies pinned; no isolation exceptions | PASS |

No violations. Complexity Tracking remains empty.

## Project Structure

### Documentation (this feature)

```text
specs/001-workspace-operator-s0/
├── plan.md              # this file
├── research.md          # Phase 0 decisions and rationale
├── data-model.md        # Workspace CRD, status model, state transitions
├── quickstart.md        # build, shadow deploy, adopt sandbox-1, verify
├── shadow-results.md    # SC-001…SC-006 evidence, bootstrap, findings
├── contracts/
│   ├── workspace-crd.yaml   # CRD sketch (v1alpha1)
│   ├── gateway.md           # OpenShell adapter contract
│   └── hypershell.md        # discovery/credential contract
├── spec.md
└── tasks.md             # created by /speckit.tasks
```

### Source Code (repository root)

```text
cmd/
├── main.go                    # manager: flags, namespace-scoped cache, background adapters
└── verify.go                  # `manager verify`: the bootstrap drift check
api/v1alpha1/
├── workspace_types.go         # spec/status, conditions, printer columns, reasons
├── groupversion_info.go
└── zz_generated.deepcopy.go
internal/
├── controller/
│   ├── workspace_controller.go  # reconcile: read, derive status, write status
│   ├── validation.go            # spec validation and the confirmed-move gate
│   ├── status.go                # conditions, observedGeneration, boundSpec
│   ├── metrics.go               # reconcile counters and latency
│   └── errors.go                # ValidationError/TransientError + ConditionReason
├── gateway/                     # OpenShell SDK adapter (read-only interface, Retarget)
├── hypershell/                  # platform discovery + two-credential loading
├── token/                       # renewing token source shared by both clients
└── wiring/                      # startup construction + background resolution with retry
config/
├── crd/  rbac/  manager/  samples/  default/
├── verify/                      # optional drift-check CronJob
└── cross-namespace/             # opt-in sandbox-reader grant (inert by default)
hack/
├── capture-golden.sh  parity-diff.sh  check-golden-scripts.sh
├── bootstrap-platform.sh  namespaced-rbac.sh  no-secrets.sh  coverage.sh
└── grant-sandbox-read.sh
test/
├── guardrails/                  # artifact-level read-only and namespace assertions
└── fixtures/                    # redacted golden status capture and its README
```

**Structure Decision**: single Go module scaffolded with kubebuilder v4,
mirroring the reference operator's layout (`api/`, `controllers/`, `pkg/`,
`bundle/`). We keep the controller package under `internal/` to make the
adapter boundaries explicit, and add `internal/gateway` and `internal/hypershell`
as the only places that speak to external systems. OLM bundle generation is
deferred until the API stabilises (see research D12), but the marker layout
anticipates it.

## Complexity Tracking

No constitution violations. The external adapter boundary
(`internal/gateway`, `internal/hypershell`) is a deliberate separation, not an
added layer: it is what makes the read-only guarantee testable and the CLI/SDK
choice reversible.

## Delivery status (2026-11-25)

The increment is delivered and shadow-verified in `joczbox` on OKD; the evidence,
the platform bootstrap and the findings that changed the code are in
`shadow-results.md`. Every task in `tasks.md` is complete except two items
carried forward by decision: credential provisioning (S4) and events (until a
consumer exists). The structure above reflects what was built, not the first
sketch.
