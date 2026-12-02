# Feature Specification: Truthful, collision-free, multi-service exposure with derived public URLs

**Feature Branch**: `007-exposure-web-access`

**Created**: 2026-12-02

**Status**: Delivered in `v0.4.0-rc.0` (live-verified 2026-12-02; zellij terminal via local forward). Local L7/pairing follow-up fixes are in `v0.5.0-rc.0`.

**Input**: User description: "Give each installation a truthful exposure path: attach routes to the configured Gateway, qualify exposure objects by scope and service, publish the URL a browser actually opens, and let a workspace declare the services it exposes. OpenCode web is served through the route; the zellij terminal is reached by a documented local port-forward until ingress WebSocket is supported upstream."

## User Scenarios & Testing *(mandatory)*

### User Story 1 - A route that is attached, and `Exposed` that is true only when served (Priority: P1)

An operator configures the Gateway that owns the exposure listener. Every
workspace route attaches to that Gateway, and `Exposed=True` appears only when
the Gateway controller has accepted the route and resolved its backend. A wrong
reference is a condition naming the Gateway — never a silent `True` over a
surface that returns `404`.

**Why this priority**: This is the correction of the release-blocking defect.
`v0.3.0-rc.0` reported `Exposed=True/ExposureReady` on both installations while
every request to the published host returned `404`, because the route named the
listener (`grpc`) instead of the Gateway (`openshell-grpc-gateway`) and nothing
verified acceptance.

**Independent Test**: Set a deliberately wrong Gateway name; the workspace must
report `Exposed=False` with a reason naming it and write no placeholder route.
Set the real Gateway name; the route must become `Accepted=True`, the host must
return `200`, and `Exposed` must become `True`.

**Acceptance Scenarios**:

1. **Given** a configured, existing Gateway, **When** a service workspace is
   reconciled, **Then** its `HTTPRoute` names that Gateway and its listener
   section, and `Exposed=True` only after `Accepted=True` and
   `ResolvedRefs=True`.
2. **Given** a Gateway name that does not exist, **When** the workspace is
   reconciled, **Then** `Exposed=False/RouteNotAccepted` (or
   `RouteNotConfigured` when the name is unset) names the reference, the sandbox
   keeps running, and no request is reported as served.
3. **Given** a route that is applied but has no status yet, **When** the
   operator reads it, **Then** `Exposed=False/RoutePending` and the reconcile
   retries shortly rather than declaring success.

---

### User Story 2 - Two installations, one gateway, no shared exposure objects (Priority: P1)

Two installations on one gateway declare workspaces with the same name and the
same service names. Each installation owns distinct exposure objects and
hostnames. Neither can overwrite the other's route, and deleting one leaves the
other serving.

**Why this priority**: The scope work isolated sandboxes, providers and Jobs,
but not exposure. `v0.3.0-rc.0` wrote one `HTTPRoute <sandbox>-services` into the
shared gateway namespace; the two operators alternated its hostname
`dev--…` → `prod--…` every resync while both reported `Exposed=True`.

**Independent Test**: Apply the same workspace name with `svc` and `zellij` in
two scopes. Assert four distinct routes and four distinct policies, with hosts
that carry each scope. Delete one workspace; the other's objects and URLs remain
and still serve.

**Acceptance Scenarios**:

1. **Given** two scopes and the same workspace/service names, **When** both
   reconcile, **Then** the objects are
   `<scope>--<sandbox>--<service>` and
   `<scope>--<sandbox>--<service>-streaming`, and no object name is shared.
2. **Given** both installations, **When** one reconciles, **Then** it never
   changes the other's hostname or labels.
3. **Given** a workspace in scope A, **When** it is deleted, **Then** only A's
   routes, policies and gateway services are removed; scope B keeps serving.
4. **Given** a pre-007 installation with `<sandbox>-services`, **When** the
   operator upgrades, **Then** the runbook's labelled cleanup removes the legacy
   object, and the operator does not delete it automatically across
   installations.

---

### User Story 3 - Status publishes the URL the browser opens (Priority: P1)

A workspace's status reports the URL a user can open: the route hostname over
HTTPS, with the public port omitted when it is 443. The platform's internal
`:8080` never appears. The pairing link and the condition message use the same
value.

**Why this priority**: `v0.3.0-rc.0` reported
`https://…--svc…:8080/`; the edge serves `443` and `8080` is closed. A user
following status got connection refused even after the route was corrected.

**Independent Test**: Reconcile a service; open `status.exposedServices[].url`
in a browser and receive `200`. Assert no `:8080`, and that the pairing link
uses the same origin. Repeat with a configured non-standard public port.

**Acceptance Scenarios**:

