# Feature Specification: One OpenShell workspace scope per installation

**Feature Branch**: `006-openshell-workspace-scopes`

**Created**: 2026-12-02

**Status**: Delivered in `v0.3.0-rc.0` (live-verified 2026-12-02; scope deletion, T011, unproven by design)

**Input**: User description: "Give every installation its own OpenShell workspace scope, so sandbox names, provider sets and gateway RBAC are isolated by the platform instead of by the operator's name prefix, inference allowlist and label filtering. Development and production share one gateway — one credential domain — without sharing a name space."

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Two installations, one gateway, no shared names (Priority: P1)

An operator runs development and the production-ish installation on one gateway.
Both declare a workspace with the same name. Each reconciles in its own OpenShell
scope: two sandboxes, one per scope, and neither installation can see or disturb
the other's.

**Why this priority**: This is the feature. Without it the split depends on a
naming convention, and a typo can reach the wrong environment.

**Independent Test**: Point two reconcilers at two scopes with a workspace of the
same name in each; confirm one sandbox per scope and that each reconciler's
sandbox listing contains only its own.

**Acceptance Scenarios**:

1. **Given** two scopes, **When** two workspaces share a name, **Then** each
   creates exactly one sandbox in its own scope and neither reports a collision.
2. **Given** a workspace in scope A, **When** scope B's operator lists sandboxes,
   **Then** A's sandbox is absent.
3. **Given** the same workspace name in both scopes, **When** one is deleted,
   **Then** the other's sandbox is untouched.

---

### User Story 2 - The scope, not the allowlist, enforces the provider (Priority: P1)

A production scope carries only the local inference provider. A workspace that
declares remote inference cannot receive the remote provider there, because the
provider is not defined in that scope — whatever the operator's allowlist says.

**Why this priority**: The allowlist is software; a scope's provider set is a
gateway fact. This is the difference between policy and enforcement.

**Independent Test**: Create two scopes; install the remote provider in one only.
Declare a remote-class workspace in each. One attaches the provider; the other is
refused by the gateway and reports a condition naming the provider.

**Acceptance Scenarios**:

1. **Given** a scope without the remote provider, **When** a remote-class
   workspace is declared, **Then** it is refused with a condition naming the
   provider and no sandbox is created.
2. **Given** a scope with only the local provider, **When** a local-class
   workspace is declared, **Then** it runs normally.
3. **Given** a scope with both providers, **Then** both classes work.

---

### User Story 3 - Jobs follow the installation (Priority: P2)

A seed or publish Job run for an installation targets that installation's scope,
never the gateway default.

**Why this priority**: The Jobs use the CLI, whose `--workspace` defaults to
`default`. A forgotten scope silently uploads a repository into the wrong
environment's sandbox.

**Independent Test**: Run a seed Job for an installation with a non-default scope;
confirm the repository appears in that scope's sandbox and that the default scope
has no trace of the job.

**Acceptance Scenarios**:

1. **Given** an installation scope, **When** a seed Job runs, **Then** it targets
   that scope.
2. **Given** the same, **When** a publish Job runs, **Then** its sandbox and bundle
   are in that scope.
3. **Given** no scope configured, **Then** both Jobs target `default`, as before.

---

### User Story 4 - A missing scope is diagnosed before any work (Priority: P2)

An installation points at a scope that does not exist. The operator reports a
distinct condition naming the scope, and attempts no sandbox.

**Why this priority**: A raw `workspace not found` from a create call is
indistinguishable from a bad sandbox; the operator must name the real cause.

**Independent Test**: Configure a scope that does not exist, declare a workspace,
and confirm `Ready=False` with a scope-specific reason and no gateway write.

**Acceptance Scenarios**:

1. **Given** a scope that does not exist, **When** a workspace reconciles,
   **Then** the condition names the scope and no sandbox is created.
2. **Given** the scope is created afterwards, **When** the workspace reconciles
   again, **Then** it proceeds without a spec change.

---

### User Story 5 - Retiring an environment is scoped (Priority: P3)

Deleting an environment's scope removes its sandboxes and cannot affect another
installation.

**Why this priority**: It is the operational payoff of the split: one deliberate
action per environment, with no cross-environment blast radius.

**Independent Test**: Delete one of two scopes; confirm its sandboxes are gone and
the other scope's workspace and sandbox are untouched.

**Acceptance Scenarios**:

