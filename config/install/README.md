# Installing an environment

Two installations share one cluster, one gateway and one CRD:

| Environment | Namespace | Purpose |
|---|---|---|
| development | `joczbox-dev` | moves daily |
| production-ish | `joczbox-prod` | pinned to a release manifest |

Each has its own operator, Role, ServiceAccounts, policy ConfigMaps and Secrets.
The CRD is cluster-scoped and genuinely shared, so the compatibility gate
(`hack/crd-compat.sh`) is what keeps a development upgrade safe for the pinned
installation.

Each installation owns its **own** OpenShell workspace scope, so sandbox names
are independent: two environments may use the same workspace name without
colliding. The 19-character limit still applies.

## Steps, per environment

### 0. The OpenShell workspace scope (once per environment, as admin)

Each installation owns one gateway scope. It must exist before the operator runs,
and the operator must be admitted to it:

```sh
openshell -g <gateway> workspace create --name dev        # DNS label, ≤19 chars
openshell -g <gateway> workspace member add --workspace dev \
  --subject <operator-subject> --role user                # lifecycle + attach only
hack/bootstrap-providers.sh --gateway <gateway> --workspace dev
```

- **A scope name is permanent.** The gateway has no rename, and the name prefixes
  every exposed hostname; changing it means a new scope and recreated sandboxes.
- **A scope may carry no inference provider.** That is a deliberate no-model
  environment: a workspace declaring a class there is refused with
  `ProviderMissing`, naming the provider.
- The operator needs only `user`; creating scopes and providers stays with the
  admin identity.
- The install overlay already sets `--openshell-workspace=<env>`; a missing scope
  reports `Ready=False/GatewayScopeMissing`.

### 1. The namespace

```sh
oc create namespace joczbox-dev          # or joczbox-prod
```

### 2. The Secrets

The operator reads these by name from its own namespace:

| Secret | Keys | Used by |
|---|---|---|
| `joczbox-operator-oidc` | `issuer`, `client-id`, `client-secret`, `audience`, `token-endpoint` | seed and publish Jobs mint a gateway token |
| `joczbox-forgejo-ro` | `FORGEJO_TOKEN` (read scope) | seeding a private repository |
| `joczbox-forgejo` | `FORGEJO_TOKEN` (write scope) | the publish gate Job |
| `joczbox-runtime` | created by the operator | the sandbox's OpenCode password |

For a first installation, copy them from the existing namespace (a dedicated OIDC
client per environment is better once you have one):

```sh
for name in joczbox-operator-oidc joczbox-forgejo-ro joczbox-forgejo; do
  oc get secret -n joczbox "$name" -o yaml |
    sed 's/namespace: joczbox$/namespace: joczbox-dev/' |
    oc apply -f -
done
```

### 3. The operator and its namespace objects

```sh
bin/kustomize build --load-restrictor LoadRestrictionsNone config/install/dev |
  oc apply -f -
```

That creates the Deployment, its Role/RoleBinding, the sandbox-policy and
publish-policy ConfigMaps, and the `joczbox-seed` / `joczbox-publish`
ServiceAccounts. The load restrictor is needed because the write-mode patch is
shared with the development overlay.

### 3b. The sandbox image

`spec.image.stream` is resolved **in the installation's namespace**. Only the
namespace that owns the ImageStream can use a stream name; every other
installation names the image by digest:

```yaml
spec:
  image:
    digest: image-registry.openshift-image-registry.svc:5000/joczbox/joczbox-image@sha256:…
```

### 3c. Site arguments and image pulls

The overlay is generic on purpose — it must not carry cluster URLs — and
kustomize rewrites resource **namespaces**, not the `--namespace` *argument*.
Patch the site arguments and the image digests after applying:

```sh
hack/apply-site-args.sh --namespace joczbox-prod --scope prod \
  --hypershell-url <url> --gateway-name <gateway> \
  --base-domain <domain> --route-gateway openshell-grpc-gateway \
  --route-gateway-namespace openshift-ingress --route-section grpc \
  --operator-image <digest> --job-image <digest>
```

It refuses a placeholder value (`example.com`, `example-gateway`) and runs
`--dry-run` without touching the cluster. `--route-gateway` is the Gateway API
**Gateway**; `--route-section` is its listener. `--listener` remains as a
deprecated alias for the section only.

