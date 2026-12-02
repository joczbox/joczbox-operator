# Kubernetes exposure contract

> **Superseded by [spec 007](../../007-exposure-web-access/contracts/exposure-k8s.md).**
> This contract documents the original single-service exposure. Since 007 the
> parent is named by `--route-gateway` (not `--gateway-listener`), objects are
> qualified by scope and service, the status URL is derived, and a workspace may
> declare several services. Read 007 before applying this.

Two objects, both in the **gateway namespace** (the namespace of the gateway
record), owned by the `Workspace`:

## HTTPRoute

```yaml
apiVersion: gateway.networking.k8s.io/v1
kind: HTTPRoute
metadata:
  name: sandbox-1-services
  namespace: openshell-example
  labels:
    app.kubernetes.io/part-of: joczbox
    app.kubernetes.io/managed-by: joczbox-operator
    joczbox.kieley.io/workspace: <name>
    joczbox.kieley.io/sandbox: sandbox-1
spec:
  parentRefs:
    - name: example-gateway-listener
      namespace: openshift-ingress
      sectionName: grpc
  hostnames: ["example-workspace--sandbox-1--svc.<baseDomain>"]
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
  name: sandbox-1-streaming
  namespace: openshell-example
  labels:
    app.kubernetes.io/part-of: joczbox
    app.kubernetes.io/managed-by: joczbox-operator
    joczbox.kieley.io/workspace: <name>
    joczbox.kieley.io/sandbox: sandbox-1
spec:
  targetRefs:
    - group: gateway.networking.k8s.io
      kind: HTTPRoute
      name: sandbox-1-services
  timeout:
    http:
      requestTimeout: "0s"
      connectionIdleTimeout: "1h"
      maxStreamDuration: "0s"
```

## Rules

1. **Naming** is per sandbox so several workspaces coexist.
2. **Host** is `example-workspace--sandbox-1--svc.<baseDomain>`; the gateway returns
   the same host with its internal `:8080`, which status reports verbatim.
3. **Server-side apply** with field manager `joczbox-operator`. The objects
   carry ownership labels, not an owner reference: the `Workspace` lives in the
   operator's namespace and the routes live in the gateway namespace, and
   Kubernetes garbage collection does not follow an owner across namespaces (a
   cross-namespace owner reference is invalid and the dependent is collected as
   orphaned). The `Workspace` finalizer deletes them instead.
4. **Pairing link**: once the sandbox is ready, the operator runs `k8s-pair`
   inside the sandbox and writes the first URL to the Secret
   `joczbox-pairing-<name>` under `url`, with `refreshed-at` and `expires-at`
   (five minutes) annotations. Links are single-use, so a new one is minted only
   on request (`joczbox.kieley.io/pair: <nonce>`), never on a timer. The URL is
   never logged and never reaches status.
5. **Removal** deletes both objects; the gateway service is removed through the
   write adapter.
6. **Failure** (missing base domain, namespace, or RBAC) sets
   `Exposed=False` with `BaseDomainMissing`/`RouteNotApplied`, keeps the sandbox
   running, and retries.
7. **RBAC** is a Role in the gateway namespace for exactly `httproutes` and
   `backendtrafficpolicies` (`get,list,watch,create,update,patch,delete`),
   installed by the bootstrap (`config/bootstrap/`). No ClusterRole.
8. **Prerequisite**: the gateway's `server_sans` must include
   `*.<baseDomain>`; the runbook checks it before exposure is declared usable.

## Invariants

- The operator never writes to the sandbox namespace (pods, PVCs, Services).
- The operator never creates a `Gateway` listener or a certificate.
- The route's parent gateway name is installation-specific and configurable
  (`--gateway-listener`), defaulting to `example-gateway-listener` in
  `openshift-ingress`.
