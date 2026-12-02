# Quickstart: environments and inference classes

Four validation levels. Levels 1–2 need no cluster; level 3 and 4 do.

## Prerequisites

```sh
cd /wip/src/github.com/joczbox/joczbox-operator
make generate manifests
```

Both inference providers must exist on the gateway (`local-llm` and
`remote-rh-enmaas`; the hosted one is currently named `enmaas` and is renamed as a
site step — see R11 for the migration order). The operator attaches by name; it
does not create them.

Providers are workspace-scoped and cannot be renamed: create new instances from
joczbox profiles, switch, then retire the old ones. For each scope the operator
uses:

```sh
# profiles first (repository copies carry placeholder endpoints; the site overlay
# supplies the real ones, so no address enters git)
openshell profile import --file config/site/joczbox-local-llm.yaml
openshell profile import --file config/site/joczbox-remote-rh-enmaas.yaml

# local: no credential
openshell provider create --name local-llm --type joczbox-local-llm

# the key lives outside the operator's namespace, so the operator can never read
# it (its Role is namespace-scoped to joczbox, with list/watch on secrets)
kubectl create namespace joczbox-bootstrap --dry-run=client -o yaml | kubectl apply -f -
kubectl -n joczbox-bootstrap create secret generic joczbox-enmaas \
  --from-literal=ENMAAS_API_KEY="$ENMAAS_API_KEY" --dry-run=client -o yaml | kubectl apply -f -

# remote: the bootstrap reads that Secret itself and never prints it
hack/bootstrap-providers.sh

openshell provider get local-llm
openshell provider get remote-rh-enmaas
```

`enmaas` and the fullsend-flavoured `local-llm` are retired only after the new
instances are verified. See R14 for the evidence and R11 for the switch order.

A provider is only usable when its egress is granted. The installation's policy
profile must allow the lab host on the model API, image-model and embeddings
ports for `local-llm`, and the provider's L7 rule must cover the remote endpoint
for `remote-rh-enmaas`. The addresses stay in the profile and the provider
definition, never in this repository.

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
  `local-llm` and not `remote-rh-enmaas`, and the reverse.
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
# ... secrets, operator with --allowed-providers=local-llm,remote-rh-enmaas

# production-ish, pinned — it publishes too (interactive and task), so it carries
# --publish-provider, --publish-policy-profile and --job-image as well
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
| no class | either | **local (implicit)** | local provider, `InferenceImplicit` warning |
| `d-int-loc` | interactive | local | local provider only, lab egress only |
| `d-int-rem` | interactive | remote | hosted provider only, hosted egress only |
| `d-tsk-loc` | task | local | local model, normal payload/result flow |
| `d-tsk-rem` | task | remote | hosted model, normal flow |

Confirm with:

```sh
oc get jbws -n joczbox-dev \
  -o custom-columns=NAME:.metadata.name,MODE:.spec.mode,CLASS:.spec.inference,ATTACHED:.status.providers,PHASE:.status.task.phase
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
