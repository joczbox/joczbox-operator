# Quickstart — Read-only Workspace Operator (S0)

Shadow-mode bring-up in the `joczbox` namespace. Nothing in these steps mutates
the live workspace; the operator only reads and reports.

## Prerequisites

- OKD/OpenShift 4.x cluster with the hypershell-managed OpenShell gateway and a
  live sandbox (`sandbox-1`).
- Bootstrap objects applied (phase 1 YAML): Keycloak clients
  `joczbox-operator` (service account) and `joczbox-relay` (public), groups
  `joczbox-users`/`joczbox-admins`, hypershell gateway RoleBinding, Secret
  `joczbox-operator-oidc`.
- Go 1.26 for local builds.

## Build and install the CRD

```sh
cd <workspace>
make generate manifests
make install                       # CRD only, into the current cluster
```

## Deploy the manager (read-only)

```sh
make docker-build docker-push IMG=<registry>/joczbox/joczbox-operator:dev
make deploy IMG=<registry>/joczbox/joczbox-operator:dev
kubectl -n joczbox rollout status deploy/joczbox-operator-controller-manager
```

The manager starts with `--read-only=true` (the default in S0) and performs a
startup probe: gateway lookup + health. A failure surfaces as
`GatewayReachable=False`; it does not crash-loop.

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
kubectl apply -f config/samples/workspace_joczbox.yaml
kubectl -n joczbox get jbws joczbox -o wide
kubectl -n joczbox get jbws joczbox -o json | jq '.status'
```

Expected: `phase: Ready`, `sandboxName: sandbox-1`, the gateway version and
endpoint, the exposed service URL (port 15000), the policy version, and four
conditions (`Valid`, `Deployed`, `Ready`, `GatewayReachable`) with
`observedGeneration` set.

## Prove it is read-only

```sh
# 1. RBAC has no write verbs beyond status
kubectl -n joczbox get role joczbox-operator -o yaml | yq '.rules'

# 2. Audit trail shows no writes except status
oc adm policy who-can create joczbox.kieley.io --all-namespaces

# 3. Reconcile twice, status is identical
kubectl -n joczbox get jbws joczbox -o json | jq '.status' > /tmp/status.1
sleep 65
kubectl -n joczbox get jbws joczbox -o json | jq '.status' > /tmp/status.2
diff /tmp/status.1 /tmp/status.2
```

## Test locally

```sh
make test          # envtest + unit
make lint          # golangci-lint
hack/capture-golden.sh   # redacted fixtures from the live sandbox
hack/parity-diff.sh      # normalised diff, must be empty
```

## Uninstall

```sh
make undeploy
make uninstall
```

Uninstalling removes only the operator and its CRD; the workspace, sandbox and
exposure are untouched (S0 writes nothing).
