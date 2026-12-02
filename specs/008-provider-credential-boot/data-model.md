# Data model: provider credential at boot

**Spec**: [spec.md](./spec.md) — **Research**: [research.md](./research.md)

## Status — additive

```yaml
status:
  sandboxID: 06514fd2-9ccc-42b5-bc89-f758919bb7d8
  providerEnvDeliveredFor: 06514fd2-9ccc-42b5-bc89-f758919bb7d8|remote-rh-enmaas
  conditions:
    - type: ProviderEnv
      status: "True"
      reason: ProviderEnvDelivered
```

| Field | Meaning |
|---|---|
| `sandboxID` | The gateway identity of the observed sandbox. |
| `providerEnvDeliveredFor` | `<sandbox ID>\|<sorted providers>` for which the service was started with the provider environment. |

The key includes the provider set so a changed attachment re-delivers; the ID
means a recreated sandbox re-delivers even when the name is unchanged.

## Condition

| Type | Status | Reason | Meaning |
|---|---|---|---|
| `ProviderEnv` | True | `ProviderEnvDelivered` | Service started with the provider handle |
| `ProviderEnv` | True | `ProviderEnvNotRequired` | Local or task workspace |
| `ProviderEnv` | False | `ProviderEnvPending` | Sandbox not ready / identity not available |
| `ProviderEnv` | False | `ProviderEnvDeliveryFailed` | Exec or service start failed; retry |
| `ProviderEnv` | False | `WritesDisabled` | Read-only deployment; not attempted, not blocking |

No real credential is stored in status. The `openshell:` handle is not written
to status, events, logs or fixtures.

## Delivery key

```
providerEnvKey = firstNonEmpty(sandbox.ID, sandbox.Name) + "|" + join(sorted(providers), ",")
```

## Pairing reset

After a successful restart the operator deletes
`joczbox-pairing-<workspace>` in the workspace namespace. The exposure path then
mints a fresh single-use link for the restarted service. The old session/link is
invalid because the service process was replaced.
