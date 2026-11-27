# Implementation Plan: Create and expose a workspace

**Branch**: `002-workspace-create-expose` | **Date**: 2026-11-25 | **Spec**: [spec.md](./spec.md)

**Input**: Feature specification from `/specs/002-workspace-create-expose/spec.md`
and the plan brief
`<workspace>/.opencode/plans/plan-0002-workspace-create-expose.md`.

## Summary

Make the operator create a workspace instead of only observing one. A
`Workspace` without a sandbox pin produces a sandbox named after the resource,
with the resolved image, the declared policy profile and the referenced
credentials; a declared exposure produces the gateway service plus the public
route in the gateway namespace; deletion is gated on an explicit confirmation.
The read-only surface from S0 is unchanged — the new writes live behind a
separate interface enabled by `--enable-writes`.

The design follows what the live cluster was measured to accept on 2026-11-25:
sandbox create/stop/start/delete and service expose/delete with the operator's
`openshell-user` identity; policy passed at create; the gateway returns the
service hostname but the HTTPRoute and BackendTrafficPolicy must be written by
the operator; a first delete can time out while completing; there are no
templates and no per-sandbox storage field.

## Technical Context

**Language/Version**: Go 1.26

**Primary Dependencies**: `sigs.k8s.io/controller-runtime` v0.25.0, `k8s.io/*`
v0.37.0, `github.com/ai-openshell/sdk-go` v0.1.7, `github.com/openshift-online/hypershell/components/sdk-go`,
`sigs.k8s.io/yaml` (policy profile), ginkgo/gomega.

**Storage**: Kubernetes API only, plus the existing credential Secret in
`joczbox`. Sandbox storage is the gateway's 2 Gi default; no operator-owned
volume.

**Testing**: envtest for the resource/status/finalizer behaviour; table-driven
unit tests for name resolution, policy mapping, credential generation and
redaction; a recording client to assert the exact write set; a live end-to-end
run that creates a second workspace and deletes it.

**Target Platform**: OKD single node, namespace `joczbox`, gateway namespace
`openshell-<id>` (dynamic), sandbox namespace `openshell-<id>-default`.

**Project Type**: Kubernetes operator (CRD + controller) with a write interface.

**Performance Goals**: reconcile p95 < 1 s excluding remote calls; create to
`Ready` bounded by the gateway (≈25 s measured for a warm image); no hot
requeues; 60 s resync.

**Constraints**: writes only behind `--enable-writes`; least-privilege
namespaced RBAC (own namespace, image namespace, gateway namespace routes); no
ClusterRole; no secret values in status/events/logs/fixtures; deletion requires
confirmation; never delete PVCs or the Sandbox CR directly.

**Scale/Scope**: tens of workspaces on one gateway; one OpenShell workspace
(`default`); one controller replica.

## Constitution Check

*GATE: Must pass before Phase 0 research. Re-check after Phase 1 design.*

| Principle | Gate | Status |
|---|---|---|
| I. Autonomous Collaboration | The operator communicates through the `Workspace` resource, status and conditions; no synchronous dependency on the relay or later increments | PASS |
| II. Composability First | The write path is a separate interface behind a flag; S0's read-only behaviour is untouched and independently usable | PASS |
| III. Observable Quality | Create/expose/delete outcomes are conditions with reasons; status reports the sandbox, image digest, endpoint and policy version; metrics extended with write outcomes | PASS |
| IV. Testability | Gateway writes sit behind an interface with a fake; envtest covers create/adopt/delete; the policy mapping and credential generation are unit-tested; one live end-to-end run | PASS |
| V. Security by Default | Writes are opt-in and least privilege; deletion is confirmation-gated; secrets are generated once and never rendered; route ownership is scoped to the gateway namespace; no ClusterRole | PASS |

No violations.

## Project Structure

### Documentation (this feature)

```text
specs/002-workspace-create-expose/
├── plan.md              # this file
├── research.md          # measured facts and decisions
├── data-model.md        # CRD/status/annotation/finalizer changes
├── quickstart.md        # create a second workspace end to end
├── contracts/
│   ├── gateway-write.md # write interface and semantics
│   ├── exposure-k8s.md  # route/streaming objects and ownership
│   └── credentials.md   # secrets, generation and image pull
├── spec.md
└── tasks.md
```

### Source Code (repository root)

