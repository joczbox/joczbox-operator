# Bootstrap: route ownership in the gateway namespace

The operator owns two Kubernetes objects per exposed workspace, and they must
live in the **gateway namespace** because their backend is the
`openshell-gateway` Service there:

- `HTTPRoute` (`<sandbox>-services`)
- `BackendTrafficPolicy` (`<sandbox>-streaming`)

That namespace is dynamic (`openshell-<gateway-id>`), so the grant is applied by
this bootstrap rather than shipped inside the operator, which must not be able to
create its own permissions.

## Apply

```sh
hack/grant-route-role.sh openshell-<gateway-id>
```

The script renders `gateway-route-role.yaml` with the real namespace, applies it,
and verifies with `kubectl auth can-i` that the operator's service account can
create an `HTTPRoute` there and still cannot create a `Sandbox`.

## Revoke

```sh
hack/grant-route-role.sh --delete openshell-<gateway-id>
```

## Why not a ClusterRole

The operator only needs two resource kinds in one namespace. A ClusterRole would
grant route ownership in every namespace, which the single-project model
deliberately avoids.
