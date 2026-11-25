# Quickstart — create and expose a workspace

Creates a **second** workspace beside the adopted `sandbox-1`, reaches it in a
browser, then removes it with confirmation. Nothing here touches `sandbox-1`.

## Prerequisites

- The operator from spec 001 is deployed in `joczbox` (read-only shadow is fine).
- The platform bootstrap has run (`PLATFORM_ADMIN=yes hack/bootstrap-platform.sh all`).
- The gateway's service domain is enabled (`deploy/phase2/enable-service-domain.sh`
  in `joczbox-image`; a Helm upgrade can drop it).
- The policy profile ConfigMap exists in `joczbox`:

  ```sh
  kubectl -n joczbox create configmap joczbox-sandbox-policy \
    --from-file=policy.yaml=scripts/k8s-sandbox-policy.yaml
  ```

- The bootstrap has installed the gateway-namespace route Role (see
  `config/bootstrap/`):

  ```sh
  kubectl -n openshell-example apply -f config/bootstrap/gateway-route-role.yaml
  ```

## Enable writes

```sh
kubectl -n joczbox patch deploy/joczbox-operator-controller-manager --type=json -p='[
  {"op":"add","path":"/spec/template/spec/containers/0/args/-","value":"--enable-writes"},
  {"op":"add","path":"/spec/template/spec/containers/0/args/-","value":"--gateway-base-domain=gw.example.com"},
  {"op":"add","path":"/spec/template/spec/containers/0/args/-","value":"--gateway-listener=example-gateway-listener"}
]'
```

Without `--enable-writes` the resource reports `WritesDisabled` and creates
nothing; the S0 guarantees still hold.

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
`exposedServices` with `svc:15000`.

## Verify exposure

```sh
kubectl -n openshell-example get httproute acme-services
curl -s -o /dev/null -w '%{http_code}\n' https://default--acme--svc.gw.example.com/   # 401/200, not 404/503
```

## Pairing link

```sh
kubectl -n joczbox get secret acme-pairing -o jsonpath='{.data.url}' | base64 -d; echo
```

Open it in a browser once; the service sets its session cookie.

## Idempotence

```sh
kubectl apply -f acme.yaml
kubectl -n joczbox get jbws acme -o jsonpath='{.metadata.resourceVersion}'
```

Re-applying must not change the sandbox (no new pod) or the resource version.

## Delete

```sh
kubectl -n joczbox annotate jbws acme joczbox.kieley.io/confirm-delete=acme --overwrite
kubectl -n joczbox delete jbws acme
```

Without the annotation the delete is refused and nothing is removed. With it, the
sandbox, its PVC, its service and the route are removed. `sandbox-1` is
untouched.

## Troubleshooting

| Symptom | Check |
|---|---|
| `WritesDisabled` | `--enable-writes` on the Deployment |
| `BaseDomainMissing` | `spec.exposure.baseDomain` or `--gateway-base-domain` |
| `RouteNotApplied` | the gateway-namespace Role/RoleBinding, and the HTTPRoute events |
| `ImagePullDenied` | the `<name>-image-puller` RoleBinding in `joczbox` and the SA namespace |
| `ExposeFailed` | the gateway credential can `service expose`; check the gateway role |
| Delete hangs | the finalizer waits for verified absence; the first gateway delete can take up to a minute |