An installation in its own namespace also needs pull rights **in the image
namespace** for its operator, seed and publish ServiceAccounts and for the
scope's sandbox ServiceAccount:

```sh
hack/grant-image-pull.sh --installation joczbox-prod --image-namespace joczbox \
  --gateway-namespace <gateway-namespace> --scope prod
```

### 4. Pin the release

```sh
hack/apply-release.sh --manifest releases/0.2.0-rc.0.yaml --namespace joczbox-dev
```

It applies the CRD (idempotent, additive), sets the operator image and
`--job-image`, waits for the rollout, and verifies. Re-running it is a no-op.

### 5. Route ownership in the gateway namespace

The operator creates `HTTPRoute` and `BackendTrafficPolicy` objects in the
gateway's namespace, which is not its own. Grant that in the gateway namespace,
for **this** installation's ServiceAccount:

```sh
OPERATOR_NAMESPACE=joczbox-dev hack/grant-route-role.sh openshell-d9137def5cbe1181
```

The grant **adds** a subject, so several installations share one RoleBinding; the
script is idempotent and `--delete` removes only its own subject. Check:

```sh
oc get rolebinding -n <gateway-ns> joczbox-operator-route-writer -o json |
  jq '.subjects'   # must list every installation's ServiceAccount
```

Without it, exposure reports `RouteNotApplied` while the sandbox itself is fine.

### 5b. Exposure services, URLs and the zellij fallback

A workspace declares the surfaces it publishes. An empty list keeps the old
single-service shape (`svc` at `spec.exposure.port`, 15000):

```yaml
spec:
  exposure:
    mode: service
    baseDomain: gw.okd.kieley.io
    services:
      - {name: svc, port: 15000}      # OpenCode browser app
      - {name: zellij, port: 8082}    # zellij page; terminal via forward
```

Each service gets `<scope>--<sandbox>--<service>` (HTTPRoute) and
`<scope>--<sandbox>--<service>-streaming` (BackendTrafficPolicy). The status URL
is derived (`https://<host>/`, no internal `:8080`) and is the URL a browser
opens. `Exposed=True` means every declared route is accepted and resolved.

The OpenCode web client on 4096 is not exposed: it cannot pair through the
gateway. The supported browser surface is `svc:15000`.

The zellij **page** is routable, but its terminal is a WebSocket that the
OpenShell gateway's service path does not carry. Use the loopback forward:

```sh
openshell -g <gateway> --workspace <scope> forward service <sandbox> \
  --target-port 8082 --local 8082
# then http://127.0.0.1:8082/ and the token from
# /sandbox/zellij-web-token.txt inside the sandbox
```

A `0.3.0-rc.0` installation may still have the unscoped
`<sandbox>-services`/`<sandbox>-streaming` objects. Remove them once, after
checking the labels; the operator does not delete them automatically because a
second installation may use the same workspace name.

### 6. Verify

```sh
oc get deploy -n joczbox-dev joczbox-operator-controller-manager
oc get crd workspaces.joczbox.kieley.io -o json |
  jq -r '.spec.versions[0].schema.openAPIV3Schema.properties.spec.properties.inference.enum'
```

Then a smoke workspace (see `config/install/dev/README.md`) and:

```sh
oc get jbws -n joczbox-dev -o custom-columns=NAME:.metadata.name,CLASS:.status.inference,PROVIDERS:.status.providers
```

A workspace with no class reports `local`, carries `local-llm`, and shows an
`Inference` condition with reason `InferenceImplicit`.

### 7. Production

Repeat with `config/install/prod`, `--namespace joczbox-prod`, and its own
Secrets. Optionally lock the class with `--require-inference=local|remote` in
that installation's args patch.

## What is shared, and what is not

| Item | Scope | Per installation? |
|---|---|---|
| CRD `workspaces.joczbox.kieley.io` | cluster | no — shared, additive only |
| Gateway (`dev-gateway`) | cluster | no |
| OpenShell workspace scope | gateway | **yes** — one per installation, named for it |
| Inference providers (`local-llm`, `remote-rh-enmaas`) | gateway | no — created once by `hack/bootstrap-providers.sh` |
| Operator, Role, ConfigMaps, Secrets, ServiceAccounts | namespace | **yes** |
| Route RBAC in the gateway namespace | gateway namespace | **yes**, per installation |
| Sandbox image, publish image | registry (`joczbox`) | no — the puller grant covers every sandbox |
