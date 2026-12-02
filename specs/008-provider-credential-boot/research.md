# Research: provider credential at boot

**Spec**: [spec.md](./spec.md) — **Plan**: [plan.md](./plan.md)

## The boundary is already correct

Measured on `proof-rem` in scope `prod`:

| Check | Result |
|---|---|
| Bootstrap secret `ENMAAS_API_KEY` | 67 characters |
| Sandbox exec `ENMAAS_API_KEY` | 102 characters, scheme `openshell:` |
| Hash comparison | different |
| Sandbox value contains the real key | no |
| Main container environment | no `ENMAAS_API_KEY` |
| Gateway credential driver | Vault |
| Provider credential | `api_key`/`ENMAAS_API_KEY`, `stable_placeholder: true`, bearer, `authorization` |

The profile declares `api_key` with env var `ENMAAS_API_KEY`, `secret: true`,
`stable_placeholder: true`, and binds it to `api.enmaas.devshift.net:443`. The
gateway stores the real key in Vault and injects an opaque `openshell:` resolver
handle into the exec environment. The gateway swaps the handle at the provider
endpoint; the sandbox never sees the real key.

## The gap

The handle is injected into `openshell sandbox exec`, not into the app's main
process at container boot. The OpenCode service starts without
`ENMAAS_API_KEY`; its config uses `{env:ENMAAS_API_KEY}`, so hosted requests
send an empty key and fail with `401`/`policy_denied` depending on the endpoint
policy.

A manual restart of the service under `openshell sandbox exec` makes hosted
work, but it is not durable: any service/sandbox restart loses the environment
and invalidates the pairing session.

No provider-env file or supervisor API is exposed in the sandbox. The only
carrier today is the exec environment.

## The chosen fix

After the sandbox is Ready, the operator calls
`/bin/sh -lc <service restart>` through `writer.Exec`. That exec carries the
provider handle, so the restarted OpenCode service inherits it. The operator:

- does this before exposure/pairing, so the user pairs against the restarted
  service;
- keys delivery on the sandbox ID and sorted provider set, so it is one exec per
  sandbox/attachment;
- removes the stale pairing Secret after the restart;
- skips local and task workspaces (task runners already exec with the provider
  environment);
- reports the `ProviderEnv` condition and never blocks a read-only deployment.

The restart sequence is the entrypoint's proven sequence:
`opencode service set port`, `service stop`, `setsid opencode serve --service …`,
then wait for `server listening`.

## Why not the alternatives

- **Put the real key in the sandbox environment**: destroys the boundary.
- **Compute/guess the placeholder**: it is an opaque identity-bound handle; not
  derivable.
- **Wait for a provider-env file/API**: none is exposed by the runtime.
- **Start the whole entrypoint through exec**: changes PID 1, readiness and
  restart semantics; the service-only restart is narrower.
- **Upstream main-process injection**: the correct long-term fix; this
  increment works with the current gateway and image.

## Open contract

The restart command depends on the image's `opencode` service commands
(`service set port`, `service stop`, `serve --service`). The operator/image
versions are paired; a failed exec is visible as
`ProviderEnv=False/ProviderEnvDeliveryFailed`. The upstream ask remains:
inject provider environment into the sandbox main process so no restart is
needed.
