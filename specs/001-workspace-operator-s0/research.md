# Phase 0 Research: Read-only Workspace Operator (S0)

All decisions below were settled during the plan brief and the measurements
recorded in `joczbox-image/docs/`. They are reproduced here as the plan's
authoritative research record; none remains `NEEDS CLARIFICATION`.

## D1 — Gateway client: `ai-openshell/sdk-go` v0.1.7

- **Decision**: use the Go SDK behind our own `internal/gateway` interface.
- **Evidence**: a read-only spike against the live `0.1.10` gateway
  returned health/version, sandbox get/list, service list and policy status with
  the expected values; client credentials worked in memory.
- **Alternatives**: CLI subprocess (documented file-token contract, exit-code
  parsing, delete-verification race); hand-written gRPC (no `.proto` in our
  repos, 80 RPCs). Rejected as primary, CLI retained only for live policy apply
  in a later increment.
- **Pin rationale**: v0.1.7 is the closest tag to the deployed server; v0.1.8/9
  add only `GetServiceRouteSnapshot`. A compatibility test runs the spike in CI.

## D2 — Platform credentials: hypershell service account

- **Decision**: the operator authenticates to the hypershell API as a
  `joczbox-operator` service account and requests a per-gateway
  `OpenShellGatewayServiceAccount`; the returned client id/secret/issuer/
  audience/endpoint feed the gateway client.
- **Evidence**: the API returns exactly those fields; realm token lifetime is
  300 s; the API is OIDC-only and enforces RBAC.
- **Alternatives**: hand-created Keycloak client + audience mapper (still needed
  today as fallback); reusing `fullsend-runner` (cross-workspace coupling).
- **Bootstrap**: phase 1 ships YAML applied by hand; the OLM bundle owns it
  later. One object (the hypershell RoleBinding) is API-created, not a CRD.

## D3 — Discovery: hypershell `Gateway` record, grpcroutes fallback

- **Decision**: resolve namespace/endpoint/version/phase from the `Gateway`
  record; fail closed on zero or multiple matches; keep a config override.
- **Evidence**: no stable k8s CRD or ConfigMap exposes the gateway endpoint;
  the namespace hash changes on reprovision; the Gateway record carries all
  needed fields.
- **Fallback**: client-go list of `grpcroutes.gateway.networking.k8s.io` by
  label + the gateway ConfigMap, behind a config switch (three narrow read
  rules), because `oc`-based discovery has failed transiently after CRD churn.

## D4 — Resource identity: one `Workspace` per org

- **Decision**: CR name = org slug; sandbox name defaults to the CR name;
  `spec.sandbox.name` adopts an existing sandbox.
- **Rules**: pinned-but-missing is an error (never create a different name);
  changing the pin is a confirmed move; deletion requires a confirmation
  annotation; multi-instance becomes `spec.instances` later.
- **Evidence**: org is the durable identity; sandboxes are disposable instances
  (`joczbox-1..3`); sandbox names can be reused after deletion.

## D5 — Status model: Valid / Deployed / Ready + `boundSpec`

- **Decision**: adopt the reference operator's three-condition model with
  `observedGeneration` on each, plus `GatewayReachable`; snapshot the last
  validated spec in `status.boundSpec` and never let a bad spec disturb a
  running sandbox.
- **Evidence**: reference design doc shows the generation gap as the user-facing
  signal; validated by their production controllers.

## D6 — Error taxonomy: Validation vs Transient

- **Decision**: two error classes carrying a `ConditionReason`: validation
  (terminal until generation changes) and transient (retry with backoff).
- **Evidence**: reference `condition_error.go`; our gateway errors also split
  cleanly (auth vs unavailable vs invalid).

## D7 — Reconciliation: desired-vs-deployed diff for owned children; adapters for remote

- **Decision**: for Kubernetes children use the reference's owner-ref + diff
  loop with a fixed apply order; for gateway/hypershell use read-adapter
  reconciliation with read-back verification.
- **Evidence**: reference `reconciler_loop.go`; our remote objects have no
  ownerRefs or watches.
- **SSA**: not in S0; revisit only for adopted objects with foreign field
  managers.

## D8 — Read-only by construction

- **Decision**: RBAC contains no write verbs beyond status; the gateway
  interface has no write methods; a `--read-only` default flag refuses write
  capability; a test asserts the interface surface.
- **Evidence**: spec FR-003/FR-009; reference's controller/service-account
  separation shows the same pattern.

## D9 — Reconcile triggers: watch + resync + annotation

- **Decision**: watch `Workspace`, `Sandbox` (read-only) and owned children;
  resync every 60 s for remote state; honour a `reconcile` annotation for
  on-demand refresh.
- **Evidence**: reference uses resync where truth is external.

## D10 — Testing strategy

- envtest for CRD validation, status subresource, printer columns and
  duplicate-claim behaviour; unit tests per error class and status transition;
  interface fakes for gateway/hypershell; golden fixtures + normalised parity
  diff; no-secret scan in CI.

## D11 — Rollout and persistence stay out of S0

- **Decision**: no image mutation, no finalizers, no stop/start. The verified
  stop → patch `podTemplate` → start path is recorded for S8 behind
  `--enable-pod-template-rollout`.

## D12 — Packaging

- kubebuilder v4 now; OLM bundle when the API stabilises; Helm later if needed.
  The reference publishes both; we defer to reduce surface.

## Open follow-ups carried into tasks

- Which group governs relay access is settled (`joczbox-users`); the relay
  itself is a separate deliverable.
- SSA decision for adopted routes (S2).
- Conversion versioning after the API stabilises.
