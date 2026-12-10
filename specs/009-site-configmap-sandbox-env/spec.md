# Feature Specification: Inject site configuration from a ConfigMap into the agent sandbox

**Feature Branch**: `009-site-configmap-sandbox-env`

**Created**: 2026-12-10

**Status**: Draft

**Input**: User description: "Inject site configuration from a ConfigMap into the agent sandbox environment at create time"

## User Scenarios & Testing

### User Story 1 - An installation configures its site values once, in the cluster (Priority: P1)

An operator maintainer deploys `joczbox-prod` (or any installation) and writes the installation's endpoint and model values as a Kubernetes `ConfigMap` in the workspace namespace. Every Workspace created afterwards resolves those values into the sandbox environment at create time — no image rebuild, no per-machine site file, no site overlay on disk.

**Why this priority**: Today the per-site values are baked into the agent image, so every endpoint or model change requires a rebuild and a registry push; plain builds silently ship example placeholders and boot a healthy-looking but non-functional sandbox.

**Independent Test**: Apply the site ConfigMap in `joczbox-prod`, create a remote `agent-dev` workspace, and complete a hosted prompt through OpenCode without rebuilding any image. Assert the sandbox environment carries the ConfigMap values (not the image defaults).

**Acceptance Scenarios**:

1. **Given** a site ConfigMap present in the workspace namespace, **When** a remote workspace is created, **Then** the sandbox is created with the site values and reaches `Ready`/`Exposed=True` without an image rebuild.
2. **Given** the same image digest, **When** a second workspace is created in a scratch namespace with a different site ConfigMap pointing at different endpoints, **Then** the second sandbox resolves the second site's values.
3. **Given** a workspace created before this feature, **When** nothing changes in the namespace, **Then** the existing behaviour is unchanged (site values baked in the image still apply).

### User Story 2 - A missing or invalid site configuration fails fast, by name (Priority: P1)

An operator maintainer forgets the site ConfigMap, names the wrong key, or pastes a multi-line value. The create fails before any sandbox exists, reports exactly which ConfigMap/key is at fault, and creates nothing.

**Why this priority**: Silent boot of a sandbox with example placeholders is the failure mode observed in prod: the pod is healthy and OpenCode returns `ECONNREFUSED` for every prompt; every fix attempt must then delete and recreate the sandbox twice. Failing closed at create time converts a silent, user-visible outage into an immediate, actionable condition.

**Independent Test**: Delete or corrupt the site ConfigMap (or set an invalid key), apply the Workspace, and assert: no sandbox is created; `Valid=False`; the condition names the ConfigMap and the offending key; repairing the ConfigMap and reconciling creates the sandbox.

**Acceptance Scenarios**:

1. **Given** no site ConfigMap in the namespace, **When** the Workspace is applied, **Then** no sandbox is created and the workspace reports `Valid=False` with a reason naming the missing ConfigMap.
2. **Given** a site ConfigMap containing a key whose value spans lines, **When** the Workspace is applied, **Then** no sandbox is created and the condition names the key (never the value).
3. **Given** a missing key the feature requires, **When** the Workspace is applied, **Then** the condition names the missing key.
4. **Given** extra keys in the ConfigMap not on the whitelist, **When** the Workspace is applied, **Then** the sandbox is still created (extra keys are ignored) and a warning is surfaced in events/logs; no non-whitelisted value reaches the sandbox.

### User Story 3 - Changes to site configuration are visible and deliberate (Priority: P2)

A site maintainer edits the ConfigMap. The change takes effect on the next sandbox recreate (as with image changes), and the Workspace status records which ConfigMap resourceVersion was applied at the sandbox's create time, so drift between the ConfigMap and the running sandbox is detectable.

**Why this priority**: Silent drift between site configuration and running sandboxes would reintroduce exactly the "healthy but wrong endpoints" ambiguity this feature removes.

**Independent Test**: Create a workspace, note `status.siteConfig`, edit one value in the ConfigMap, reconcile, and assert: the running sandbox is unchanged; the status still records the resourceVersion applied at create; deleting and recreating the workspace applies the new value.

**Acceptance Scenarios**:

1. **Given** a running sandbox, **When** the ConfigMap is edited, **Then** the sandbox is not mutated in place; `status.siteConfig` still records the resourceVersion applied at create.
2. **Given** the ConfigMap was applied at create, **When** the Workspace is inspected, **Then** `status.siteConfig` names the ConfigMap and the resourceVersion observed at create.
3. **Given** the Workspace overrides the ConfigMap name via `spec.siteConfigMap`, **When** created, **Then** the override ConfigMap is read and recorded.

### Edge Cases