```text
cmd/
├── main.go                    # --enable-writes, base domain, defaults
└── verify.go                  # unchanged
api/v1alpha1/
└── workspace_types.go         # exposure.baseDomain, policyProfile, image, Exposed
internal/
├── controller/
│   ├── workspace_controller.go   # reconcile: adopt | create | delete
│   ├── create.go                 # sandbox create/adopt/collision
│   ├── exposure.go               # gateway expose + route/streaming objects
│   ├── credentials.go            # password generation, env building
│   ├── image.go                  # digest/stream/default resolution
│   ├── imagepull.go              # pull grant for the sandbox service account
│   ├── delete.go                 # confirmation, finalizer, retry/verify
│   ├── validation.go             # extended spec validation
│   ├── status.go                 # conditions incl. Exposed
│   └── metrics.go                # write outcomes
├── gateway/
│   ├── gateway.go                # read-only interface (unchanged)
│   ├── writer.go                 # Writer interface
│   ├── sdk.go                    # read adapter (unchanged)
│   ├── sdk_writer.go             # write adapter
│   ├── fake.go                   # read adapter fake
│   └── writer_fake.go            # write adapter fake
├── hypershell/                   # unchanged (two grants)
├── token/                        # unchanged
└── wiring/                       # builds the writer when enabled
config/
├── crd/ rbac/ manager/ samples/ default/
├── verify/                       # drift CronJob (unchanged)
├── bootstrap/                    # gateway-namespace route Role + puller docs
└── cross-namespace/              # opt-in grants (unchanged)
hack/
├── bootstrap-platform.sh         # unchanged
└── ...
test/
├── guardrails/                    # add a write-mode guard (no writes when disabled)
└── fixtures/                      # golden for a created workspace
```

## Design

### Write surface

A `gateway.Writer` interface (`CreateSandbox`, `DeleteSandbox`, `Stop`, `Start`,
`Expose`, `Unexpose`, `Exec`) is implemented by the SDK adapter. `wiring.Build`
constructs it only when `--enable-writes` is set; the reconciler receives a nil
writer otherwise and refuses the create/delete paths with a clear condition.
This keeps S0's structural read-only guarantee even in the same binary.

### Ownership

Created sandboxes carry `app.kubernetes.io/managed-by=joczbox-operator` and
`joczbox.kieley.io/workspace=<name>`. Adoption requires the ownership label, or
a pin plus an explicit opt-in on the `Workspace`
(`joczbox.kieley.io/adopt-unmarked: "true"`) when the sandbox carries no markers
at all. A sandbox labeled for another workspace or operator is always a
collision, and so is an unmarked sandbox without the opt-in: never adopted or
overwritten silently.

### Create flow

1. Validate spec and resolve the image (digest → stream → default).
2. Resolve the sandbox name (pin = adopt; empty = CR name).
3. Ensure the runtime password exists (generate once) and the pull grant exists.
4. If a sandbox exists: adopt (owned) or report collision (foreign).
5. Else create with image, command, restart policy, policy profile, env, labels.
6. Wait for readiness through resync; report `Deployed`/`Ready`.

### Exposure flow

1. If mode is `none`, remove any owned service and route.
2. Else `Expose(workspace, sandbox, "svc", port, domain=true)` (idempotent) and
   server-side apply the `HTTPRoute` and `BackendTrafficPolicy` in the gateway
   namespace.
3. Report `Exposed` and the endpoint; on failure keep the sandbox and retry.

### Credentials

`joczbox-runtime` is created/updated with a generated `OPENCODE_SERVER_PASSWORD`
when absent. Values from `joczbox-runtime` and `joczbox-gh` are read and passed
as `SandboxSpec.Environment` (`OPENCODE_SERVER_PASSWORD`, `GH_TOKEN`), together
with `OPENCODE_PAIR_URL` (computed public host) and `OPENCODE_WEB_ORIGIN`. A
RoleBinding in `joczbox` grants `system:image-puller` to the sandbox service
account in the workspace namespace.

### Delete flow

Finalizer `joczbox.kieley.io/finalizer`, added before the first create (and
adopted on later reconciles of an owned sandbox, so an upgrade is covered).
Without `joczbox.kieley.io/confirm-delete: "<name>"` the reconciler reports and
does not delete. With it: withdraw the gateway service, delete the sandbox with
`AllowMissing`, verify absence (the first call can time out while completing and
is retried and re-verified), delete the owned route/streaming objects, then
release the finalizer.

The pairing Secret, the image-pull RoleBinding and the route objects are deleted
explicitly before the finalizer is released, so "resource gone" means everything
it owned is gone. They are not left to garbage collection: an owner reference
would need `delete` on the dependent anyway (OpenShift's
OwnerReferencesPermissionEnforcement rejects one otherwise), and an explicit
delete is verifiable. `delete` is therefore granted on exactly `secrets` and
`rolebindings` in the operator's namespace; the workload kinds (sandbox, PVC,
Service) stay read-only because deletion goes through the gateway.

### RBAC additions (namespaced only)

