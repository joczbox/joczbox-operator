# Feature Specification: Deliver the provider credential placeholder to the app at boot

**Feature Branch**: `008-provider-credential-boot`

**Created**: 2026-12-02

**Status**: Delivered in `v0.5.0-rc.0` (live-verified 2026-12-02; live sandbox-recreate proof deferred to unit/envtest)

**Input**: User description: "Deliver the provider credential placeholder to the app at boot so hosted inference works in a fresh sandbox without a manual service restart, while the real key remains in the gateway/Vault."

## User Scenarios & Testing

### User Story 1 - A fresh remote workspace can use hosted inference immediately (Priority: P1)

A remote-class workspace is created. Once its sandbox is ready, the operator starts the OpenCode service through the gateway's provider-aware exec environment, so the service inherits the `openshell:` credential placeholder. The user pairs and selects a hosted model; no operator or user restarts the service.

**Why this priority**: Remote inference currently works only after a manual service restart; a fresh sandbox otherwise returns `401 missing API key` and loses its pairing session when the service is restarted later.

**Independent Test**: Create a remote workspace, wait for `ProviderEnv=True` and `Exposed=True`, pair, and complete a hosted chat. Assert the service's process environment contains `ENMAAS_API_KEY` and the real key is absent.

**Acceptance Scenarios**:

1. **Given** a remote workspace and a ready sandbox, **When** reconciliation reaches the provider step, **Then** the operator starts the app service through an exec session and reports `ProviderEnv=True/ProviderEnvDelivered` before exposure/pairing.
2. **Given** a local workspace, **When** reconciled, **Then** no service restart occurs and `ProviderEnv=True/ProviderEnvNotRequired` is reported.
3. **Given** a task-mode workspace, **Then** no service restart occurs; task runners already execute with the provider environment.
4. **Given** a read-only deployment, **Then** delivery is not attempted and the workspace is not blocked; `ProviderEnv=False/WritesDisabled` is reported.

### User Story 2 - Delivery is once per sandbox/provider set (Priority: P1)

The operator records the sandbox identity and provider set for which delivery succeeded. Steady reconciles do not restart the service. A recreated sandbox or a changed provider set delivers again.

**Why this priority**: Restarting the service on every resync would invalidate sessions and pairing links.

**Independent Test**: Reconcile twice; assert one exec. Change the sandbox ID or provider set; assert another exec. Fail the exec; assert no delivery is recorded and the condition retries.

**Acceptance Scenarios**:

1. **Given** a delivered sandbox, **When** it reconciles again, **Then** no exec is issued.
2. **Given** a recreated sandbox, **Then** delivery runs again.
3. **Given** a failed exec, **Then** `ProviderEnv=False/ProviderEnvDeliveryFailed` is set, `providerEnvDeliveredFor` stays empty, and the reconcile retries.
4. **Given** a successful restart, **Then** the stale pairing Secret is removed so a fresh link is minted by the exposure path.

### User Story 3 - The real credential never enters the sandbox (Priority: P1)

The exec environment contains an opaque `openshell:` handle, not the real key. The gateway/Vault resolves it only for the provider's declared endpoint. The app service carries the handle; the real key remains outside the sandbox.

**Why this priority**: A boot-time fix must not weaken the credential boundary.

**Independent Test**: Compare the bootstrap secret length/hash with the sandbox exec value; assert they differ and the sandbox value does not contain the real key. Assert the main container environment has no real key.

**Acceptance Scenarios**:

1. **Given** the remote provider, **Then** the exec value is an `openshell:` handle of different length/hash from the real key.
2. **Given** the app service process, **Then** it carries the handle, and hosted requests succeed through the gateway.
3. **Given** a sandbox compromise, **Then** the handle is scoped to the provider endpoint and is not the upstream API key.

### Edge Cases

- The provider environment is not ready when the sandbox first becomes Ready; the exec fails because `ENMAAS_API_KEY` is absent; the operator retries with a short requeue.
- The sandbox is recreated with the same name but a new ID; delivery runs again.
- The provider set changes; delivery runs again.
- The pairing Secret exists from before the restart; it is removed so a fresh link is issued.
- The image lacks the expected `opencode` service command; exec fails and the condition is false; the operator/image pairing is a release requirement.
- A read-only operator or an adopted sandbox.

## Requirements

### Functional Requirements

- **FR-001**: For an interactive remote-class workspace, after the sandbox is Ready and before exposure/pairing, the operator MUST start the app service through `openshell sandbox exec` so the process inherits the provider placeholder.
- **FR-002**: Delivery MUST be keyed on the sandbox ID and the sorted provider set; it MUST run once for that key and again when either changes.
- **FR-003**: Local-class workspaces MUST NOT restart the service; they report `ProviderEnvNotRequired`. Task-mode workspaces likewise rely on their exec-driven runner.
- **FR-004**: A read-only deployment MUST NOT attempt delivery or block the workspace; it reports `ProviderEnv=False/WritesDisabled`.
- **FR-005**: A missing provider placeholder, a failed exec, or a service that does not start MUST set `ProviderEnv=False/ProviderEnvDeliveryFailed` (or `ProviderEnvPending` before readiness), leave the delivery record empty, and retry.
- **FR-006**: After a successful restart the operator MUST remove the existing pairing Secret so the exposure path mints a fresh link; the restart invalidates the previous session.
- **FR-007**: The real credential MUST remain in the gateway/Vault. The sandbox must receive only the opaque `openshell:` handle; no status, event, log, or fixture may contain the real key.
- **FR-008**: Status MUST report `sandboxID`, `providerEnvDeliveredFor`, and the `ProviderEnv` condition.
- **FR-009**: The image contract MUST provide the `opencode` service commands used by the restart (`service set port`, `service stop`, `serve --service`); no image change is required by this increment, but the operator/image versions are paired.

### Key Entities

- **ProviderEnvDelivery**: sandbox ID + provider set + the service restart outcome.
- **ProviderEnv condition**: `ProviderEnvDelivered`, `ProviderEnvNotRequired`, `ProviderEnvPending`, `ProviderEnvDeliveryFailed`, `WritesDisabled`.
- **Placeholder**: the `openshell:` resolver handle in the exec environment; not the real key.

## Success Criteria

- **SC-001**: A fresh remote workspace completes a hosted chat without any manual service restart; `ProviderEnv=True/ProviderEnvDelivered`.
- **SC-002**: A steady remote workspace issues exactly one delivery exec; a recreated sandbox or changed provider set issues another.
- **SC-003**: Local and task workspaces are unchanged; read-only deployments are not blocked.
- **SC-004**: The sandbox exec value differs from the real key by length and hash and contains no substring of it; the main container environment has no real key.
- **SC-005**: A failed delivery reports the condition, does not record success, and retries.

## Assumptions

- The gateway continues to inject the provider placeholder into `openshell sandbox exec` (the only carrier today; no provider-env file/API is exposed).
- The image provides `ps`, `awk`, `setsid`, `opencode`, and the service commands; the existing image does.
- The real key is in the gateway/Vault; the bootstrap Secret is host-side.
- Exposure/pairing runs after delivery so the link is minted for the restarted service.

## Out of Scope

- Injecting the provider environment into the **main** container process by the gateway (upstream ask).
- Ingress WebSocket/relay for the public zellij terminal (spec 009).
- Changing the credential boundary or moving the real key into the sandbox.
