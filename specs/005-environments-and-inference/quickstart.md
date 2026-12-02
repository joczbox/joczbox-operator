# Quickstart: environments and inference classes

Four validation levels. Levels 1–2 need no cluster; level 3 and 4 do.

## Prerequisites

```sh
cd /wip/src/github.com/joczbox/joczbox-operator
make generate manifests
```

Both inference providers must exist on the gateway (`local-llm`, `enmaas`). The
operator attaches by name; it does not create them.

## Level 1 — validation units

```sh
go test ./internal/controller -run 'TestValidateInference|TestValidateProviders' -count=1
```

Expected: a class allowed, a class forbidden by `--require-inference`, an
unlisted provider, and a class change on a live workspace each produce the
documented reason.

## Level 2 — controller behaviour (envtest)

```sh
make test
```

Expected new cases:

- `TestInferenceSelectsProvider` — a local workspace's sandbox carries
  `local-llm` and not `enmaas`, and the reverse.
- `TestUnclassifiedIsRemote` — a workspace without the field still reconciles.
- `TestInferenceImmutable` — a change on a live workspace is refused and the
  sandbox is untouched.
- `TestEnvironmentCarriesClass` — `JOCZBOX_INFERENCE` is set at create.

## Level 3 — image contract

```sh
cd /wip/src/github.com/joczbox/joczbox-image
bash images/task/test/task-payload-test.sh
bash hack/test.sh
```

Expected: with `JOCZBOX_INFERENCE=local` the task runner selects a `lab/…` model;
with `remote` it selects `hosted/…`; `TASK_MODEL` overrides both.

## Level 4 — two installations

```sh
# development
oc apply -f config/install/dev/namespace.yaml
# ... secrets, operator with --allowed-providers=local-llm,enmaas

# production-ish, pinned
oc apply -f releases/0.1.0-rc.0.yaml
```

Then, in each namespace, one workspace per shape:

```yaml
apiVersion: joczbox.kieley.io/v1alpha1
kind: Workspace
metadata: { name: d-int-loc, namespace: joczbox-dev }
spec:
  mode: interactive
  inference: local
  # ... org, image, seed, exposure
```

| Name | Mode | Class | Expectation |
|---|---|---|---|
| `d-int-loc` | interactive | local | local provider only, lab egress only |
| `d-int-rem` | interactive | remote | hosted provider only, hosted egress only |
| `d-tsk-loc` | task | local | local model, normal payload/result flow |
| `d-tsk-rem` | task | remote | hosted model, normal flow |

Confirm with:

```sh
oc get jbws -n joczbox-dev -o custom-columns=NAME:.metadata.name,MODE:.spec.mode,CLASS:.spec.inference,PHASE:.status.task.phase
```

Pinning check:

```sh
# apply twice; the second must change nothing
oc apply -f releases/0.1.0-rc.0.yaml
oc apply -f releases/0.1.0-rc.0.yaml
oc get deploy -n joczbox-prod -o jsonpath='{.items[0].spec.template.spec.containers[0].image}{"\n"}'
```

## Level 5 — regression

```sh
make test && make test-race && make lint && bash hack/coverage.sh
cd /wip/src/github.com/joczbox/joczbox-image && bash hack/test.sh
```

- An existing workspace with no class reconciles unchanged.
- A task workspace on either class produces one commit and one publish request.
- The compatibility gate rejects a schema edit that removes a property.