| Namespace | Resource | Verbs |
| --- | --- | --- |
| `joczbox` | `rolebindings` | get, list, watch, create, update, patch, delete |
| `joczbox` | `secrets` | get, list, watch, create, update, patch, delete |
| `joczbox` | `configmaps` | get |
| `joczbox` | `imagestreams`, `imagestreamtags` | get |
| gateway namespace | `httproutes`, `backendtrafficpolicies` | get, list, watch, create, update, patch, delete |

The gateway-namespace Role/RoleBinding is installed by the bootstrap
(`config/bootstrap/`), not created by the operator.

## Phases

- **Phase 0 — Research** (done): the live probe results and decisions are in
  `research.md`.
- **Phase 1 — Design** (this document, `data-model.md`, `contracts/`,
  `quickstart.md`).
- **Phase 2 — Tasks**: `tasks.md`, grouped by user story, tests first.
- **Phase 3 — Implementation** (next): setup → foundational write surface →
  US1 create → US2 expose → US3 credentials → US4 delete → live end-to-end.

## Delivery status

Delivered and live-verified 2026-11-25/26; see
[`live-results.md`](./live-results.md). All tasks T001–T040 are complete. The
pairing link is verified: it is single-use and expires in five minutes, so it is
minted on request (`joczbox.kieley.io/pair`) rather than on a timer. Publishing
only `svc` is sufficient — the service serves the web UI and the pairing
endpoint on the same host.

Carried forward and documented, not defects of this increment:

- Sandbox hostname egress has no working resolver (`dnsPolicy: None`,
  `127.0.0.53`, no listener), so `gh`/`git` cannot reach GitHub even though
  `GH_TOKEN` is delivered correctly. Tracked as upstream ask #4.
- `GH_TOKEN` is applied at create; the two pre-existing sandboxes stay without it
  until a legitimate recreate (explicit decision, 2026-11-26).

The attempted next increment, terminal exposure (Zellij web on 8082), is
blocked at the edge proxy. The sandbox `HTTPRoute` originally targeted the
gateway Service's `grpc` port (8080, `appProtocol: grpc`), where Envoy speaks
HTTP/2 and `Connection: Upgrade` is forbidden; it now targets the gateway's
`http` port (8090, `appProtocol: http`) per routing spec OSG-ROUT-13. That is
necessary but not sufficient here. Live probes on 2026-11-27:

- the gateway itself carries the upgrade over HTTP/1.1 + TLS: a handshake sent
  straight at the pod for a registered sandbox-service host returns `101`, with
  `enable_websocket_tunnel` left `false`;
- through Envoy the same handshake returns
  `upstream_reset_before_response_started{protocol_error}` (response flag `UPE`)
  and the gateway never logs an HTTP request for it;
- plain HTTP through the same route reaches the sandbox responder (its 404), so
  the route, TLS policy and cluster are otherwise healthy;
- an `EnvoyPatchPolicy` that successfully removed
  `typed_extension_protocol_options` from that route's cluster was accepted and
  programmed and did not change the result, so this is not only a missing
  `upgrade_configs`.

Remaining options, in order of cost: an Envoy Gateway fix or knob that makes
the sandbox-service cluster dial HTTP/1.1 with matching ALPN end to end;
OpenShell accepting the upgrade over HTTP/2 (RFC 8441 extended CONNECT); or the
per-sandbox Service + OpenShift Route placement of design D22. A second,
independent gap was the gateway's service domain: `server_sans` declared no
wildcard for `*.gw.example.com`, so every sandbox service host got a gateway
404 until the wildcard was added (fixed live; the Helm values still need it).

Two design corrections were made during delivery and are recorded in
`research.md` (D11): the route objects carry labels rather than a cross-namespace
owner reference, and the same-namespace dependents (pairing Secret, pull grant)
are deleted explicitly by the finalizer, with `delete` granted on exactly those
two kinds.

## Complexity Tracking

The route objects in the gateway namespace are the first write outside
`joczbox`. It is a deliberate, namespaced exception required by the gateway's
own routing model (the backend Service lives there); it is scoped to two
resource kinds and installed by the bootstrap, not by the operator. No
ClusterRole is introduced.

## Risks

| Risk | Mitigation |
| --- | --- |
| Dynamic gateway namespace | Bootstrap the Role keyed by the discovered gateway namespace; fail closed with `Exposed=False` if absent. On reprovisioning, the route objects are deleted from the previous namespace before the new ones are applied |
| Delete timeout is normal | Idempotent delete with retries; finalizer released only on verified absence |
| PVC garbage-collected on delete | Confirmation annotation; runbook warning; never call delete from an unrelated path |
| Policy mapping drift | The ConfigMap carries the same YAML; a unit test compares mapped fields with the source file |
| Image pull denied | Distinct condition naming the service account and namespace |
| Gateway wildcard SAN dropped by Helm | Preflight check and documented re-run of `enable-service-domain.sh` |
