# Shadow runbook (S0)

Run the operator beside the live workspace, prove it changed nothing, and only
then consider S1. The increment is read-only; this runbook is the evidence
collection, not a deployment of new behaviour.

## 0. Pre-flight

- [ ] The branch under test is built from `001-workspace-operator-s0` with a
      clean `make test`, `make lint` and `hack/no-secrets.sh`.
- [ ] `sandbox-1` is `Ready` and the service endpoint answers
      (`bash joczbox-image/deploy/smoke.sh sandbox-1 github.com/joczbox`).
- [ ] `kubectl config current-context` is the pinned OKD context
      (`.opencode/scripts/check-kube-context.sh` passes, and `kubectl config
      get-contexts` shows exactly one context).
- [ ] Namespace `joczbox` exists. The operator is contained to it: a `Role` and
      `RoleBinding`, no `ClusterRole`, no `ClusterRoleBinding`, and no
      `Workspace` outside it is visible by design.
- [ ] The platform bootstrap has run: `PLATFORM_ADMIN=yes hack/bootstrap-platform.sh all`
      (platform client with the `hypershell-api` audience, `gateway:viewer`
      binding, gateway service account, workspace membership) and the operator
      Secret `joczbox/joczbox-operator-oidc` carries both grants.
- [ ] The gateway is discoverable by name:
      `openshell gateway list` (refresh the token first with `gw-discover.sh`).
- [ ] Cross-namespace reachability, not RBAC, is in place: the operator needs
      egress to `hypershell.example.com:8000`, the gateway route on 443 and the
      Keycloak route on 443. See `docs/cross-namespace-access.md`.

## 1. Baseline

Capture the state the operator must not disturb:

```sh
mkdir -p .opencode/tmp/shadow
kubectl -n joczbox get sandbox -o yaml          > .opencode/tmp/shadow/sandbox-before.yaml
kubectl -n joczbox get pvc,svc -o yaml          > .opencode/tmp/shadow/storage-before.yaml
kubectl -n openshell get httproute -o yaml      > .opencode/tmp/shadow/routes-before.yaml
```

Record the reported state as the golden fixture:

```sh
hack/capture-golden.sh --redact-hosts > test/fixtures/workspace-joczbox.golden.json
```

## 2. Deploy in shadow mode

```sh
../.opencode/scripts/check-kube-context.sh            # context pin check (organization root)
kubectl create namespace joczbox                      # once
make install                                          # CRD only; cluster-admin, once
make deploy IMG=<image built from this branch>        # namespaced objects only
kubectl -n joczbox logs deploy/joczbox-operator-controller-manager -f
```

The rendered bundle is `Deployment`, `ServiceAccount`, `Role`, `RoleBinding`
and the metrics `Service`, all in `joczbox` — check it before applying:

```sh
kustomize build config/default | grep -E '^kind:'
```

Expect `external adapters ready` with the gateway name, namespace and version. A
failure here is non-fatal: the manager logs it and reports
`GatewayReachable=False`.

Apply the adoption manifest:

```sh
kubectl apply -f config/samples/workspace_joczbox_adopt.yaml
kubectl -n joczbox get jbws joczbox -o yaml
```

## 3. Acceptance checks (SC-001…)

| Check | Command | Expected |
|---|---|---|
| Phase is `Ready` | `kubectl -n joczbox get jbws joczbox -o jsonpath='{.status.phase}'` | `Ready` |
| Sandbox reported | `... -o jsonpath='{.status.sandboxName}'` | `sandbox-1` |
| Endpoint reported | `... -o jsonpath='{.status.exposedServices}'` | the `--svc` URL |
| Gateway version | `... -o jsonpath='{.status.gateway.version}'` | the live gateway version |
| All conditions true | `... -o jsonpath='{.status.conditions[*].type} {.status.conditions[*].status}'` | four types, all `True` |
| Idempotent | read `metadata.resourceVersion`, wait 2 min, read again | unchanged between resyncs |
| Parity | `hack/parity-diff.sh` | identical to the captured fixture |
| Drift check | `kubectl -n joczbox create job --from=cronjob/verify verify-manual` | `verify: ok …` and the Job succeeds |
| No writes | `kubectl -n joczbox get events --field-selector involvedObject.name=joczbox` | no events from the operator |
| Contained | `kubectl auth can-i --list --as=system:serviceaccount:joczbox:<sa>` | namespaced only; no cluster-scoped verb |
| Nothing changed | repeat the section 1 captures | identical to the baseline |

Audit zero writes with the API server log (if collection is enabled):

```sh
oc adm node-logs --role=master --path=kube-apiserver/audit.log |
  jq -r 'select(.user.username|test("joczbox-operator")) |
         [.verb, .objectRef.resource, .objectRef.subresource] | @tsv' |
  sort | uniq -c
```

Expect only `get`/`list`/`watch`, plus `update`/`patch` on
`workspaces/status` — and no `sandboxes` reads at all: sandbox state comes from
the gateway API.

## 4. Failure exercises (no restart required)

| Exercise | How | Expected |
|---|---|---|
| Gateway outage | scale the gateway down or block egress | `GatewayReachable=False`, phase preserved, retry every 60 s |
| Credential rotation | replace the Secret's `client-secret` | at most 30 s of `GatewayUnauthenticated`, then `True` |
| Duplicate claim | apply a second workspace pinning `sandbox-1` | both `DuplicateClaim`, both `Degraded` |
| Pinned sandbox removed | delete the CR's pin target out of band | `SandboxNotFound`, `Degraded`, nothing created |
| Invalid spec | change `spec.sandbox.name` without the annotation | `Valid=False`, `Ready`/`boundSpec` preserved |

After each exercise, restore the state and confirm the workspace returns to
`Ready`.

## 5. Rollback

```sh
kubectl delete -f config/samples/workspace_joczbox_adopt.yaml
make undeploy
```

Deleting the `Workspace` removes nothing else: no finalizer, no owned objects.
`make uninstall` removes the CRD; because S0 owns no sandbox, this is safe, but
treat CRD operations as a data-safety event per the platform notes.

## 6. Record

Write the results into
`specs/001-workspace-operator-s0/shadow-results.md` (T048): the date, the image
digest, each check with its observed value, and the audit excerpt. Raise the
coverage floors in `hack/coverage-baseline.txt` if they improved, and only then
open the S1 increment.

## Escalate when

- Discovery returns zero or several gateway matches (fail closed by design).
- The platform rejects the service account (a `RoleBinding` is missing; a
  platform-team action).
- The sandbox reports a phase the operator maps to `Pending` for more than a
  few minutes: capture the gateway's own conditions before concluding.
