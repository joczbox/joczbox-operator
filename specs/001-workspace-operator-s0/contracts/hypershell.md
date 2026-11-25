# Hypershell adapter contract (`internal/hypershell`)

The operator's source for **gateway identity** and **gateway credentials**. It
is the replacement for `grpcroutes` discovery and hand-created Keycloak clients.

## Interface

```go
type Client interface {
    // FindGateway resolves the gateway by name (or namespace) from the
    // platform's Gateway record. Exactly one match is required.
    FindGateway(ctx context.Context, nameOrNamespace string) (Gateway, error)

    // EnsureServiceAccount returns a usable gateway credential, creating the
    // OpenShellGatewayServiceAccount if absent and storing the returned secret
    // in the referenced Kubernetes Secret.
    EnsureServiceAccount(ctx context.Context, gatewayID string) (Credential, error)
}
```

## Types

| Type | Fields |
|---|---|
| `Gateway` | `ID`, `Name`, `Namespace`, `Endpoint`, `Version`, `Phase` |
| `Credential` | `ClientID`, `ClientSecret`, `Issuer`, `Audience`, `TokenEndpoint`, `LifetimeSeconds`, `GatewayEndpoint` |

## Semantics

1. **Discovery**: `FindGateway` fails closed on zero or multiple matches
   (`ErrNotFound` / `ErrAmbiguous`); no partial configuration is ever used.
2. **Credentials**: `EnsureServiceAccount` is idempotent by gateway and role;
   the returned `ClientSecret` is written to the referenced Secret and never
   returned in status, logs, events or fixtures. A 300 s token lifetime is
   expected; callers refresh before expiry.
3. **RBAC**: the operator's platform identity is bound to a gateway role
   granting `gateways:[read]` and `service_accounts:[create,read,list]` (or
   `gateway:admin` during bring-up).
4. **Fallback**: when the platform API is unavailable, a config switch enables
   direct discovery (`grpcroutes.gateway.networking.k8s.io` by label + gateway
   ConfigMap). The credential path still requires the platform.

## Implementation

- `github.com/openshift-online/hypershell/components/sdk-go` (REST client,
  base URL `http://hypershell.example.com:8000`),
  pinned commit.
- Auth: Keycloak service account (`joczbox-operator`) in realm `hypershell`;
  client id/secret from Secret `joczbox-operator-oidc` in `joczbox`.
- Startup probe calls `FindGateway`; failure surfaces as
  `GatewayReachable=False`, never a crash loop.
