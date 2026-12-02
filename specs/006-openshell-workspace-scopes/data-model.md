# Data model: one OpenShell workspace scope per installation

Additive to spec 005. No CRD field is removed or retyped.

## Installation configuration (operator flags)

| Flag | Default | Meaning |
|---|---|---|
| `--openshell-workspace` | `default` | The OpenShell workspace scope this installation owns. Every gateway operation uses it. |

## Workspace status

| Field | Type | Meaning |
|---|---|---|
| `status.openshellWorkspace` | string | The scope the sandbox lives in. Together with the existing `status.gateway.name` it names the workspace's full location. |
| `status.conditions[Ready]` | condition | `GatewayScopeMissing` names a scope that does not exist. |

## Sandbox and service names

| Item | Rule |
|---|---|
| sandbox name | the workspace name (or the pin), ≤19 characters, unique **within the scope** |
| publish sandbox name | `pub-` + 12 hex, ≤19 characters, unique within the scope |
| exposed host | `<scope>--<sandbox>--<service>.<baseDomain>` |

## Job specification (operator → image)

| Field / variable | Value |
|---|---|
| `seed.JobSpec.Workspace` / `publish.JobSpec.Workspace` | the installation's scope |
| `OPENSHELL_WORKSPACE` (env, both Jobs) | the same value, so the CLI's `--workspace` default cannot win |

## Bootstrap (admin)

| Step | Command |
|---|---|
| create the scope | `openshell -g <gateway> workspace create --name <scope>` (DNS label, ≤19 chars) |
| admit the operator | `openshell -g <gateway> workspace member add --workspace <scope> --subject <operator-id> --role user` |
| providers and profiles | `hack/bootstrap-providers.sh --gateway <gateway> --workspace <scope>`; a scope may deliberately carry none |
| rename | not possible — a scope name is permanent; changing it means a new scope and recreated sandboxes |
| route ownership | `OPERATOR_NAMESPACE=<ns> hack/grant-route-role.sh <gateway-namespace>` |

## Scope binding per installation

| Environment | Namespace | Scope | Providers |
|---|---|---|---|
| development | `joczbox-dev` | `dev` | both inference providers |
| production-ish | `joczbox-prod` | `prod` | as its policy requires; may be local-only |

## State transitions (new failure)

| From | Trigger | To |
|---|---|---|
| any | scope missing in the gateway | `Ready=False/GatewayScopeMissing`, no gateway write |
| `GatewayScopeMissing` | scope created, workspace reconciles | normal progression, no spec change |
