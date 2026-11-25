# Gateway adapter contract (`internal/gateway`)

The only package allowed to speak to the OpenShell gateway. In S0 it exposes
**read methods only**; write methods arrive with later increments under a
separate interface, so the read-only guarantee is structural and asserted by a
reflection test.

## Interface

```go
type Gateway interface {
    Status(ctx context.Context) (Status, error)
    GetSandbox(ctx context.Context, name string) (Sandbox, error)
    ListSandboxes(ctx context.Context) ([]Sandbox, error)
    ListServices(ctx context.Context, sandbox string) ([]Service, error)
    PolicyStatus(ctx context.Context, sandbox string) (PolicyStatus, error)
}

// Retargeter is separate on purpose: changing the endpoint is not a gateway
// write, and keeping it off Gateway keeps the read surface minimal.
type Retargeter interface {
    Retarget(endpoint string) error
}
```

## Types

| Type | Fields |
|---|---|
| `Status` | `Version string`, `Reachable bool`, `AuthMode string` |
| `Sandbox` | `Name`, `Phase`, `Conditions []Condition`, `PolicyVersion uint32`, `Labels map[string]string` |
| `Service` | `Name`, `TargetPort uint32`, `URL string`, `AuthorizationMode string` |
| `PolicyStatus` | `Version uint32`, `Hash string`, `Loaded bool` |

## Semantics

1. **Errors are typed**: `ErrNotFound`, `ErrUnauthenticated`, `ErrUnavailable`,
   `ErrInvalid`, `ErrUnknown`. Controllers map them to conditions; no
   human-formatted parse. Every SDK error code has a pinned classification, and
   the SDK cause stays in the chain so a condition can explain itself (dial, TLS,
   audience) without leaking a credential.
2. **Timeouts**: every call carries a deadline (`Config.Timeout`, default 15 s).
   `Status` proves reachability by listing sandboxes — a read the operator's
   `openshell-user` role actually grants. `Health().GetGatewayInfo` requires
   `openshell-admin` and is not used; the version comes from the platform record.
3. **No retry inside the adapter.** A failed read returns immediately; the
   controller records the condition and requeues (60 s for unavailability, 30 s
   for a rejected credential). Retrying here would multiply API calls without
   improving the reported state.
4. **Credential renewal.** The adapter authenticates with an OIDC
   client-credentials provider that caches the token, renews it within a 30 s
   leeway of expiry, and drops it when the server rejects a token that still
   looks valid. A token without an expiry is renewed on every use. This is the
   "renewable, memory-only" credential the specification requires; the secret
   never leaves the process.
5. **Retargeting.** `Retarget` rebuilds the client for a new endpoint and is a
   no-op when the endpoint is unchanged. The controller calls it when re-discovery
   reports a different `Namespace`/`Endpoint` (gateway reprovisioning), so no
   restart is needed.
6. **Idempotency**: all calls are reads. `GetSandbox` returns `ErrNotFound`
   rather than an empty value.
7. **No secrets**: credentials are held in memory; errors are scrubbed; the
   adapter never logs them.
8. **Workspace scope**: the gateway workspace is fixed (`default`) in S0.
9. **Transport**: the endpoint is the platform's route (HTTPS) and TLS is
   verified against the system roots. There is no CA override and no
   `--gateway-insecure` in S0; an in-cluster Service endpoint would need a CA
   field and is not implemented.

## Implementation

- `ai-openshell/sdk-go` pinned at **v0.1.7** (`Sandboxes()`, `Services()`,
  `Policy()`, `Health()`).
- Authentication: `internal/token` client-credentials source, adapted to the
  SDK's `AuthProvider` by `gateway.Auth`.
- The SDK is never used directly by controllers; only this package imports it.
