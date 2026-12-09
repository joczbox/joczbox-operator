# Research: exposure and web access

**Spec**: [spec.md](./spec.md) — **Data model**: [data-model.md](./data-model.md)
— **Contract**: [contracts/exposure-k8s.md](./contracts/exposure-k8s.md)

The findings below were taken from a live two-installation cluster on
2026-12-02 (scopes `dev` and `prod`, same workspace name in both) and are the
evidence for the requirements and for the explicit exclusions in the spec. The
raw transcripts and binding values are held in the private annex
(`.opencode/private-specs/007-exposure-web-access/`); this page keeps the
findings and decisions with example hosts.

## 1. The route names the listener, not the Gateway

The operator built:

```yaml
parentRefs:
  - name: grpc                      # --gateway-listener, the listener name
    namespace: openshift-ingress
    sectionName: grpc
```

The working OpenShell console route builds:

```yaml
parentRefs:
  - name: openshell-grpc-gateway   # the Gateway
    namespace: openshift-ingress
    sectionName: grpc
```

`--gateway-listener` was used as `parentRefs[].name`, and the section was
hard-coded to `grpc`. Envoy therefore had no matching parent: the route was
never programmed. With both operators paused and only the name corrected, the
prod host returned **HTTP 200** with the app HTML. With `grpc`, every request
returned **404**.

The install runbook and `config/install/dev/README.md` documented
`--gateway-listener=grpc`, so this is a site-configuration regression
introduced with the install overlays. The 0.2.0 deployment used the Gateway name
in its overlay.

## 2. Exposure objects are not scope-qualified

Both installations write one `HTTPRoute <workspace>-services` and one
`BackendTrafficPolicy <workspace>-streaming` into the **shared** gateway
namespace (`<gateway-namespace>`). The names contain the sandbox but not the
scope.

The live route showed `host=<scope>--<workspace>--svc.<baseDomain>` for each
scope, and a route edit for one scope was immediately rewritten by the other
installation's operator. Both workspaces reported `Exposed=True/ExposureReady`
from their own write. The port-forward proof also showed the sandbox itself was
healthy: the workspace was `Ready`, seeded, and `sandbox exec` returned a uid.

## 3. The published URL names an internal port

- `status.exposedServices[].url` was
  `https://<scope>--<workspace>--svc.gw.example.com:8080/`.
- The Gateway listener is HTTPS on **443**; `8080` is closed on the edge address
  `<edge-address>` and `443` is open.
- The OpenShell gateway binds `0.0.0.0:8080` (`gateway.toml`), and the platform
  mints the service URL with that internal port. The SDK returns it; the CLI
  table hides it.
- The operator's create-time `PairURL` is already correct
  (`https://<host>/`), so there were two competing URL notions.

## 4. `Exposed` was not an observation

`reconcileExposure` set `Exposed=True/ExposureReady` after `Routes.Apply`
returned, without reading the route status. The route could be orphaned and the
condition still said ready. The route status is readable with the existing Role
(`get,list,watch` on `httproutes`), but the manager cache is scoped to the
installation namespace, so a route read needs an uncached reader
(`mgr.GetAPIReader()`).

## 5. Multi-service is required for the web surfaces

The image runs:

| Port | Process | Purpose |
|---|---|---|
| 15000 | `opencode serve --service` | OpenCode browser app / pairing / state-changing API |
| 4096 | `opencode serve` | OpenCode web client |
| 8082 | `zellij web` | zellij web client (token login) |

The operator exposed only one service (`svc:15000`). The OpenCode **4096** client
cannot pair through the gateway: the service session cookie is `SameSite=Lax`
and 4096 is a different hostname, so the image docs keep it local-forward only.
The supported OpenCode web surface is `svc:15000`, which serves the app and uses
SSE (`/event`), not WebSocket. The operator's `OPENCODE_WEB_ORIGIN` currently
names a `--web` host that is never exposed; 007 omits it rather than inventing a
URL.

Zellij's page is served at 8082 and its login is
`POST /command/login {auth_token}` → `session_token` cookie
(`SameSite=Strict`). A token is minted in the sandbox at
`/sandbox/zellij-web-token.txt` and `tokens.env`.

## 6. Ingress WebSocket is blocked by the OpenShell gateway

This is the decisive transport finding, independent of routing:

| Probe | Result |
|---|---|
| Loopback inside the sandbox, valid session, `/ws/terminal` | **101 Switching Protocols** |
| Through the gateway route, unauthenticated | **502** |
| Through the gateway route, valid `session_token` | **502** |
| Through the gateway route, backend `8090` (Service `http`) | **502** |
| Through the gateway route, backend `8080` (Service `grpc`) | **502** |
| Envoy access log | `upstream_reset_before_response_started{protocol_error}`, upstream `<gateway-pod-ip>:8080` |
| OpenShell gateway log for the upgrade | **no request logged** — reset before the app |
| Gateway config `enable_websocket_tunnel` set to `true`, gateway restarted, verified in the pod | **no change**: still 502 on both ports |

