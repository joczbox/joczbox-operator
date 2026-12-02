# Quickstart: one OpenShell workspace scope per installation

## Prerequisites

```sh
cd /wip/src/github.com/joczbox/joczbox-operator
make generate manifests
openshell gateway login <gateway>       # an admin identity
```

The gateway must already carry the inference profiles and providers, or the
bootstrap below creates them per scope.

## Level 1 — units (no cluster)

```sh
go test ./internal/gateway ./internal/controller -run 'Scope|Exposure|Hostname' -count=1
```

Expected: the adapters pass the configured scope to every call, the hostname
template renders it, and a missing scope is classified as its own reason.

## Level 2 — controller behaviour (envtest)

```sh
make test
```

Expected new cases:

- `TestTwoScopesOneName` — two reconcilers, different scopes, one workspace name,
  one sandbox each.
- `TestScopeMissingCondition` — the preflight reports it and writes nothing.
- `TestScopeDefaultUnchanged` — no flag behaves exactly as before.

## Level 3 — image contract

```sh
cd /wip/src/github.com/joczbox/joczbox-image
bash hack/test.sh
```

Expected: the seed and publish scripts pass `OPENSHELL_WORKSPACE` to every
`openshell` resource command, and no script hardcodes `--workspace default`.

## Level 4 — two installations

As admin, for each environment (`dev`, `prod`):

```sh
openshell -g <gateway> workspace create --name dev
openshell -g <gateway> workspace member add --workspace dev \
  --subject <operator-subject> --role user
hack/bootstrap-providers.sh --gateway <gateway> --workspace dev
```

Repeat with `prod`, optionally with a narrower provider set (local only).

Then install each environment (see `config/install/README.md`), pointing the
operator at its scope:

```sh
bin/kustomize build --load-restrictor LoadRestrictionsNone config/install/dev | oc apply -f -
hack/apply-release.sh --manifest releases/<version>.yaml --namespace joczbox-dev
```

Declare the **same workspace name** in both namespaces, then:

```sh
openshell -g <gateway> sandbox list --workspace dev
openshell -g <gateway> sandbox list --workspace prod
```

Each listing shows exactly one sandbox, and the hostnames differ by scope:

```sh
oc get jbws -n joczbox-dev -o jsonpath='{.items[0].status.exposedServices[0].url}{"\n"}'
oc get jbws -n joczbox-prod -o jsonpath='{.items[0].status.exposedServices[0].url}{"\n"}'
```

### Provider enforcement

In the scope that carries only the local provider, declare a remote-class
workspace. Expected: `Ready=False` naming the provider, and no sandbox — the
gateway refuses, not the allowlist.

### A scope with no inference provider

Create a third scope and import no provider into it. Declare any workspace with a
class there. Expected: `Ready=False` naming the provider, no sandbox — the
gateway has nothing to attach, which is the deliberate "no model here"
configuration.

### Renaming a scope

Not possible: `openshell workspace` has no rename. Changing an environment's name
is a new scope with recreated sandboxes — the runbook treats it as
decommission-and-recreate.

### Missing scope

Point an installation at a scope that does not exist. Expected:
`Ready=False` with `GatewayScopeMissing`, naming the scope, and no gateway write.

## Level 5 — regression

```sh
make test && make test-race && make lint && bash hack/coverage.sh
bash hack/crd-compat.sh
cd /wip/src/github.com/joczbox/joczbox-image && bash hack/test.sh
```

- An installation with no scope configured is unchanged (spec 005's behaviour).
- A seed Job for a scoped installation leaves nothing in the gateway default.
- Deleting one scope leaves the other installation's sandbox untouched.
