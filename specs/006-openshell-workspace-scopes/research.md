# Research: one OpenShell workspace scope per installation

## R1 — One scope per installation, not per class or per workspace

- **Decision**: each installation binds to one OpenShell workspace scope, named
  for the installation (`dev`, `prod`).
- **Rationale**: it isolates exactly the three properties that are currently
  conventions — sandbox names, provider sets and gateway RBAC. A scope per class
  would duplicate that isolation for a property the provider attachment already
  enforces; a scope per Workspace CR would need an admin bootstrap per workspace.
- **Consequence**: provider profiles and instances are created once per
  installation (R5), and exposed hostnames name their environment (R6).

## R2 — The scope is a flag, defaulted to `default`

- **Decision**: `--openshell-workspace` (default `default`) is threaded through
  the SDK adapters and the exposure path.
- **Rationale**: the current installation must keep working untouched; the change
  is additive. The constant becomes configuration, not a global.
- **Consequence**: the reconciler holds the value (it needs it for hostnames), so
  `gateway.Workspace` disappears as a constant.

## R3 — Scopes are created by bootstrap, never by the operator

- **Decision**: an admin creates the scope and adds the operator identity as
  `user`; the operator only checks that it exists.
- **Rationale**: today's operator identity holds `user` on `default`, which is
  enough for sandbox lifecycle and provider attach but not for profile or provider
  management. Creating a scope is the same class of act as creating a provider.
- **Consequence**: a read-only `Workspaces().Get` preflight reports a missing
  scope as a condition (R4).

## R4 — A missing scope is a condition, not a create failure

- **Decision**: `Ready=False` with reason `GatewayScopeMissing`, naming the scope,
  before any sandbox work.
- **Rationale**: a raw `workspace 'x' not found` from a create is
  indistinguishable from a bad sandbox name. The operator should name the cause.
- **Consequence**: the preflight runs where validation runs, so it also covers the
  converge path for an adopted sandbox.

## R5 — Providers and profiles per scope; the scope is the enforcement point

- **Decision**: `hack/bootstrap-providers.sh --workspace <scope>` creates the
  inference providers in each installation's scope. An installation may carry a
  narrower set — production local-only, for example.
- **Rationale**: the allowlist is operator software; a provider absent from the
  scope cannot be attached at all. That is the difference between policy and
  enforcement.
- **Consequence**: the remote credential is duplicated across scopes by
  necessity (two provider instances, one Secret); rotation touches each scope.
- **A scope may carry none**: that is a supported configuration, not a mistake.
  A workspace declaring a class in such a scope is refused with
  `ProviderMissing`, naming the provider. This is how "no inference in this
  environment" becomes a gateway fact; the operator cannot tell a deliberate
  absence from a forgotten bootstrap, and it should not try — the condition names
  the provider either way.

## R6 — Hostnames carry the scope

- **Decision**: `<scope>--<sandbox>--<service>.<baseDomain>`, which today renders
  `default--…`.
- **Rationale**: the URL then names its environment in logs, certificates and
  tickets. A wildcard certificate covers the new names.
- **Consequence**: existing links change; that is a release-note item, not a
  compatibility break in the API.

## R7 — Jobs carry the scope explicitly

- **Decision**: add the scope to `seed.JobSpec` and `publish.JobSpec` and pass it
  as `OPENSHELL_WORKSPACE`, which the CLI honours for resource operations.
- **Rationale**: the CLI defaults `--workspace` to `default`. A Job that forgets
  the flag uploads into the wrong environment's sandbox — silently, because the
  operation succeeds.
- **Consequence**: an image contract test asserts the variable is set and used,
  and that no script hardcodes `--workspace default`.

## R8 — Ownership filtering stays

- **Decision**: keep the label-based ownership and collision checks.
- **Rationale**: scopes make cross-installation interference impossible, but a
  pinned sandbox inside one scope can still be foreign or unmarked. The checks are
  now defence in depth rather than the correctness mechanism.
- **Consequence**: no change to the adoption rules; a pinned name simply resolves
  inside the installation's scope.

## R9 — The prefix convention retires, the length limit does not

- **Decision**: drop `d-`/`p-` from the documentation once scopes exist; keep
  rejecting resolved sandbox names over 19 characters.
- **Rationale**: scope names and sandbox names share the same gateway limit, so
  the limit is independent of the split.
- **Consequence**: existing names need no change; new environments may use plain
  workspace names.

## R10 — One gateway remains

- **Decision**: do not split the gateway by environment.
- **Rationale**: the gateway is the credential domain. Scopes isolate resources;
  a second gateway is justified only when the remote provider credential itself
  must differ per environment (a staged key, a different contract).
- **Consequence**: one admin surface and one place to manage providers.

## R11 — Scope names are permanent

- **Decision**: a scope name is created once and never renamed; the runbook
  treats a name change as a new scope with recreated sandboxes.
- **Rationale**: the gateway has no rename operation, and the scope appears in
  every exposed hostname, so a rename could not be transparent even if it did.
- **Consequence**: the environment name is chosen at bootstrap with the same care
  as a provider type; the install runbook says so, and a rename is documented as
  decommission-and-recreate.

## R12 — Status names the full location

- **Decision**: `status.openshellWorkspace` joins the existing
  `status.gateway.name`, so a workspace names both where it lives (scope) and
  what it lives on (gateway). No new gateway field is needed.
- **Rationale**: an operator debugging across two installations otherwise has to
  know which namespace maps to which scope and gateway.
- **Consequence**: one additive status field; the gateway half already ships.