The gateway is `quay.io/opendatahub/odh-openshell-gateway:v0.1.10-rhaiv.3`; the
data plane is Envoy **1.37.3** (`89fee998e13fd53a26df1c492bc0f9bf0fabc5be/1.37.3`)
with Envoy Gateway **1.7.4**. Envoy supports WebSocket upgrades; the reset is
the OpenShell gateway's HTTP service layer, not Envoy and not the sandbox
(zellij upgrades to 101 on loopback). The gateway Service has a platform-managed
`BackendTLSPolicy` (re-encryption); the operator does not own it.

`enable_websocket_tunnel` is rendered from the Helm value
`server.enableWebsocketTunnel` (default `false`) into
`ConfigMap/openshell-gateway-config` key `gateway.toml`. The experiment changed
the live ConfigMap and restarted the gateway; it did **not** enable service
upgrades. The change was reverted.

The verified fallback is `openshell forward service`, which forwards a local
loopback port to the sandbox over the gateway's **gRPC** stream:

```sh
openshell -g okd --workspace prod forward service <workspace> \
  --target-port 8082 --local 8082
```

Verified: page `200`; upgrade `401` unauthenticated (reaches zellij), versus
`502` through the route.

## 7. The egress-proxy information, assessed

External information describes OpenShell WebSocket support through the sandbox
egress proxy (`http://<egress-proxy>:3128`, HTTP CONNECT, L7 inspection with
`protocol: websocket`). That is **sandbox egress** — a process inside the
sandbox connecting to an external endpoint. The zellij failure is **ingress**:

| | Egress (the information) | Zellij failure (ingress) |
|---|---|---|
| Initiator | process in the sandbox | browser outside the sandbox |
| Path | sandbox → proxy → external WS | browser → Envoy → gateway → sandbox loopback |
| Controls | `HTTP_PROXY`/`HTTPS_PROXY`, proxy-aware client, `protocol: websocket`, L7 rules | gateway loopback service proxy |
| Relevance to 007 | none for the terminal | the failing path |

Two live facts:

- The sandbox environment in this deployment has **no** `HTTP_PROXY` or
  `HTTPS_PROXY` (the env was inspected; only `OPENCODE_*`, CA bundles and
  `JOCZBOX_INFERENCE` are present).
- The operator's policy bundle has **no** `protocol: websocket` rules; its
  egress endpoints are host/port entries (`github`, `forgejo`, `freshnews`).

The information is useful in three ways, all outside 007: it sharpens the
upstream question (OpenShell's WebSocket support is egress-oriented; ask whether
ingress loopback services support RFC 6455), it is the checklist for a future
in-sandbox relay or any outbound-WebSocket tool, and it documents the supervisor
limits (4 MiB text, 4,096 fragments, 2-minute assembly, close codes 1009/1008).
It does not fix the ingress terminal and no proxy/policy change is made in 007.

## 8. Decisions

| Decision | Choice |
|---|---|
| Route parent | `--route-gateway`, `--route-gateway-namespace`, `--route-section`; no placeholder; fail closed |
| Object names | `<scope>--<sandbox>--<service>` and `…-streaming`; scope label |
| URL | derived from the route host, `https`, public port 443 omitted; platform URL not used |
| Services | additive `spec.exposure.services[]`; default single `svc`/port |
| `Exposed` | gated on `Accepted` + `ResolvedRefs` for the configured parent, via an uncached reader |
| Legacy objects | runbook cleanup, not automatic |
| Zellij | opt-in page; terminal via `openshell forward service`; no route WS claim |
| WebSocket platform | no change in 007; upstream ask and optional egress task deferred |
| OpenCode 4096 | not exposed |

## 9. Post-007 manual backlog (not part of this spec)

- **Upstream ask**: ingress WebSocket for loopback service exposure. Include the
  101/502 evidence, the no-log result, both backend ports, the flag experiment,
  and the Envoy/OpenShell versions.
- **Optional task**: outbound WebSocket for sandbox workloads (egress proxy,
  `protocol: websocket`, limits); verify the proxy env is present first.

## 10. Version matrix

| Component | Version |
|---|---|
| Envoy data plane | 1.37.3 (`distroless-v1.37.3`) |
| Envoy Gateway | 1.7.4 |
| OpenShell gateway | `v0.1.10-rhaiv.3` |
| OKD | 4.22.0-okd-scos.10 |
| Gateway API | `gateway.networking.k8s.io/v1` |
| Envoy policy API | `gateway.envoyproxy.io/v1alpha1` |
