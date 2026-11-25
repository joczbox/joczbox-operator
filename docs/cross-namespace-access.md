# Cross-namespace access model

The operator runs in one project namespace (`joczbox`). This document states
exactly what it needs to reach outside that namespace, how each access is
granted, and why the answer is **no cluster-scoped role or binding at runtime**.

Verified against the live OKD cluster on 2026-11-25 (see the appendix for the
commands).

## Principle

Three different mechanisms are conflated by the phrase "access to the platform".
Keeping them apart is what makes least privilege possible:

| Mechanism | Applies to | Can be namespaced? |
|---|---|---|
| Kubernetes RBAC | Kubernetes API objects | Yes, per namespace |
| Network reachability | Services, routes, DNS | Yes, per namespace (NetworkPolicy) |
| Credentials | OIDC tokens for HTTP/gRPC APIs | Yes, a Secret in the project namespace |

hypershell and the OpenShell gateway are **APIs reached over the network**. The
operator holds no Kubernetes permission in their namespaces because it never
reads their objects: it calls their endpoints with a bearer token. The only
Kubernetes object in a foreign namespace that the design could use is the
agent-sandbox `Sandbox` CR, and S0 deliberately does not read it.

## Access matrix

| Target | Namespace | What | Mechanism | Cluster-scoped? |
|---|---|---|---|---|
| Project namespace | `joczbox` | `Workspace` get/list/watch; `Workspace/status` get/patch/update; `Secret` get | `Role` + `RoleBinding` | No |
| hypershell API | `hypershell` | HTTP `:8000` (`hypershell.example.com`) | Egress + OIDC client credential | No RBAC |
| Keycloak token endpoint | `hypershell-keycloak` (route) | HTTPS `443` | Egress + credential | No RBAC |
| OpenShell gateway | `openshell-<gateway-id>` (route) | HTTPS `443` gRPC | Egress + OIDC client credential | No RBAC |
| Platform identity | realm `hypershell` | token audiences | Two grants: `platform-*` (API, `aud=hypershell-api`) and `client-*` (gateway, `aud=<gateway client>`) | No RBAC |
| agent-sandbox `Sandbox` | `openshell-<gateway-id>-<workspace>` | `get` **if** corroboration is enabled | `Role` + `RoleBinding` in that namespace | No (opt-in artifact, not applied) |
| CRD | cluster | install `workspaces.joczbox.kieley.io` | `make install` by an admin | **Yes, install-time only** |

So the complete runtime privilege set is three rules in one namespace:

```yaml
kind: Role
rules:
- apiGroups: [""]                 # the credential Secret
  resources: [secrets]
  verbs: [get]
- apiGroups: [joczbox.kieley.io]
  resources: [workspaces]
  verbs: [get, list, watch]
- apiGroups: [joczbox.kieley.io]
  resources: [workspaces/status]
  verbs: [get, patch, update]
```

## Target detail

### hypershell — network and credential, not RBAC

- Address: `http://hypershell.example.com:8000`
  (Service ports `8000, 9000, 8434, 4433`; only `8000` is used).
- Discovery and the gateway record come from `GET /gateways`; the credential
  comes from a per-gateway `OpenShellGatewayServiceAccount`.
- Kubernetes permission required in `hypershell`: **none**. A Service is
  reachable cluster-wide; RBAC does not gate it.
