# Kubernetes exposure contract

Two objects, both in the **gateway namespace** (the namespace of the gateway
record), owned by the `Workspace`:

## HTTPRoute

```yaml
apiVersion: gateway.networking.k8s.io/v1
kind: HTTPRoute
metadata:
  name: <sandbox>-services
  namespace: <gateway-namespace>
  labels: {app.kubernetes.io/part-of: joczbox}
  ownerReferences: [Workspace]
spec:
  parentRefs:
    - name: example-gateway-listener
      namespace: openshift-ingress
      sectionName: grpc
  hostnames: ["<workspace>--<sandbox>--svc.<baseDomain>"]
  rules:
    - filters:
        - type: RequestHeaderModifier
          requestHeaderModifier:
            set: [{name: Origin, value: "http://127.0.0.1:<port>"}]
      backendRefs:
        - name: openshell-gateway
          port: 8080
```

## BackendTrafficPolicy

```yaml
apiVersion: gateway.envoyproxy.io/v1alpha1
kind: BackendTrafficPolicy
metadata:
  name: <sandbox>-streaming
  namespace: <gateway-namespace>
  ownerReferences: [Workspace]
spec:
  targetRefs:
    - group: gateway.networking.k8s.io
      kind: HTTPRoute
      name: <sandbox>-services
  timeout:
    http:
      requestTimeout: "0s"
      connectionIdleTimeout: "1h"
      maxStreamDuration: "0s"
```

## Rules

1. **Naming** is per sandbox so several workspaces coexist.
2. **Host** is `<workspace>--<sandbox>--svc.<baseDomain>`; the gateway returns
   the same host with its internal `:8080`, which status reports verbatim.
3. **Server-side apply** with field manager `joczbox-operator`; the objects carry
   an owner reference to the `Workspace` so deletion cleans them up.
4. **Removal** deletes both objects; the gateway service is removed through the
   write adapter.
5. **Failure** (missing base domain, namespace, or RBAC) sets
   `Exposed=False` with `BaseDomainMissing`/`RouteNotApplied`, keeps the sandbox
   running, and retries.
6. **RBAC** is a Role in the gateway namespace for exactly `httproutes` and
   `backendtrafficpolicies` (`get,list,watch,create,update,patch,delete`),
   installed by the bootstrap (`config/bootstrap/`). No ClusterRole.
7. **Prerequisite**: the gateway's `server_sans` must include
   `*.<baseDomain>`; the runbook checks it before exposure is declared usable.

## Invariants

- The operator never writes to the sandbox namespace (pods, PVCs, Services).
- The operator never creates a `Gateway` listener or a certificate.
- The route's parent gateway name is installation-specific and configurable
  (`--gateway-listener`), defaulting to `example-gateway-listener` in
  `openshift-ingress`.
