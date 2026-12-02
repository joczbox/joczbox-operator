# Requirements checklist: exposure and web access

## Scope and completeness

- [x] Every requirement names an observable behaviour
- [x] Every success criterion is measurable without reading the code
- [x] Five stories, each independently testable
- [x] Edge cases enumerated (wrong parent, pending status, removed service,
      duplicate names, long host label, legacy objects, 4096, terminal over the
      route)
- [x] Non-goals recorded (ingress WebSocket, outbound WebSocket, relay, 4096,
      terminal over the route)

## Truthfulness and observability

- [x] `Exposed=True` is defined by route acceptance, not by a successful write
- [x] A route accepted by another parent cannot count
- [x] The status URL is the browser URL and contains no internal `:8080`
- [x] The failing service and Gateway reference are named in the condition
- [x] No secret, token or pairing value reaches status, events or logs

## Compatibility

- [x] `spec.exposure.services[]` is additive; an empty list is the old shape
- [x] `port`/`serviceName` remain as deprecated sugar
- [x] The CRD gate is additive against `v0.3.0-rc.0`
- [x] The flag rename is documented, and an unset Gateway fails closed
- [x] The scope-qualified hostname was already announced in 0.3.0

## Isolation

- [x] Object names include scope, sandbox and service
- [x] Two installations can share workspace and service names
- [x] Deleting one workspace cannot remove another's route, policy or service
- [x] Legacy objects are removed by a label-checked runbook step, not
      automatically
- [x] The manager cache stays installation-scoped; route status uses an uncached
      reader

## Web access

- [x] OpenCode web is `svc:15000`; 4096 is documented as not exposed
- [x] Zellij is opt-in; the page is exposed, the terminal is forward-only
- [x] The forward command and token retrieval are in the runbook
- [x] The route does not claim WebSocket support

## Deferred items

- [x] The upstream ingress-WebSocket ask is not a requirement, task or success
      criterion
- [x] The optional outbound-WebSocket task is not a requirement, task or success
      criterion
- [x] The relay is explicitly outside 007
- [x] The egress-proxy information is recorded as egress, not as the ingress fix

## Operational readiness

- [x] Route Gateway, namespace and section are configurable
- [x] Public scheme and port are configurable
- [x] Removed services and previous scope/namespace are cleaned
- [x] The two-scope live proof and deletion isolation are in the quickstart
