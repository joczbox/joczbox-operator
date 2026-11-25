# Hypershell adapter contract (`internal/hypershell`)

The operator's source for **gateway identity** and **gateway credentials**. It
never writes to the platform: the credential is provisioned out of band and the
adapter only reads it.

## Surface

```go
// Discovery resolves a gateway by name or namespace. Exactly one match is
// required; zero or many are errors (fail closed).
type Discovery interface {
    FindGateway(ctx context.Context, nameOrNamespace string) (Gateway, error)
}

// LoadCredential reads the platform credential from a Secret. It returns
// ErrNotFound or ErrInvalid and never echoes a value.
func LoadCredential(ctx context.Context, reader client.Reader, ref types.NamespacedName) (Credential, error)
```

## Types

| Type | Fields |
|---|---|
| `Gateway` | `ID`, `Name`, `Namespace`, `Endpoint`, `Version`, `Phase` |
| `Credential` | `ClientID`, `ClientSecret`, `Issuer`, `Audience`, `TokenEndpoint` |
| `Credentials` | `Platform`, `Gateway` — two grants, because the audiences differ |

`Endpoint` prefers the record's `RouteAddress`, then `Route`.

## Semantics

1. **Discovery fails closed.** Zero matches → `ErrNotFound`; more than one →
   `ErrAmbiguous`. There is no partial configuration and no fallback: the
   `grpcroutes` path from the design study was removed (decision Q1 — the
   hypershell-managed gateway is the only target).
2. **Credentials are read-only, and there are two of them.** `LoadCredentials`
   reads one Secret:
   - gateway grant: `client-id`, `client-secret`, `issuer`, `audience`,
     `token-endpoint` (hypershell-provisioned service account, audience = the
     gateway's Keycloak client);
   - platform grant (optional, overrides key by key): `platform-client-id`,
     `platform-client-secret`, `platform-issuer`, `platform-audience`,
     `platform-token-endpoint`.

   They cannot be one grant: the management API only accepts tokens with
   `aud=hypershell-api`, a gateway only accepts tokens with `aud=<gateway
   client>`, and the platform's service-account reconciler owns its clients'
   mappers and removes anything extra. Verified live 2026-11-25.

   `EnsureServiceAccount` (creating a platform service account) is **not
   implemented**: S0 must not write to the platform, and provisioning belongs to
   the credential increment. The contract previously promised it; it does not.
3. **Tokens are renewed, not cached forever.** The adapter mints a platform
   access token on demand and reuses it until it is within its renewal leeway of
   expiry, then mints again. A token minted without an expiry is renewed on every
   use. A rejected token is dropped so the next call mints a new one. This is what
   makes re-discovery possible after a gateway is reprovisioned.
4. **Redaction.** Exchange failures are scrubbed of the client secret before they
   leave the package; errors name a missing key, never a value.
5. **No Kubernetes RBAC in the platform namespace.** The platform API is reached
   over the network (Service `hypershell.example.com:8000` or a route) with a
   bearer token. The operator holds no permission in `hypershell`; its identity
   must be bound there by the platform team, which is an authorization concern,
   not a Kubernetes one. See `docs/cross-namespace-access.md`.
6. **Startup does not depend on it.** Discovery failures surface as
   `GatewayReachable=False`; the manager starts regardless and retries in the
   background with backoff.

7. **Endpoint normalisation.** The Gateway record's `route`/`route_address` is a
   URL (`grpcs://host:443`); `Gateway.Endpoint` is the `host:port` the SDK dials.
   Passing the URL through makes the gRPC layer append a second port.

8. **Prerequisites the adapter cannot grant.** The platform identity needs a
   `gateway:viewer` role binding, and the gateway service account needs
   membership of the gateway workspace. Both are platform-side bootstrap steps;
   see `shadow-results.md`.

## Implementation

- `github.com/openshift-online/hypershell/components/sdk-go` (REST client),
  pinned in `go.mod`.
- Auth: Keycloak service account in realm `hypershell`; client id/secret/issuer
  from Secret `joczbox-operator-oidc` in the project namespace.
- The client is constructed per call from the current token, so a renewal or a
  base-URL change needs no mutable client state.
