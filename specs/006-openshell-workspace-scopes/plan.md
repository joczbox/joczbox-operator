# Implementation plan: one OpenShell workspace scope per installation

**Spec**: [spec.md](./spec.md) — **Research**: [research.md](./research.md) —
**Data model**: [data-model.md](./data-model.md) — **Contracts**:
[contracts/scope-contract.md](./contracts/scope-contract.md)

## Approach

Four increments, each shippable. The first keeps the existing installation
byte-for-byte compatible; the last two are bootstrap and documentation.

### Increment 1 — the scope is configuration (operator)

1. `--openshell-workspace` flag, default `default`; threaded through
   `wiring.Config` into `SDK`, `SDKWriter` and the reconciler.
2. `gateway.Workspace` const removed; every call site takes the configured value.
3. Exposure builds `<scope>--<sandbox>--<service>`.
4. `status.openshellWorkspace` reports it.

### Increment 2 — the preflight (operator)

5. `Workspaces().Get(ctx, scope)` on the reconcile path; a missing scope reports
   `Ready=False/GatewayScopeMissing` naming it, before any write.
6. The check runs on the converge path too, so an adopted sandbox is covered.

### Increment 3 — Jobs follow the installation (operator + image)

7. `seed.JobSpec.Workspace` and `publish.JobSpec.Workspace`; both Jobs set
   `OPENSHELL_WORKSPACE`.
8. Image scripts pass `--workspace "$OPENSHELL_WORKSPACE"` to every resource
   command and never hardcode `default`; a contract test asserts both.

### Increment 4 — bootstrap and documentation

9. Runbook: create the scope, add the operator as `user`, per-scope providers,
   per-installation route grant.
10. Install overlays set `--openshell-workspace=<env>`; the `d-`/`p-` prefix
    convention is retired from the docs.
11. Release note: hostnames change for any installation that adopts a scope.

## File map

| File | Change |
|---|---|
| `internal/gateway/gateway.go` | const removed; scope becomes a parameter |
| `internal/gateway/sdk.go`, `sdk_writer.go` | carry the scope; preflight read |
| `internal/wiring/build.go` | pass it from config |
| `internal/controller/exposure.go` | hostname template |
| `internal/controller/workspace_controller.go` | hold the scope; status field |
| `internal/seed/job.go`, `internal/publish/job.go` | Job spec + env |
| `cmd/main.go` | flag |
| `config/install/{dev,prod}/kustomization.yaml` | set the flag |
| image `images/publish/seed.sh`, `push.sh`, `images/task/…` | honour the variable |
| `config/install/README.md`, `config/install/{dev,prod}/README.md` | runbook |
| `releases/` | new manifest at the release |

## Risks

| Risk | Mitigation |
|---|---|
| A Job forgets the scope and silently uses `default` | the variable is set by the operator and asserted by an image test |
| Hostnames change for an adopting installation | release note; wildcard certificate; adopt before you publish links |
| The scope name is capped at 19 characters | validated at bootstrap; `dev`/`prod` fit |
| A renamed scope would orphan sandboxes | the runbook states a scope name is permanent; recreate rather than rename |
| Two installations pointed at one scope | treated as misconfiguration; the operator's collision checks still fire |
| The operator lacks membership in a new scope | the preflight reports it; the runbook adds the member |

## Verification

- Unit: the adapters pass the configured scope to every call; the hostname
  template renders it; the preflight classifies a missing scope.
- Envtest: two reconcilers, different scopes, identical workspace names, one
  sandbox each; missing scope → condition; no flag → unchanged behaviour.
- Image: `OPENSHELL_WORKSPACE` reaches every CLI call; no `--workspace default`.
- Live: two scopes, identical names, provider refusal in the narrower scope, Job
  locality, hostname, missing scope.
- Full gates stay green.
