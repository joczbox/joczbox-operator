# Gateway adapter contract (`internal/gateway`)

The only package allowed to speak to the OpenShell gateway. In S0 it exposes
**read methods only**; write methods arrive with later increments under a
separate interface so the read-only guarantee is structural.

## Interface

```go
type Gateway interface {
    Status(ctx context.Context) (Status, error)
    GetSandbox(ctx context.Context, name string) (Sandbox, error)
    ListSandboxes(ctx context.Context) ([]Sandbox, error)
    ListServices(ctx context.Context, sandbox string) ([]Service, error)
    PolicyStatus(ctx context.Context, sandbox string) (PolicyStatus, error)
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
   `ErrInvalid`, `ErrUnknown`. Controllers map them to
   `ValidationError`/`TransientError`; no human-formatted parse.
2. **Timeouts**: every call carries a deadline (`Config.Timeout`, default 15 s);
   retries only on `ErrUnavailable`; never on auth failure after one refresh.
3. **Idempotency**: all calls are reads. `GetSandbox` returns `ErrNotFound`
   rather than an empty value.
4. **No secrets**: the adapter receives credentials from `internal/hypershell`
   and never logs them; error messages are scrubbed.
5. **Workspace scope**: the gateway workspace is fixed (`default`) in S0.

## Implementation

- `ai-openshell/sdk-go` pinned at **v0.1.7** (`Sandboxes()`, `Services()`,
  `Policy()`, `Health()`).
- Authentication: OIDC client credentials obtained from the hypershell
  service-account adapter; CA from the gateway TLS material; never
  `--gateway-insecure`.
- The SDK is never used directly by controllers; only this package imports it.
- A compile-time assertion ensures the interface has no write method in S0.
