# Requirements checklist: one OpenShell workspace scope per installation

## Scope and completeness

- [x] Every requirement names an observable behaviour
- [x] Every success criterion is measurable without reading the code
- [x] Five stories, each independently testable
- [x] Edge cases enumerated (long name, duplicate scope, cross-scope pin, scope
      change, hostname change)
- [x] Non-goals recorded (second gateway, per-class scope, per-workspace scope,
      cross-scope migration)

## Backward compatibility

- [x] The flag defaults to `default`: an existing installation is untouched
- [x] No CRD field is removed or retyped
- [x] The ownership and collision checks stay as defence in depth

## Enforceability

- [x] The provider boundary becomes a gateway fact, not an allowlist
- [x] Names are isolated by the platform, so the prefix convention can retire
- [x] The operator needs only the `user` role; scope creation and provider
      management remain admin acts

## Operational readiness

- [x] Scope creation and membership are in the runbook
- [x] Jobs carry the scope, so the CLI default cannot bite
- [x] Hostname change is a release-note item
- [x] Decommissioning is one scoped delete

## Open items carried from the plan

- [x] A scope may carry no inference provider: that is the deliberate
      "no model here" environment, refused with `ProviderMissing`
- [x] A scope cannot be renamed; a name change is decommission-and-recreate
- [x] `status` names the full location: `status.gateway.name` (existing) plus
      `status.openshellWorkspace` (new)