1. **Given** the default public configuration, **Then** status reports
   `https://<scope>--<sandbox>--<service>.<baseDomain>/` with no port.
2. **Given** `--gateway-public-port=8443`, **Then** status reports
   `https://…:8443/` and the URL is openable.
3. **Given** any exposure, **Then** `PairURL`, the pairing-link rewrite and the
   `Exposed` message all use the derived URL, the platform's service URL is
   never copied into status, and `OPENCODE_WEB_ORIGIN` never names a host the
   operator does not expose.

---

### User Story 4 - A workspace declares several services (Priority: P1)

A workspace declares the HTTP surfaces it publishes. The OpenCode browser app is
`svc:15000`; the zellij page is `zellij:8082`. Each service gets its own route,
streaming policy and status entry, and `Exposed=True` requires every declared
service to be attached.

**Why this priority**: One service per workspace cannot satisfy the web
requirement. The sandbox runs multiple loopback surfaces, and publishing them
one at a time by rewriting the spec is unsafe and racy.

**Independent Test**: Declare `svc` and `zellij`; assert two routes, two
policies, two URLs, both pages return `200`, an authenticated OpenCode write
succeeds, and the zellij login page accepts the token. Remove `zellij` from the
spec; its route, policy and gateway service are withdrawn while `svc` keeps
serving.

**Acceptance Scenarios**:

1. **Given** `services: [{name: svc, port: 15000}, {name: zellij, port: 8082}]`,
   **Then** both hosts serve their pages and both appear in status.
2. **Given** one service's route is not accepted, **Then** `Exposed=False` names
   that service and reason, while the accepted service keeps serving.
3. **Given** a service removed from the spec, **Then** it is withdrawn through
   the gateway and its objects are deleted; `status.exposedServices` loses it.
4. **Given** a spec with no `services`, **Then** the default is one `svc` at
   `spec.exposure.port` (15000), preserving the pre-007 single-service shape.
5. **Given** a request for the OpenCode web client on 4096, **Then** it is not
   exposed; the supported browser surface is `svc:15000`.

---

### User Story 5 - The zellij terminal is reached by a documented local forward (Priority: P2)

The zellij page is publishable, but the terminal's WebSocket upgrade is not
carried by the OpenShell gateway's service path. The runbook documents the
supported `openshell forward service` command and token retrieval; the operator
does not claim a terminal over the route.

**Why this priority**: A local forward is the accepted fallback. It keeps the
terminal usable without a relay, and it prevents the operator from publishing a
surface whose core function does not work.

**Independent Test**: Run the documented forward; the page returns `200` and an
upgrade request reaches zellij (`401` unauthenticated, `101` with a valid
session), while the route's own status does not claim WebSocket support.

**Acceptance Scenarios**:

1. **Given** a workspace that declares `zellij`, **Then** the route serves the
   page and status reports its URL; the runbook states the terminal is reached
   by forward.
2. **Given** the runbook command, **Then** `openshell forward service <sandbox>
   --target-port 8082 --local <port>` reaches zellij over the gateway's gRPC
   stream, and the token is read from the sandbox (never from status).
3. **Given** a user attempts the terminal through the route, **Then** the
   documentation says it is not supported in this increment and points to the
   forward.

---

### Edge Cases

- A route is accepted by a **different** Gateway than the configured one; it
  must not count toward `Exposed`.
- The Gateway controller is running but has not yet written status; the
  condition is `RoutePending`, not `True` and not a terminal failure.
- `ResolvedRefs=False` (missing backend/SectionName) is distinct from
  `Accepted=False`.
- Two services share a name; a service name is not a DNS label; the composed
  host label exceeds 63 characters; more services than the configured maximum.
- `spec.exposure.baseDomain` is empty and no `--gateway-base-domain` is set.
- A service is removed from the spec while its route is still accepted.
- The gateway namespace or the OpenShell scope changes (scope is permanent;
  previous-namespace cleanup is supported, previous-scope cleanup is
  documented).
- A legacy `<sandbox>-services`/`<sandbox>-streaming` object exists from
  `v0.3.0-rc.0`, possibly shared by two installations.
- The installation uses the gateway `default` scope; the URL still carries the
  scope.
- A non-standard public scheme/port (laboratory edge).
- No services are declared.
- A caller requests `4096` or the zellij terminal through the route.

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001**: The operator MUST attach routes to a configured Gateway **name**,
  Gateway **namespace**, and listener **section** (`--route-gateway`,
  `--route-gateway-namespace`, `--route-section`). The Gateway name MUST NOT be
  taken from the listener name. `--gateway-listener` is retired; if accepted for
  compatibility it aliases the **section** only, with a warning. Writes enabled
  without a Gateway name MUST fail closed (`Exposed=False/RouteNotConfigured`),
  never write a placeholder route.
