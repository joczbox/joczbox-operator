# Contracts: one OpenShell workspace scope per installation

Three seams change: the operator's configuration, the operator → image Job
environment, and the exposed hostname. The gateway API itself is unchanged — it
already takes a scope on every call.

## 1. Operator configuration

| Flag | Default | Scope of effect |
|---|---|---|
| `--openshell-workspace` | `default` | every gateway call this installation makes |

`gateway.Workspace` stops being a constant. The adapters (`SDK`, `SDKWriter`) and
the exposure path receive the value from the reconciler.

## 2. Job environment

| Variable | Set by | Read by |
|---|---|---|
| `OPENSHELL_WORKSPACE` | the operator, on both the seed and publish Job | the image scripts, which pass it to every `openshell` resource command |

| Rule | Meaning |
|---|---|
| never omit it | the CLI defaults to `default`; the operation would succeed in the wrong scope |
| never hardcode `--workspace default` | a script must not override the installation |
| publish sandbox | created by the operator in the scope; the gate Job uploads into it by name |

## 3. Exposed hostname

```
<scope>--<sandbox>--<service>.<baseDomain>
```

| Example | Meaning |
|---|---|
| `dev--task-1--svc.gw.example.com` | development, sandbox `task-1`, service `svc` |
| `default--legacy--svc.gw.example.com` | an installation that has not adopted a scope |

A wildcard certificate for `*.<baseDomain>` covers every scope.

## 4. Scope bootstrap (admin, per installation)

```sh
openshell -g <gateway> workspace create --name <scope>            # DNS label, ≤19 chars
openshell -g <gateway> workspace member add --workspace <scope> \
  --subject <operator-subject> --role user                        # lifecycle + attach only
hack/bootstrap-providers.sh --gateway <gateway> --workspace <scope>
OPERATOR_NAMESPACE=<namespace> hack/grant-route-role.sh <gateway-namespace>
```

| Rule | Meaning |
|---|---|
| the operator never creates a scope | it holds `user`, not `admin` |
| membership is `user` | attach and lifecycle are enough; provider management stays admin |
| providers per scope | an absent provider cannot be attached, whatever the spec says |
| a scope may carry none | a workspace declaring a class there is refused with `ProviderMissing`; that is the no-inference environment |
| no rename | a scope name is permanent; a different name means a new scope and recreated sandboxes |
| decommissioning | deleting the scope removes that environment's sandboxes only |
