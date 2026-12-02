# Kubernetes exposure contract (007)

Two objects **per declared service**, in the **gateway namespace** (the
namespace of the gateway record). The `Workspace` lives in the installation
namespace; the objects carry ownership labels, not a cross-namespace owner
reference, and the `Workspace` finalizer removes them.

## HTTPRoute

```yaml
apiVersion: gateway.networking.k8s.io/v1
kind: HTTPRoute
metadata:
  name: <scope>--<sandbox>--<service>
  namespace: <gateway namespace>
  labels:
    app.kubernetes.io/part-of: joczbox
    app.kubernetes.io/managed-by: joczbox-operator
    joczbox.kieley.io/openshell-workspace: <scope>
    joczbox.kieley.io/workspace: <workspace name>
    joczbox.kieley.io/sandbox: <sandbox name>
spec:
  parentRefs:
    - group: gateway.networking.k8s.io
      kind: Gateway
      name: <--route-gateway>                 # openshell-grpc-gateway
      namespace: <--route-gateway-namespace>  # openshift-ingress
      sectionName: <--route-section>          # grpc
  hostnames: ["<scope>--<sandbox>--<service>.<baseDomain>"]
  rules:
    - filters:
        - type: RequestHeaderModifier
          requestHeaderModifier:
            set:
              - name: Origin
                value: "http://127.0.0.1:<targetPort>"   # or service.origin
      backendRefs:
        - group: ""
          kind: Service
          name: openshell-gateway
          port: 8090
```

`8090` is the gateway Service's `http` port (`appProtocol: http`), which makes
Envoy dial HTTP/1.1 to the pod; the `grpc` port (`8080`) is HTTP/2 and is not
used for service traffic. The Service has a platform-managed
`BackendTLSPolicy`; the operator does not create or modify it.

## BackendTrafficPolicy

```yaml
apiVersion: gateway.envoyproxy.io/v1alpha1
kind: BackendTrafficPolicy
metadata:
  name: <scope>--<sandbox>--<service>-streaming
  namespace: <gateway namespace>
  labels: <same ownership labels>
spec:
  targetRefs:
    - group: gateway.networking.k8s.io
      kind: HTTPRoute
      name: <scope>--<sandbox>--<service>
  timeout:
    http:
      requestTimeout: "0s"
      connectionIdleTimeout: "1h"
      maxStreamDuration: "0s"
```

## Rules

1. **Parent reference.** The Gateway **name**, **namespace** and listener
   **section** come from `--route-gateway`, `--route-gateway-namespace` and
   `--route-section`. The Gateway name is never taken from the listener name.
   Writes enabled with no Gateway name is `Exposed=False/RouteNotConfigured`; no
   placeholder route is written.
2. **Naming.** Both objects are qualified by scope, sandbox and service. Two
   installations that declare the same workspace and service names produce
   distinct objects and hosts.
3. **Host.** `<scope>--<sandbox>--<service>.<baseDomain>`; the composed label is
   at most 63 characters. The scope is always present, including the `default`
   scope.
4. **Public URL.** Derived from the host: `https://<host>/`, with
   `--gateway-public-port` appended only when it is not 443. It is used for
   `status.exposedServices[].url`, `PairURL`, the pairing link and the `Exposed`
   message. `OPENCODE_WEB_ORIGIN` is omitted in the supported topology (4096 is
   not exposed); it never names a host the operator does not publish and never
   creates one. The platform's service URL (which carries the
   internal `:8080`) is never copied into status.
5. **Acceptance.** `Exposed=True` only when **every** declared service's route
   has `Accepted=True` and `ResolvedRefs=True` for the configured parent. The
   status is read through an uncached reader. A route accepted by another parent
   does not count. Reasons: `RouteNotConfigured`, `RoutePending`,
   `RouteNotAccepted`, `RouteBackendUnresolved`.
6. **Server-side apply** with field manager `joczbox-operator` and the
   ownership labels above.
7. **Removal.** Withdraw each declared service through the gateway, then delete
   its route and policy. A service removed from the spec is withdrawn and
   deleted; `status.exposedServices` loses it. The finalizer performs the same
   cleanup on workspace deletion. Previous gateway namespace and previous scope
   are cleaned when either changes.
8. **Legacy.** `<sandbox>-services`/`<sandbox>-streaming` from `v0.3.0-rc.0` are
   removed by a label-checked runbook step, not automatically.
9. **Failure** (missing base domain, unset/wrong Gateway, missing RBAC) sets
   `Exposed=False` with the matching reason, keeps the sandbox running, and
   retries. A route problem never fails the workspace.
10. **RBAC** is a Role in the gateway namespace for `httproutes` and
    `backendtrafficpolicies` (`get,list,watch,create,update,patch,delete`),
    installed by `config/bootstrap/` via `hack/grant-route-role.sh`. The grant
    adds a subject; it does not replace other installations' subjects.
11. **Prerequisite**: the gateway's `server_sans` includes `*.<baseDomain>`; the
    runbook checks it before exposure is declared usable.

## Services and web access

| Service | Port | Browser surface | Notes |
|---|---|---|---|
| `svc` | 15000 | OpenCode app | Pairing cookie; SSE; Origin rewrite required for state-changing requests |
| `zellij` | 8082 | Zellij page + token login | Opt-in; terminal WebSocket is **not** carried by the gateway route |
| `web` | 4096 | Not exposed | SameSite cookie prevents pairing through the gateway |

The zellij terminal is reached with:

```sh
openshell -g <gateway> --workspace <scope> forward service <sandbox> \
  --target-port 8082 --local 8082
```

The token is read from `/sandbox/zellij-web-token.txt` (or `tokens.env`) inside
the sandbox; it never reaches status.

## Invariants

- The operator never writes to the sandbox namespace (pods, PVCs, Services).
- The operator never creates a Gateway, listener, certificate or
  `BackendTLSPolicy`, and never takes a cluster-scoped permission.
- The manager cache stays scoped to the installation namespace.
- No credential, pairing value or token appears in status, events or logs.
- No WebSocket platform configuration, proxy setting, egress policy or relay is
  part of this contract.