1. **Given** two scopes with sandboxes, **When** one scope is deleted, **Then**
   only its sandboxes are removed.
2. **Given** the deleted scope, **When** its installation reconciles, **Then** it
   reports the missing scope rather than creating anywhere else.

### Edge Cases

- A scope name longer than 19 characters: refused at bootstrap, since the gateway
  caps scope names at the same length as sandbox names.
- Two installations configured with the same scope: names collide again; the
  runbook treats that as a misconfiguration and the operator's collision checks
  still fire.
- A workspace pinned to a sandbox name that exists in another scope but not this
  one: it is a missing sandbox here and must not adopt across scopes.
- An installation that changes its scope after sandboxes exist: the old sandboxes
  are unreachable; the runbook requires wiping or recreating them deliberately.
- The scope name appears in every exposed hostname, so a rename would change
  URLs. **A scope cannot be renamed**: changing an environment's name means a new
  scope and recreated sandboxes, and the runbook says so.
- A scope with no inference provider: a workspace declaring a class is refused,
  naming the missing provider. That is the intended refusal for a deliberate
  no-model environment, not a bootstrap mistake.

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001**: An installation MUST declare its OpenShell workspace scope. Absent,
  it MUST use `default`, so an existing installation is unaffected.
- **FR-002**: Every gateway operation MUST use the installation's scope: reads,
  writes, exec, file transfer, policy and provider access.
- **FR-003**: Exposure hostnames MUST carry the scope, so every URL names its
  environment.
- **FR-004**: A scope that does not exist MUST be reported as a distinct condition
  naming it, before any sandbox work, and MUST NOT produce a partial sandbox.
- **FR-005**: Seed and publish Jobs MUST carry the scope and target it explicitly;
  neither may fall back to the gateway default when a scope is configured.
- **FR-006**: Provider bootstrap MUST be per scope. Installations MAY carry
  different provider sets, and the gateway MUST be the enforcement point for
  which provider a sandbox can receive. A scope MAY deliberately carry **no**
  inference provider: a workspace there that declares a class MUST be refused
  with a condition naming the provider, which makes "no inference in this
  environment" a gateway fact rather than a policy.
- **FR-007**: The operator identity MUST need only the `user` role on its own
  scope; scope creation, membership and provider management stay with the
  bootstrap identity.
- **FR-008**: Sandbox names MUST be independent across scopes; the ownership and
  collision checks MUST remain as defence in depth.
- **FR-009**: The 19-character name limit MUST remain enforced, and the `d-`/`p-`
  prefix convention MUST be retired from the documentation.
- **FR-010**: Status MUST report the scope a workspace lives in, alongside the
  gateway it already reports, so a workspace names its full location
  (`status.gateway.name` + `status.openshellWorkspace`).
- **FR-011**: Retiring an environment MUST be possible by deleting its scope, with
  no effect on another installation.
- **FR-012**: The route-ownership grant MUST remain per installation, in the
  gateway namespace, for that installation's ServiceAccount.

### Key Entities

- **Installation**: one namespace, one operator, one gateway binding, one
  OpenShell scope.
- **OpenShell workspace scope**: the gateway's resource name space; owns
  sandboxes, services, providers and profiles.
- **Scope binding**: the operator's configuration naming its scope.

## Success Criteria *(mandatory)*

- **SC-001**: Two installations on one gateway reconcile workspaces with identical
  names, each creating exactly one sandbox in its own scope.
- **SC-002**: A provider present in one scope and absent in another is refused for
  the second installation's workspace by the gateway, not by operator validation
  alone.
- **SC-003**: A seed or publish Job for an installation leaves no trace in the
  gateway default scope.
- **SC-004**: An exposed workspace's hostname contains the installation's scope and
  resolves.
- **SC-005**: A missing scope yields a condition naming it, and no sandbox.
- **SC-006**: An installation that declares no scope behaves exactly as before, so
  spec 005's guarantees still hold.

## Assumptions

- The gateway supports several workspace scopes (it does: `workspace create`,
  `member`, and `scope=workspace` resources).
- Scope names are DNS labels capped at 19 characters, so `dev` and `prod` fit and
  a long environment name may not.
- One gateway remains the credential domain; only resources are isolated.
- No sandboxes exist at the time of the change, so there is nothing to migrate.
- Scope names are permanent: the gateway has no rename operation.