- **FR-002**: Exposure objects MUST be named `<scope>--<sandbox>--<service>`
  (`HTTPRoute`) and `<scope>--<sandbox>--<service>-streaming`
  (`BackendTrafficPolicy`). Both MUST carry
  `joczbox.kieley.io/openshell-workspace: <scope>` in addition to the existing
  workspace/sandbox/part-of/managed-by labels. The hostname MUST remain
  `<scope>--<sandbox>--<service>.<baseDomain>`.
- **FR-003**: Two installations that declare the same workspace and service
  names MUST produce distinct objects and hosts. A reconcile in one installation
  MUST NOT modify another's objects. Deleting one workspace MUST remove only its
  route, policy and gateway service.
- **FR-004**: `Exposed` MUST be `True` only when **every** declared service's
  route reports `Accepted=True` and `ResolvedRefs=True` for the configured
  parent. The operator MUST read the route status through an uncached reader
  (the manager cache is namespace-scoped). Reasons MUST distinguish
  `RouteNotConfigured`, `RoutePending`, `RouteNotAccepted`, and
  `RouteBackendUnresolved`; a route accepted by another parent MUST NOT count.
- **FR-005**: The public URL MUST be derived from the route host and a
  configured scheme/port (`--gateway-public-scheme` default `https`,
  `--gateway-public-port` default `443`, omitted when 443). The same value MUST
  be used for `PairURL`, the pairing-link rewrite, the `Exposed` condition
  message, and `status.exposedServices[].url`. The platform service URL MUST NOT
  be copied into status; it may be logged for diagnostics.
  `OPENCODE_WEB_ORIGIN` MUST NOT name an unexposed host: in the supported
  topology (4096 is not exposed) it is omitted or set to the app origin, and it
  never creates a new public host.
- **FR-006**: `spec.exposure.services[]` MUST be added additively. Each entry
  has `name`, `port`, optional `origin`, optional `authorizationMode`, and
  `streaming` (default true). An empty list MUST preserve the pre-007 behaviour:
  one `svc` at `spec.exposure.port` (default 15000). `port`/`serviceName` remain
  as deprecated sugar. Validation MUST enforce DNS labels, unique names, a
  bounded count, valid ports, and a composed host label of at most 63
  characters.
- **FR-007**: Each declared service MUST get its own `HTTPRoute` and
  `BackendTrafficPolicy`, with the Origin rewrite defaulting to
  `http://127.0.0.1:<targetPort>` (required by OpenCode's state-changing
  requests), the existing streaming timeouts, and `strip` as the default
  authorization mode.
- **FR-008**: `status.exposedServices` MUST report each declared service with
  its name, sandbox target port and derived public URL. A service removed from
  the spec MUST be withdrawn through the gateway and removed from status. No
  credential, pairing value or token may appear in status.
- **FR-009**: Cleanup MUST cover the previous gateway namespace, the previous
  OpenShell scope, and services removed from the spec. Legacy
  `<sandbox>-services`/`<sandbox>-streaming` objects from `v0.3.0-rc.0` MUST be
  removed by a documented, label-checked runbook step; the operator MUST NOT
  auto-delete them, because two installations may share the same workspace name.
- **FR-010**: The OpenCode web client on 4096 MUST NOT be exposed. The supported
  OpenCode browser surface is `svc:15000`; the image's SameSite-cookie behaviour
  makes the 4096 client unable to pair through the gateway. This MUST be
  documented.
- **FR-011**: Zellij exposure MUST be opt-in through `services[]`. The operator
  MUST publish the page, MUST NOT claim or route the terminal WebSocket, and
  MUST document `openshell forward service` plus token retrieval as the
  terminal's supported path in this increment.
- **FR-012**: This increment MUST NOT change the platform's WebSocket
  configuration, proxy settings, sandbox egress policy or `enable_websocket_tunnel`,
  and MUST NOT implement a relay. The upstream ingress-WebSocket ask and the
  optional outbound-WebSocket task are outside this increment and are listed in
  Out of Scope and Deferred.
- **FR-013**: The runbook, installation overlays, `hack/apply-site-args.sh`,
  `docs/write-mode.md`, the README flag table, the exposure contract and the
  release notes MUST be updated for the new flags, names, URL derivation,
  multi-service spec, legacy cleanup and the zellij forward.
- **FR-014**: The operator MUST NOT create cluster-scoped objects, a Gateway, a
  listener, a certificate or a `BackendTLSPolicy`. It MUST keep the manager
  cache scoped to the installation namespace, use the existing route Role
  (`get,list,watch` for status; create/update/patch/delete for the objects), and
  take no new permission.

### Key Entities