- A ConfigMap with CR/LF inside a value (e.g. pasted base64 with newlines): rejected at create with a condition naming the key, never the value; nothing is created.
- A whitelisted key shadowing an operator-computed value (e.g. `JOCZBOX_INFERENCE`, runtime password, pairing URL, devcontainer marker): rejected/impossible by construction; the operator's computed values always win.
- A ConfigMap that becomes unreadable after sandbox creation (RBAC tightened): the running sandbox is unaffected; only future creates fail.
- A ConfigMap with an override name that does not exist: fail closed with `SiteConfigMissing` naming the override.
- `spec.siteConfigMap` empty or invalid: invalid name is rejected at validation time (pattern enforced), not at runtime.
- Values longer than any sane endpoint (e.g. 4 KB): rejected by existing env-size constraints; documented, not special-cased.

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001**: The operator MUST read the site ConfigMap from the Workspace namespace (default name `joczbox-site`) at sandbox create time, before the sandbox is created.
- **FR-002**: The operator MUST support an optional `spec.siteConfigMap` override (same name constraints as `spec.policyProfile`) naming a different ConfigMap in the same namespace.
- **FR-003**: Only whitelisted keys MUST be injected into the sandbox environment: `HOSTED_LLM_BASE_URL_SITE`, `HOSTED_MODEL`, `OPENCODE_LLM_BASE_URL_SITE`, `OPENCODE_LLM_MODEL`, `DEWEY_EMBEDDING_ENDPOINT_SITE`, `DEWEY_EMBEDDING_MODEL`. Non-whitelisted keys MUST NOT be forwarded to the sandbox.
- **FR-004**: Operator-computed environment values (runtime password, inference class, pairing URL, web origin, devcontainer marker) MUST NOT be shadowed by the ConfigMap; the merge order MUST guarantee the operator's values win on any collision.
- **FR-005**: A missing, unreadable, or malformed site ConfigMap MUST block the create; no sandbox MUST be created; the workspace MUST report `Valid=False` with a reason identifying the missing/invalid ConfigMap or the offending key.
- **FR-006**: A value containing carriage-return or line-feed characters MUST be rejected with a condition naming the key and never printing the value.
- **FR-007**: The Workspace status MUST record the site ConfigMap name and the generation observed at sandbox create (`status.siteConfig.name`, `status.siteConfig.resourceVersion`).
- **FR-008**: The operator MUST NOT log, emit in events, or expose in status any site ConfigMap values; only the ConfigMap name, resourceVersion, and injected key set may be surfaced.
- **FR-009**: Credentials MUST NOT be carried by the site ConfigMap; the feature MUST NOT introduce any path that copies Secret or provider credential material into the sandbox environment.
- **FR-010**: The operator MUST deliver the site ConfigMap values to the sandbox at create time only; in-place mutation of a running sandbox MUST NOT be attempted; documentation MUST state that a ConfigMap change takes effect on the next sandbox recreate.
- **FR-011**: Example ConfigMaps MUST ship with placeholder values only; no live endpoint or site identity may be committed.
- **FR-012**: The behaviour MUST be additive for existing workspaces; absent `spec.siteConfigMap` and absent the default ConfigMap, the create path MUST fail with `Valid=False` and a clear condition (or preserve the legacy image-bake behaviour for already-running sandboxes — but never silently boot an example-placeholder configuration).

### Key Entities

- **Site ConfigMap**: the installation-scoped configuration object; holds endpoint and model selection for hosted LLM, lab LLM, and the embedding service; one per namespace (or one per override name).
- **Whitelist**: the fixed set of keys the feature may inject; maintained in the operator code and covered by tests.
- **SiteConfig status**: `status.siteConfig` — name and resourceVersion of the ConfigMap applied at create; informational, not used for reconcile decisions.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: A fresh remote workspace in `joczbox-prod` reaches `Exposed=True` and completes a hosted prompt through OpenCode with zero image rebuilds and zero host-side scripts.
- **SC-002**: The same image digest is used to create workspaces in two different namespaces with different site ConfigMaps and resolves different endpoints in each, verified end-to-end.
- **SC-003**: When the site ConfigMap is absent, deleted mid-create, or contains an invalid value, zero sandboxes are created and the workspace reports the named failure within one reconcile interval.
- **SC-004**: After editing one site ConfigMap value, the running sandbox is unchanged, and `status.siteConfig.resourceVersion` still reflects the resourceVersion observed at create — drift is detectable without entering the sandbox.
- **SC-005**: Across the create path, no log line, event, or status field contains any site ConfigMap value; only the ConfigMap name, resourceVersion, and key names appear.
- **SC-006**: All existing unit and envtest suites pass unchanged; the new behaviour is covered by tests for merge order, whitelist enforcement, newline rejection, missing map, and override name.

## Assumptions

- The OpenShell Kubernetes driver honours the sandbox `environment` map (already relied on for the runtime password and inference class).
- `spec.policyProfile` establishes the pattern for optional ConfigMap name overrides in this API.
- The namespace of the Workspace is the namespace whose site ConfigMap is read (same namespace `joczbox-prod` holds `joczbox-sandbox-policy`).
- Site ConfigMaps are created and managed out-of-band (GitOps or manual apply); the operator does not own their lifecycle.
- A restart/recreate of the sandbox is the accepted mechanism for applying configuration changes, identical to image changes.

## Out of Scope

- In-place update of a running sandbox's environment.
- Moving `ENMAAS_API_KEY`, pairing credentials, or any Secret material into the site ConfigMap (credentials remain in the provider/Secret path).
- Per-tenant ConfigMap partitioning inside one installation (one ConfigMap per namespace is the model).
- Generic image rebuild / dropping the image-bake fallback (tracked as a follow-up).
- Changing the `k8s-entrypoint.sh` resolution order or the `_SITE` convention.
- Delivery to the publish Job or task runner (they carry their own scoped environment).
