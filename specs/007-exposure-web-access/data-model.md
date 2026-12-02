# Data model: exposure and web access

**Spec**: [spec.md](./spec.md) — **Research**: [research.md](./research.md)

## Spec — additive change

`WorkspaceSpec.Exposure` gains a list. The existing `port` and `serviceName`
remain for compatibility and compose a single-service list when `services` is
empty.

```yaml
exposure:
  mode: service            # service | none
  baseDomain: gw.example.com
  port: 15000              # deprecated sugar for the default service
  serviceName: svc         # deprecated sugar for the default service
  services:
    - name: svc
      port: 15000
      origin: http://127.0.0.1:15000   # optional; this is the default
      authorizationMode: strip          # strip | bearer (strip default)
      streaming: true                   # apply the SSE/WebSocket timeouts
    - name: zellij
      port: 8082
```

| Field | Type | Rules |
|---|---|---|
| `services[].name` | string | DNS label, unique, ≤21 chars (host-label budget) |
| `services[].port` | int32 | 1–65535; defaults to `exposure.port` for the default service |
| `services[].origin` | string | optional; defaults to `http://127.0.0.1:<port>` |
| `services[].authorizationMode` | string | `strip` (default) or `bearer`; matches the gateway |
| `services[].streaming` | bool | default `true`; applies the 1 h idle / no request timeout policy |
| `services` | list | ≤8; empty means `[{name: svc, port: exposure.port}]` |

`mode: none` ignores the list and withdraws everything, as today.

## Status — no schema change

`status.exposedServices[]` already carries `name`, `port`, `url`. It keeps its
meaning:

- `port` is the **sandbox target port** (15000, 8082), not the public edge port.
- `url` is the **derived public URL**; never the platform's service URL and never
  contains the internal `:8080`.
- The entry exists only for a declared service that has been exposed; a removed
  service is withdrawn and the entry disappears.

`status.openshellWorkspace` and `status.gateway` already name the location and
are unchanged.

## Computed values

For a workspace in scope `S`, sandbox `B`, base domain `D`, public scheme/port
`https`/`443`:

| Value | Rule |
|---|---|
| Host | `S--B--service.D` |
| Public URL | `https://<host>/` (append `:<port>` only when the public port is not 443) |
| `HTTPRoute` name | `S--B--service` |
| `BackendTrafficPolicy` name | `S--B--service-streaming` |
| Policy `targetRefs[].name` | the `HTTPRoute` name |
| Labels | `part-of=joczbox`, `managed-by=joczbox-operator`, `workspace=<name>`, `sandbox=B`, `openshell-workspace=S` |
| Origin rewrite | `http://127.0.0.1:<service.port>` unless `origin` overrides |
| `PairURL` | derived from the default `svc` service |
| `OPENCODE_WEB_ORIGIN` | omitted (or the app origin); never a `--web` host the operator does not expose |

The names are unique: the scope is unique per gateway, the sandbox is unique per
scope, and the service name is unique in the spec.

## Conditions

`Exposed` is derived, not assumed.

| Reason | Meaning |
|---|---|
| `ExposureDisabled` | `mode: none`; everything withdrawn |
| `RouteNotConfigured` | writes enabled but no `--route-gateway` |
| `RoutePending` | objects applied; at least one route has no status yet |
| `RouteNotAccepted` | a route's `Accepted` is not `True` for the configured parent |
| `RouteBackendUnresolved` | `ResolvedRefs` is not `True` |
| `RouteNotApplied` | the apply/delete call failed |
| `GatewayExposeFailed` | the gateway `Expose`/`Unexpose` call failed |
| `ExposureReady` | every declared service is accepted and resolved |

The condition message names the failing service and the Gateway reference. It
never contains a credential, token or pairing value.

## Legacy

A pre-007 installation may have:

```
HTTPRoute/<sandbox>-services
BackendTrafficPolicy/<sandbox>-streaming
```

They are not part of the new key space. They are removed by the runbook, which
first checks the labels (`workspace`, `sandbox`, `managed-by`) and notes that two
installations may share the same workspace name. The operator does not delete
them automatically.

## Deferred (not modeled in 007)

- Ingress WebSocket support: an upstream question, not a field.
- Outbound WebSocket/proxy policy: an optional future egress task.
- Relay: a separate increment.
- OpenCode 4096: intentionally absent from the service list.
