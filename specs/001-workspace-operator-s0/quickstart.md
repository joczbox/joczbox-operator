# Quickstart — Read-only Workspace Operator (S0)

Shadow-mode bring-up in the `joczbox` namespace. Nothing here mutates the live
workspace; the operator only reads and reports.

## Prerequisites

| Requirement | Why |
|---|---|
| OKD cluster with a hypershell-managed OpenShell gateway and a live sandbox (`sandbox-1`) | the subject the operator reports on |
| `joczbox` namespace | the operator is contained to one namespace; it must match `--namespace` |
| A pinned kubeconfig for this workspace | the shared `~/.kube/config` is machine-global; see the workspace `AGENTS.md` |
| Secret `joczbox/joczbox-operator-oidc` | gateway grant (`client-id`, `client-secret`, `issuer`, `audience`, `token-endpoint`) plus platform grant (`platform-client-id`, `platform-client-secret`, `platform-audience`); provisioned out of band |
| Platform role binding and gateway workspace membership | `gateway:viewer` for the platform identity; the gateway service account must be a member of the gateway workspace. Both are platform-side steps; see `shadow-results.md` |
| Gateway discoverable by the credential's identity | otherwise the platform API answers `401`; the service-account binding is a platform-team action |
| Go 1.26 | local builds and tests |

Phase-1 bootstrap objects (Keycloak clients/groups, hypershell gateway
RoleBinding) are prerequisites owned outside this repository.

## Build and install the CRD

```sh
cd <workspace>
make generate manifests
make install                    # CRD only; needs cluster-admin once
```

`make install` is the only cluster-scoped step. `make deploy` applies namespaced
objects only.

## Deploy the manager (read-only)

```sh
make docker-build docker-push IMG=registry.example.com/joczbox/joczbox-operator:dev
make deploy IMG=registry.example.com/joczbox/joczbox-operator:dev DEPLOY_NAMESPACE=joczbox
kubectl -n joczbox rollout status deploy/joczbox-operator-controller-manager
```

The rendered bundle is `Deployment`, `ServiceAccount`, `Role`, `RoleBinding` and
the metrics `Service`, all in `joczbox`. Check it before applying:

```sh
kustomize build config/default | grep -E '^kind:'
```

Set the platform wiring through the Deployment args (the manager defaults are
safe but point at nothing):

```sh
kubectl -n joczbox set env deploy/joczbox-operator-controller-manager \
  JOCZBOX_GATEWAY=<gateway-name-or-namespace>
kubectl -n joczbox patch deploy/joczbox-operator-controller-manager --type=json -p='[
  {"op":"add","path":"/spec/template/spec/containers/0/args/-","value":"--hypershell-url=http://hypershell.example.com:8000"}
]'
```

The platform bootstrap (platform client, viewer binding, gateway service account,
workspace membership) is scripted and idempotent:

```sh
PLATFORM_ADMIN=yes hack/bootstrap-platform.sh all
```

The drift check runs every 15 minutes as the `verify` CronJob (shipped in
`config/verify`, included by the deployment overlay):

```sh
kubectl -n joczbox create job --from=cronjob/verify verify-manual
kubectl -n joczbox logs job/verify-manual
```

The manager starts with `--read-only=true` (the default) and does **not** block
startup on the platform: the health endpoints answer immediately, adapters are
resolved in the background with retry, and a failure surfaces as
`GatewayReachable=False` rather than a crash loop or a delayed rollout.

## Adopt the live sandbox

```yaml
apiVersion: joczbox.kieley.io/v1alpha1
kind: Workspace
metadata:
  name: joczbox
  namespace: joczbox
spec:
  org: github.com/joczbox
  sandbox:
    name: sandbox-1
```

```sh
kubectl apply -f config/samples/workspace_joczbox_adopt.yaml
kubectl -n joczbox get jbws joczbox -o wide
kubectl -n joczbox get jbws joczbox -o json | jq '.status'
```

Expected: `phase: Ready`, `sandboxName: sandbox-1`, the gateway namespace,
endpoint and version, the policy version, and four conditions (`Valid`,
`Deployed`, `Ready`, `GatewayReachable`) with `observedGeneration` set.

`status.exposedServices` lists only what the gateway actually exposes. The
current sandbox has no service exposure, so the list is legitimately empty until
one exists; the operator reports it, it does not create it.

## Prove it is read-only

```sh
ns=joczbox
sa=system:serviceaccount:$ns:joczbox-operator-controller-manager

# 1. The Role is the whole permission surface: secrets get, workspaces
#    get/list/watch, workspaces/status get/patch/update.
kubectl -n $ns get role joczbox-operator-manager-role -o yaml

# 2. The service account holds nothing else, and nothing cluster-scoped.
kubectl -n $ns auth can-i --list --as=$sa
kubectl get clusterrole,clusterrolebinding -o name | grep -i joczbox || echo "none"

# 3. Reconcile twice; the status is identical and the resourceVersion is unchanged.
kubectl -n $ns get jbws joczbox -o json | jq -S '.status' > .opencode/tmp/status.1
rv1=$(kubectl -n $ns get jbws joczbox -o jsonpath='{.metadata.resourceVersion}')
sleep 65
kubectl -n $ns get jbws joczbox -o json | jq -S '.status' > .opencode/tmp/status.2
diff .opencode/tmp/status.1 .opencode/tmp/status.2
echo "resourceVersion: $rv1 -> $(kubectl -n $ns get jbws joczbox -o jsonpath='{.metadata.resourceVersion}')"

# 4. The audit trail (where collection is enabled) shows reads plus status writes only.
oc adm node-logs --role=master --path=kube-apiserver/audit.log |
  jq -r 'select(.user.username|test("joczbox-operator")) |
         [.verb, .objectRef.resource, .objectRef.subresource] | @tsv' |
  sort | uniq -c
```

## Test locally

```sh
make test          # envtest + unit tests, writes cover.out
hack/coverage.sh   # ratchet against hack/coverage-baseline.txt
make lint
hack/no-secrets.sh
```

Live gateway compatibility spike (skipped without a gateway):

```sh
OPENSHELL_COMPAT_ENDPOINT=https://gw-openshell-<id>.gw.example.com \
OPENSHELL_COMPAT_ISSUER=https://keycloak.example.com/realms/hypershell \
OPENSHELL_COMPAT_CLIENT_ID=... \
OPENSHELL_COMPAT_CLIENT_SECRET=... \
go test ./internal/gateway -run TestLiveGatewayCompatibility -v
```

Golden capture and parity (needs a deployed workspace; see `docs/shadow-runbook.md`):

```sh
hack/capture-golden.sh --redact-hosts > test/fixtures/workspace-joczbox.golden.json
hack/parity-diff.sh                       # must be empty
```

## Uninstall

```sh
make undeploy     # namespaced objects only
make uninstall    # CRD; cluster-admin. Treat as a data-safety event.
```

Uninstalling removes only the operator and its CRD; the workspace, sandbox and
exposure are untouched (S0 writes nothing).