- **ExposureService**: a declared HTTP surface (`name`, `port`, `origin`,
  `authorizationMode`, `streaming`).
- **PublicEndpoint**: the derived address (`scope`, `sandbox`, `service`,
  `host`, `url`, public scheme/port).
- **ExposureObject**: the `HTTPRoute`/`BackendTrafficPolicy` pair for one
  service, with its scope-qualified name and labels.
- **ExposedCondition**: the workspace condition, its reason and the
  per-service acceptance state.
- **LegacyExposure**: a pre-007 `<sandbox>-services`/`<sandbox>-streaming`
  object, removed by the runbook.
- **DeferredItem**: the upstream ingress-WebSocket ask and the optional
  outbound-WebSocket task, explicitly outside this increment.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: With two installations on one gateway, the same workspace name and
  the same `svc`+`zellij` services produce **four** distinct routes and **four**
  distinct policies; both OpenCode URLs and both zellij pages return `200`
  simultaneously, with no hostname oscillation.
- **SC-002**: A wrong or unset Gateway reference produces `Exposed=False` with a
  reason naming it; no workspace reports `Exposed=True` while its edge returns
  `404`.
- **SC-003**: Every `status.exposedServices[].url` opens the same page a browser
  uses and contains no internal `:8080`; the pairing link uses the same origin;
  a non-standard public port is honoured.
- **SC-004**: Deleting one of two same-named workspaces removes only that
  installation's routes, policies and services; the other continues to serve
  before and after.
- **SC-005**: Pre-007 single-service specs keep working after upgrade, with the
  already-announced scoped hostname; the CRD change is additive against
  `v0.3.0-rc.0`.
- **SC-006**: The documented zellij forward returns `200` for the page and
  reaches zellij on the WebSocket upgrade (`401` unauthenticated, `101` with a
  session); the route does not claim WebSocket support.
- **SC-007**: Condition transitions are observable in order
  (`RoutePending`/`RouteNotAccepted` → `ExposureReady`), and a removed service
  disappears from both the gateway and status.

## Assumptions

- The platform Gateway is `openshell-grpc-gateway` in `openshift-ingress`,
  listener section `grpc`, but all three are configurable per installation.
- The edge terminates TLS on 443 with a wildcard certificate covering
  `*.gw.okd.kieley.io`; the OpenShell gateway binds `:8080` internally, which is
  why the platform's service URL carries `:8080`.
- The running platform is Envoy 1.37.3, Envoy Gateway 1.7.4 and OpenShell
  gateway `v0.1.10-rhaiv.3`; ingress WebSocket upgrades on the loopback service
  path are not supported by that gateway (proven), while
  `openshell forward service` over gRPC works.
- The image serves OpenCode on 15000 and zellij web on 8082; the zellij token is
  sandbox-local (`/sandbox/zellij-web-token.txt`, `tokens.env`).
- The gateway Service's `BackendTLSPolicy` is platform-managed; the operator
  neither creates nor modifies it.
- A scope name is permanent. Changing the installation's scope is unsupported;
  the runbook documents the cleanup of the previous scope's objects.
- The operator's route Role already grants `get,list,watch` on `httproutes` and
  `backendtrafficpolicies` in the gateway namespace.

## Out of Scope and Deferred

These items are explicitly **not** requirements, tasks or success criteria of
spec 007. They are recorded for potential manual execution after 007 is
implemented.

- **Upstream ask — ingress WebSocket.** Ask the OpenShell gateway maintainers
  whether loopback service exposure supports RFC 6455 upgrades, and if not, what
  the supported ingress path for a browser terminal is. Evidence: loopback
  `/ws/terminal` returns `101`; through the route it returns
  `502 upstream_reset_before_response_started{protocol_error}`; the gateway logs
  no request; both backend ports (`8090` http, `8080` grpc) behave the same; and
  `enable_websocket_tunnel=true` does not change the result (Envoy 1.37.3).
- **Optional task — sandbox-originated WebSocket.** If a workload needs an
  outbound WebSocket, document and implement proxy-aware clients and
  `protocol: websocket` egress policy. This is an **egress** concern: the
  browser terminal is **ingress**, so the proxy information does not apply to
  it. The proxy variables were absent in the live sandbox, so verify before
  relying on them. Message limits to document: 4 MiB text, 4,096 fragments,
  2-minute assembly, close codes 1009/1008.
- **Relay.** A browser-facing relay that terminates WebSocket and connects to
  the sandbox through the gateway's exec/stream API is a separate, larger
  increment. It is not part of 007.
- **OpenCode web client 4096.** Not exposed; it cannot pair through the gateway
  because of the SameSite cookie across hostnames.
- **Zellij terminal over the route.** Not supported in this increment; the
  local forward is the documented path.
