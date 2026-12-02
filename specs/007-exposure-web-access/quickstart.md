# Quickstart: exposure and web access

**Spec**: [spec.md](./spec.md) — **Contract**:
[contracts/exposure-k8s.md](./contracts/exposure-k8s.md)

This is the live proof for 007. It uses two installations on one gateway
(`joczbox` on scope `dev`, `joczbox-prod` on scope `prod`) and the same workspace
name in both.

## Prerequisites

- Both OpenShell scopes exist and the operator subject is a `user` in each.
- Each scope carries its inference providers (`local-llm`; `remote-rh-enmaas`
  only where intended).
- The operator has the route Role in the gateway namespace
  (`hack/grant-route-role.sh`).
- The Gateway is `openshell-grpc-gateway` in `openshift-ingress`, listener
  section `grpc`; the wildcard certificate and `server_sans` cover the base
  domain.
- The images are built and pinned; `joczbox-prod` names `spec.image.digest`.

## 1. Build and install

```sh
make generate manifests
make test
# deploy the operator, then set the site arguments for each installation:
hack/apply-site-args.sh --namespace joczbox --scope dev \
  --hypershell-url <url> --gateway-name <gateway> \
  --base-domain gw.okd.kieley.io \
  --route-gateway openshell-grpc-gateway \
  --route-gateway-namespace openshift-ingress --route-section grpc \
  --operator-image <digest> --job-image <digest>
```

Repeat for `joczbox-prod` with scope `prod`. The `--route-gateway` value is the
**Gateway**, not the listener.

## 2. Declare two services in both installations

```yaml
apiVersion: joczbox.kieley.io/v1alpha1
kind: Workspace
metadata:
  name: proof-ws          # the same name in both namespaces
spec:
  mode: interactive
  inference: local
  org: forgejo.apps.okd.kieley.io/forgejo
  image:
    digest: <image digest>   # required outside the image namespace
  secrets:
    runtime: joczbox-runtime
  seed:
    forgeURL: https://forgejo.apps.okd.kieley.io
    owner: forgejo
    repos: [{name: fs-scratch-0, revision: main}]
  exposure:
    mode: service
    baseDomain: gw.okd.kieley.io
    services:
      - name: svc
        port: 15000
      - name: zellij
        port: 8082
```

```sh
oc apply -n joczbox -f proof-ws.yaml
oc apply -n joczbox-prod -f proof-ws.yaml
```

## 3. Objects and acceptance

```sh
oc get httproute,backendtrafficpolicy -n openshell-d9137def5cbe1181 \
  -l joczbox.kieley.io/workspace=proof-ws \
  -o custom-columns=KIND:.kind,NAME:.metadata.name,HOST:.spec.hostnames[0]
```

Expected: four routes and four policies, with names such as
`dev--proof-ws--svc`, `dev--proof-ws--zellij`, `prod--proof-ws--svc`,
`prod--proof-ws--zellij`, and hosts that carry each scope.

Each route must show `Accepted=True` and `ResolvedRefs=True`; `Exposed=True`
follows only then.

```sh
oc get jbws -A -o custom-columns=NS:.metadata.namespace,SCOPE:.status.openshellWorkspace,EXPOSED:.status.conditions[?\(@.type==\"Exposed\"\)].status,SERVICES:.status.exposedServices[*].name
```

## 4. Open the OpenCode web

The status URL is the browser URL, with no `:8080`:

```sh
oc get jbws -n joczbox proof-ws -o json | jq -r '.status.exposedServices[] | select(.name=="svc") | .url'
# https://dev--proof-ws--svc.gw.okd.kieley.io/
```

Open the pairing link first (Secret `joczbox-pairing-proof-ws`), then the URL.
Verify a state-changing request succeeds (the Origin rewrite is in place):

```sh
curl -sk -b jar -X POST -H "Origin: https://<host>" \
  -H 'content-type: application/json' -d '{}' \
  "https://<host>/api/session/<id>/agent"
# 400 (a payload error) means authenticated; 401 means the Origin rewrite is missing
```

Repeat for `joczbox-prod`. Both URLs return `200` simultaneously.

## 5. The zellij page and the terminal fallback

The page is exposed; the terminal is reached by the documented forward:

```sh
# page
curl -sk -o /dev/null -w '%{http_code}\n' https://<scope>--proof-ws--zellij.gw.okd.kieley.io/
# 200

# terminal: loopback forward over the gateway gRPC stream
openshell -g okd --workspace <scope> forward service proof-ws \
  --target-port 8082 --local 8082

# token (never in status)
openshell -g okd --workspace <scope> sandbox exec proof-ws -- \
  sh -lc 'sed -n "s/^token_[0-9]*: //p" /sandbox/zellij-web-token.txt | tail -1'
```

Open `http://127.0.0.1:8082/` and paste the token. The forward reaches zellij
(`401` unauthenticated, `101` with a session). **Do not** expect the terminal
through the route: the gateway returns `502` for the upgrade; the route serves
the page only.

## 6. Deletion isolation

```sh
oc delete -n joczbox proof-ws
# joczbox-prod/proof-ws keeps its routes, policies, services and URLs
```

Assert the prod URL still returns `200` and the dev objects are gone. The
remaining installation is untouched.

## 7. Legacy cleanup (one-time, pre-007)

For a 0.3.0-rc.0 installation, remove the old objects after checking their
labels; do not run a blind delete across installations:

```sh
oc get httproute -n <gateway-ns> <sandbox>-services -o json | jq '.metadata.labels'
oc delete httproute -n <gateway-ns> <sandbox>-services
oc delete backendtrafficpolicy -n <gateway-ns> <sandbox>-streaming
```

## 8. Gates

```sh
make generate manifests && make test && make test-race && make lint
bash hack/coverage.sh
bash hack/crd-compat.sh v0.3.0-rc.0
bash releases/test/apply-release-test.sh
```

## 9. Out of scope

- Ingress WebSocket / a relay (post-007 manual).
- Outbound WebSocket proxy/policy (post-007 optional).
- OpenCode web client on 4096.