- Prerequisite: the platform identity must hold a `gateway:viewer` role binding
  for the gateway, or the API returns an empty list; and its token must carry
  `aud=hypershell-api`, which a hypershell-provisioned gateway service account
  never does (the platform's reconciler removes extra mappers). That is why the
  operator carries two grants. Both are platform-team actions; the bootstrap
  used for the shadow run is recorded in `specs/001-workspace-operator-s0/shadow-results.md`.

### OpenShell gateway — network and credential, not RBAC

- Address: the Gateway record's route, observed live as
  `https://gw-openshell.example.com` (port `443`).
- Because the address is a **route**, traffic leaves via the ingress router.
  That matters: the gateway namespace itself has no NetworkPolicy, but if the
  operator instead dialled the in-cluster `openshell-gateway` Service
  (`8080/8090/9090`), the policies in `hypershell`
  (`openshell-gateway-allow-router`, `-allow-controller-health`) would have to
  be extended with an allow for `joczbox` — a cross-namespace network grant we
  do not need and do not ask for.
- Kubernetes permission required: **none**.

### agent-sandbox `Sandbox` — the only Kubernetes object outside the project

The CR lives in the **workspace namespace**, not the gateway namespace:

| Object | Namespace | Owner label |
|---|---|---|
| gateway | `openshell-example` | `hypershell.redhat.io/managed: "true"` |
| sandbox `sandbox-1` | `openshell-example-default` | `openshell.ai/managed-by: openshell` |

The workspace namespace is derived as `<gateway-namespace>-<workspace>`; the
workspace name is `default` in the current adapter (`internal/gateway`). Confirm
both before relying on it — a gateway re-creation changes the hash.

**S0 does not read it.** The gateway API already reports sandbox name, phase,
conditions, policy version and service endpoints; the CR adds pod identity and
its own `Ready`/`Suspended` conditions, which S0 does not report. Reading it
would mean one of:

| Option | Grant | Cost |
|---|---|---|
| A. Cluster read | `ClusterRole` on `sandboxes` `get,list,watch` + `ClusterRoleBinding` | Every tenant's sandboxes become visible to the operator; the only cluster-wide RBAC in the system |
| B. Per-workspace read (recommended if ever needed) | `Role` with `get` on `sandboxes` in `openshell-<id>-default`, bound by a `RoleBinding` there | Lifecycle coupling: the namespace is owned by hypershell and changes when the gateway is recreated; needs a re-grant |
| C. No read (current) | none | State lags by ≤ 60 s (resync), and CR-level corroboration is unavailable |

Option B is shipped as a ready artifact, **not applied by any target**:
`config/cross-namespace/agent-sandbox-reader.yaml` with
`hack/grant-sandbox-read.sh <namespace>`. It is `get`-only on purpose: `list` and
`watch` would make the cache need that namespace, which is exactly the coupling
we are avoiding. A corroboration read would use `mgr.GetAPIReader()` (one GET,
uncached) rather than an informer.

### CRD — the one cluster-scoped privilege

`CustomResourceDefinition` cannot be namespaced. Installing it is a one-time
admin action (`make install`); the operator's own service account never holds
it, and `make undeploy` does not remove it (treat CRD deletion as a data-safety
event).

## What is deliberately absent

| Not granted | Why |
|---|---|
| Any `ClusterRole`/`ClusterRoleBinding` | No runtime need; the container is namespace-scoped and the cache is scoped to it |
| `agents.x-k8s.io` in the manager role | S0 reads sandbox state from the gateway |
| `configmaps` | Nothing is read from a ConfigMap |
| `leases`, `events` | Leader election is off and no events are emitted |
| `tokenreviews`, `subjectaccessreviews` | Only needed for authenticated metrics; metrics are plain HTTP |
| `nodes`, `namespaces`, `persistentvolumes` | Never read |
| Secrets outside `joczbox` | The credential lives in the project namespace |

## Verification

```sh
KUBECONFIG_CONTEXT=default/api-okd-kieley-io:6443/cluster-admin
NS=joczbox

# 1. Nothing cluster-scoped belongs to this operator.
kubectl --context $KUBECONFIG_CONTEXT get clusterrole,clusterrolebinding -o name | grep -i joczbox || echo "none"

# 2. The Role is exactly the three rules above.
kustomize build config/default | grep -A40 'kind: Role$'

# 3. The service account can do only that.
kubectl --context $KUBECONFIG_CONTEXT -n $NS auth can-i --list \
  --as=system:serviceaccount:$NS:joczbox-operator-controller-manager

# 4. No sandbox permission in the default install.
kubectl --context $KUBECONFIG_CONTEXT auth can-i get sandboxes \
  -n openshell-example-default \
  --as=system:serviceaccount:$NS:joczbox-operator-controller-manager   # must be "no"

# 5. Network reachability from a pod in the project namespace.
kubectl --context $KUBECONFIG_CONTEXT -n $NS run reach --rm -it --restart=Never \
  --image=curlimages/curl -- \
  curl -sS -o /dev/null -w '%{http_code}\n' \
  http://hypershell.example.com:8000/gateways   # 200 or 401, not a timeout
```

The last command settles the only real cross-namespace question: DNS and egress,
not RBAC.

## If the project namespace gains a default-deny

There is no NetworkPolicy in `joczbox` today. When one is added, the operator
needs egress to three places — allow them explicitly rather than opening the
namespace:

```yaml
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata:
  name: joczbox-operator-egress
  namespace: joczbox
spec:
  podSelector:
    matchLabels:
      app.kubernetes.io/name: joczbox-operator
  policyTypes: [Egress]
  egress:
  - to: [{namespaceSelector: {matchLabels: {kubernetes.io/metadata.name: hypershell}}}]
    ports: [{protocol: TCP, port: 8000}]
  - ports: [{protocol: TCP, port: 443}]      # gateway and Keycloak routes
  - ports: [{protocol: UDP, port: 53}, {protocol: TCP, port: 53}]   # cluster DNS
```

Note the absence of a rule for the gateway Service: the gateway is reached on
443 through the router, so no rule into `openshell-<id>` is needed.

## Appendix: observed facts (2026-11-25)

```text
hypershell.example.com.hypershell.svc         ClusterIP 10.0.0.10  8000,9000,8434,4433
openshell-gateway.openshell-example ClusterIP 10.0.0.10 8080,8090,9090
sandbox sandbox-1                            openshell-example-default (Ready)
gateway namespace label                      hypershell.redhat.io/managed=true
workspace namespace labels                   openshell.ai/gateway-id=d9137def5cbe1181,
                                             openshell.ai/sandbox-workspace=default
gateway route                                https://gw-openshell.example.com
OIDC issuer                                  https://keycloak.example.com/realms/hypershell
NetworkPolicies in hypershell                openshell-gateway-allow-router,
                                             openshell-gateway-allow-controller-health
NetworkPolicies in joczbox                   none
```
