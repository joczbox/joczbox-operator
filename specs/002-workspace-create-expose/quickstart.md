# Quickstart — create and expose a workspace

Creates a **second** workspace beside the adopted `sandbox-1`, reaches its web
UI in a browser, then removes it with confirmation. Nothing here touches
`sandbox-1`.

## Prerequisites

- The operator from `specs/002-workspace-create-expose` is built and ready to
  deploy (the 002 build; the S0 build has no write path and its `--read-only`
  flag no longer exists).
- The platform bootstrap has run (`PLATFORM_ADMIN=yes hack/bootstrap-platform.sh all`).
- The gateway's service domain is enabled (`deploy/phase2/enable-service-domain.sh`
  in `joczbox-image`; a Helm upgrade can drop it).
- The policy profile ConfigMap exists in `joczbox`. The repository ships it, so
  copy it rather than retyping the policy:

  ```sh
  kubectl apply -f config/bootstrap/policy-profile.yaml
  # It creates joczbox-sandbox-policy with key policy.yaml.
  ```

- The gateway-namespace route Role is installed for the **discovered** gateway
  namespace. Do not apply `config/bootstrap/gateway-route-role.yaml` directly:
  it contains a placeholder on purpose.

  ```sh
  hack/grant-route-role.sh openshell-<gateway-id>
  # e.g. openshell-example; it verifies route create and sandbox denial.
  ```

## Enable writes

The write path is off by default. Replace the container arguments rather than
appending: the 002 binary does not define `--read-only`, so a deployment that
still passes it will fail at startup.

```sh
IMAGE=registry.example.com/joczbox/joczbox-operator@sha256:<002-build>

kubectl -n joczbox patch deploy/joczbox-operator-controller-manager --type=strategic -p "{
  \"spec\":{\"template\":{\"spec\":{\"containers\":[{\"name\":\"manager\",
    \"image\":\"$IMAGE\",
    \"args\":[
      \"--health-probe-bind-address=:8081\",
      \"--metrics-bind-address=:8080\",
      \"--metrics-secure=false\",
      \"--namespace=joczbox\",
      \"--resync=60s\",
      \"--hypershell-url=http://hypershell.example.com:8000\",
      \"--gateway-name=example-gateway\",
      \"--credential-secret=joczbox/joczbox-operator-oidc\",
      \"--enable-writes=true\",
      \"--gateway-base-domain=gw.example.com\",
      \"--gateway-listener=example-gateway-listener\"
    ]}]}}}}"

kubectl -n joczbox rollout status deploy/joczbox-operator-controller-manager
```

Without `--enable-writes` the resource reports `WritesDisabled`, creates
nothing, and adds no finalizer.

## Declare a workspace

```yaml
apiVersion: joczbox.kieley.io/v1alpha1
kind: Workspace
metadata:
  name: acme
  namespace: joczbox
spec:
  org: github.com/acme
  image:
    stream: joczbox-image
  exposure:
    mode: service
    port: 15000
    baseDomain: gw.example.com
  policyProfile: joczbox-sandbox-policy
  secrets:
    runtime: acme-runtime
    github: joczbox-gh
```

```sh
kubectl apply -f acme.yaml
kubectl -n joczbox get jbws acme -w
```

Expected: `phase=Ready`, `sandboxName=acme`, `imageDigest` set, `Exposed=True`,
`exposedServices` with `svc:15000`, and the finalizer
`joczbox.kieley.io/finalizer` on the resource.

## Verify exposure

```sh
kubectl -n openshell-<gateway-id> get httproute acme-services
curl -s -o /dev/null -w '%{http_code}\n' https://default--acme--svc.gw.example.com/   # 200
```

The status `exposedServices` URL is the gateway's own view and may carry its
internal `:8080`; the public host is the route hostname on 443.

## Pairing link (OpenCode web login)

The link is **single-use and expires in five minutes**, so ask for a fresh one
immediately before use:

```sh
hack/pairing-link.sh acme
```

Or, manually:

```sh
kubectl -n joczbox annotate jbws acme \
  joczbox.kieley.io/pair="$(date +%s)" --overwrite

kubectl -n joczbox get secret joczbox-pairing-acme \
  -o jsonpath='{.data.url}' | base64 -d; echo
```

The Secret also carries `joczbox.kieley.io/refreshed-at` and
`joczbox.kieley.io/expires-at`. Inside the sandbox use
`/usr/local/bin/k8s-pair`, not a bare `opencode pair` (the bare command prints
the internal `127.0.0.1:15000` URL and can spawn an ephemeral service).

## Idempotence

```sh
before=$(kubectl -n joczbox get jbws acme -o jsonpath='{.metadata.resourceVersion}')
kubectl apply -f acme.yaml
sleep 70
kubectl -n joczbox get jbws acme -o jsonpath='{.metadata.resourceVersion}'; echo " (was $before)"
```

Re-applying must not change the sandbox (no new pod), the resource version, or
the gateway `Expose` counter.

## Delete

```sh
kubectl -n joczbox annotate jbws acme joczbox.kieley.io/confirm-delete=acme --overwrite
kubectl -n joczbox delete jbws acme
```

Without the annotation the delete is refused (`Ready=False`,
`DeleteConfirmationRequired`) and nothing is removed. With it, the service,
sandbox, PVC, route, streaming policy, pairing Secret and pull grant are removed
in that order; the resource is released only after the sandbox is verified gone.
**The PVC is destroyed: the workspace data is lost.** `sandbox-1` is untouched.

## Troubleshooting

| Symptom | Check |
|---|---|
| `WritesDisabled` | `--enable-writes=true` on the Deployment |
| `BaseDomainMissing` | `spec.exposure.baseDomain` or `--gateway-base-domain` |
| `RouteNotApplied` | the gateway-namespace Role/RoleBinding (`hack/grant-route-role.sh`), and the HTTPRoute events |
| `GatewayExposeFailed` | the gateway credential can `service expose`; check the gateway role |
| `ImagePullDenied` | the `<name>-image-puller` RoleBinding in `joczbox` and the SA namespace |
| Pairing link 401 | it expired or was used; request a new one with the `pair` annotation |
| Delete hangs | the finalizer waits for verified absence; the first gateway delete can take a minute, and the retry verifies rather than failing |
