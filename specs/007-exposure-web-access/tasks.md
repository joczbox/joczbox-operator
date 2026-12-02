# Tasks: exposure and web access

`[P]` marks tasks that touch different files and can run in parallel.

## Phase 1: Setup

- [x] T001 Add `--route-gateway`, `--route-gateway-namespace`, `--route-section`, `--gateway-public-scheme` and `--gateway-public-port` to `cmd/main.go`; retire `--gateway-listener` (alias the section only, with a warning)
- [x] T002 [P] Unit test for the flags: defaults, environment forms, and the fail-closed case when writes are enabled without a Gateway name
- [x] T003 Thread the route and public-URL configuration through `internal/wiring` into the reconciler

## Phase 2: Foundational

- [x] T004 Build `parentRefs` from the configured Gateway name, namespace and section; never derive the name from the listener
- [x] T005 [P] Unit test: the route names `openshell-grpc-gateway` with `sectionName: grpc`, and a wrong/unset name is `RouteNotConfigured`
- [x] T006 Add an uncached route reader (`mgr.GetAPIReader()`) to the exposure path; the manager cache remains installation-scoped
- [x] T007 [P] Unit test for the reader: route in the gateway namespace, missing status, accepted, wrong parent, unresolved backend

## Phase 3: User Story 1 — a route that is attached, and truthful `Exposed` (P1)

- [x] T008 [US1] Derive `Exposed` from `Accepted` and `ResolvedRefs` for the configured parent; reasons `RoutePending`, `RouteNotAccepted`, `RouteBackendUnresolved`; requeue shortly while pending
- [x] T009 [P] [US1] Tests for every reason and the transition to `ExposureReady`
- [x] T010 [US1] Live probe: `--route-gateway=no-such-gateway` reported `Exposed=False/RouteNotAccepted` naming it; restoring the real Gateway returned `ExposureReady`

## Phase 4: User Story 2 — scope- and service-qualified objects (P1)

- [x] T011 [US2] Name routes `<scope>--<sandbox>--<service>` and policies `<scope>--<sandbox>--<service>-streaming`; add the scope label to both
- [x] T012 [P] [US2] Unit test for names, labels and hosts, including the `default` scope
- [x] T013 [US2] Compute `routeRefs` from the declared services; clean the previous gateway namespace **and** the previous OpenShell scope; withdraw/delete removed services
- [x] T014 [P] [US2] Tests: removed service, previous namespace, previous scope, and no deletion of a foreign object
- [x] T015 [US2] Runbook: label-checked legacy `<sandbox>-services`/`<sandbox>-streaming` cleanup; never automatic
- [x] T016 [US2] Live proof: two scopes, the same workspace and service names, four distinct objects, no hostname oscillation; delete one, the other still serves

## Phase 5: User Story 3 — the public URL (P1)

- [x] T017 [US3] Add `publicURL(host)` using the public scheme/port (omit 443) and use it for `PairURL`, the pairing-link rewrite, the `Exposed` message and `status.exposedServices[].url`; do not emit a `WebOrigin` for an unexposed host
- [x] T018 [P] [US3] Unit test: default 443, a non-standard port, no `:8080`, and the platform URL is not copied
- [x] T019 [US3] Live probe: the status URL opens the app, and the pairing link uses the same origin

## Phase 6: User Story 4 — a workspace declares several services (P1)

- [x] T020 [US4] Add `spec.exposure.services[]` (name, port, origin, authorizationMode, streaming) additively; default to one `svc` at `exposure.port`; regenerate the CRD
- [x] T021 [P] [US4] Validation tests: DNS labels, unique names, count, ports, 63-character host label, empty list default
- [x] T022 [US4] Apply one `HTTPRoute` and one `BackendTrafficPolicy` per service; per-service Origin rewrite and streaming timeouts
- [x] T023 [P] [US4] Unit test for two services: objects, targets, filters and policies
- [x] T024 [US4] Report each service in `status.exposedServices` (target port and derived URL); remove a withdrawn service
- [x] T025 [P] [US4] Tests: per-service status, one failing service leaves `Exposed=False` naming it
- [x] T026 [US4] Document that OpenCode 4096 is not exposed (SameSite); `svc:15000` is the browser app

## Phase 7: User Story 5 — the zellij terminal by local forward (P2)

- [x] T027 [US5] Runbook: zellij is opt-in; `openshell forward service <sandbox> --target-port 8082 --local <port>`; token retrieval from the sandbox; no route WebSocket claim
- [x] T028 [P] [US5] Quickstart/live check: page `200`; forward reaches zellij (`401` unauthenticated, `101` with a session); the route does not claim WS

## Phase 8: Polish and release

- [x] T029 Update `hack/apply-site-args.sh`, `config/install/{dev,prod}`, `docs/write-mode.md` and the README flag table for the new flags, services and URL derivation
- [x] T030 Point the 002 exposure contract at the 007 contract; update the image docs for the zellij forward/token and the 4096 caveat
- [x] T031 Full gates: `make generate manifests && make test && make test-race && make lint`, `hack/coverage.sh`, `hack/crd-compat.sh v0.3.0-rc.0`, `releases/test/apply-release-test.sh`, image `hack/test.sh`
- [x] T032 Live two-scope proof (2026-12-02): four routes/policies; OpenCode `200` and an authenticated POST (`400` with the pairing token, `401` without) in both; zellij pages `200` and token login `200`; status URLs open and carry no `:8080`; deleting a same-named temp workspace left the other serving
- [x] T033 Release note and version: `CHANGELOG.md` 0.4.0-rc.0 records the route flags, scoped objects, additive services, derived URLs, legacy cleanup, zellij forward and the 4096 caveat; `releases/0.4.0-rc.0.yaml` pins the verified digests

## Dependencies

- T001 blocks T004 and T029.
- T004/T006 block T008.
- T011/T013 depend on the service set (T020) for the full multi-service path; the single-service naming can land first.
- T017 depends on the target host and the service set (T003/T011).
- T016 and T032 need both installations and both scopes.
- T028 needs the running sandbox with zellij; it does not depend on the operator changes.
- T031 is last before the release note.

## Parallel example

```text
# After T001:
T002 flags test | T005 parent test | T007 reader test

# After T020:
T021 validation tests | T023 multi-service object test | T025 status test
```

## Post-007 manual backlog (not part of this spec)

These are recorded for manual execution after 007. They are **not** tasks,
requirements or success criteria, and they do not gate the release.

- **Upstream ask** — ingress WebSocket for loopback service exposure. Evidence:
  loopback `101`; route `502 upstream_reset_before_response_started{protocol_error}`;
  no gateway request log; both backend ports; `enable_websocket_tunnel=true` no
  change; Envoy 1.37.3 / Envoy Gateway 1.7.4 / OpenShell `v0.1.10-rhaiv.3`.
- **Optional task** — outbound WebSocket for sandbox workloads: proxy-aware
  clients, `protocol: websocket` egress policy, enforcement and the 4 MiB /
  4,096-fragment / 2-minute limits. Confirm the proxy variables exist first
  (absent in the live sandbox). This is egress; it does not fix the ingress
  terminal.
