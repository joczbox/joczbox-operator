# Gateway write contract (`internal/gateway.Writer`)

The write surface is separate from the read-only `Gateway` interface and is
constructed only when `--enable-writes` is set. The read interface is unchanged.

## Interface

```go
type Writer interface {
    CreateSandbox(ctx context.Context, name string, spec CreateSpec) (Sandbox, error)
    DeleteSandbox(ctx context.Context, name string) error
    StopSandbox(ctx context.Context, name string) error
    StartSandbox(ctx context.Context, name string) error
    Expose(ctx context.Context, sandbox, service string, targetPort uint32) (Service, error)
    Unexpose(ctx context.Context, sandbox, service string) error
    Exec(ctx context.Context, sandbox string, command []string) (string, error)
}
```

`CreateSpec` carries the resolved image, command, restart policy, the structured
policy, environment values and ownership labels. It never carries a credential
type or a Secret reference: values are read by the caller and passed as
environment entries.

## Semantics

1. **Create is not idempotent by itself.** `AlreadyExists` is mapped to
   `ErrAlreadyExists`; the reconciler treats it as "a sandbox is present" and
   continues with adoption or collision handling. It never creates twice.
2. **Delete is idempotent and tolerant.** Uses `AllowMissing`; a timeout is
   retried (the gateway can complete the delete while the call times out —
   observed). The caller verifies absence with a read before releasing a
   finalizer.
3. **Expose is desired-state.** Repeating the same `(service, port, domain)`
   is a no-op; changing the port updates it. `Unexpose` uses `AllowMissing`.
4. **Stop/Start** map to the gateway's suspended/running modes. `Stop` retains
   storage; it is not a delete.
5. **Exec** runs one command in the sandbox with a bounded timeout and returns
   stdout; stderr and non-zero exits map to `ErrInvalid`/`ErrUnavailable` with
   the exit code in the message. Output is never logged verbatim when it may
   contain a credential.
6. **Errors** reuse the adapter taxonomy (`ErrNotFound`, `ErrUnauthenticated`,
   `ErrUnavailable`, `ErrInvalid`, `ErrAlreadyExists`, `ErrUnknown`), keeping the
   SDK cause in the chain.
7. **Timeouts**: 30 s per call, 60 s for delete and exec. No internal retry
   except delete; the reconciler requeues.
8. **No secrets**: the writer never reads a Secret and never logs an environment
   value; the caller passes values and owns redaction.

## Implementation notes

- `ai-openshell/sdk-go` v0.1.7: `Sandboxes().Create/Delete/Stop/Start`,
  `Services().Expose/Delete`, `Exec().Run`.
- Domain is always requested (`domain=true`); authorization mode is `strip`
  (verified: `bearer-passthrough` breaks the service's cookie auth).
- Labels: `app.kubernetes.io/managed-by=joczbox-operator`,
  `joczbox.kieley.io/workspace=<name>`.
- The write adapter is built by `internal/wiring` only when writes are enabled;
  the reconciler treats a nil writer as "writes disabled" and refuses the
  create/delete paths with `WritesDisabled`.
