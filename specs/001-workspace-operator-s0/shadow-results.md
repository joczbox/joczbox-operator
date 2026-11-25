# Shadow results — S0 read-only operator

Date: 2026-11-25
Cluster: OKD, single node, Kubernetes v1.35.5 (`api.example.com:6443`)
Namespace: `joczbox`
Image: `registry.example.com/joczbox/joczbox-operator@sha256:5ef2652cfa56bbb5e1637d4de629626c678d48a1470f99064f8776fe99b3b346`
Gateway: `example-gateway` (`example-client-id`, namespace `openshell-example`), server `0.1.10`
Sandbox: `sandbox-1` (namespace `openshell-example-default`), policy version 1

## Success criteria

| Criterion | Result | Evidence |
|---|---|---|
| **SC-001** live `Ready`, correct endpoint, identical status twice | **PASS** | `phase=Ready`, `sandboxName=sandbox-1`, `gateway=example-gateway/…` reachable, `version=0.1.10`, `policyVersion=1`, `exposedServices=[svc:15000 https://default--sandbox-1--svc.gw.example.com:8080/]`, all four conditions True. Two reads 70 s apart: `resourceVersion 189861228 → 189861228`, status hash unchanged. Golden capture + `hack/parity-diff.sh` identical. |
| **SC-002** zero writes other than status | **PASS** | API server audit, filtered to the operator's service account: `10 update workspaces/status`, `2 watch workspaces`, `1 get secrets`, and no other write verb. (`create selfsubjectaccessreviews/selfsubjectreviews` entries come from `kubectl auth can-i --as`, not from the operator.) `kubectl auth can-i` confirms create/delete on `workspaces` and patch on `sandboxes` are denied. |
| **SC-003** credential expiry recovers without restart | **PASS** | The operator ran > 45 min with 60 s resyncs against a 300 s token lifetime: `joczbox_gateway_auth_failures_total 0`, no restart, conditions stable. The rejection path (30 s retry, invalidate, recovery) is covered by envtest; it was not induced against the live client. |
| **SC-004** outage keeps the last phase | **Not exercised live** | Would require stopping the gateway; covered by envtest (`GatewayReachable=False`, phase and `Ready` preserved). The startup-equivalent is covered by SC-006. |
| **SC-005** no secret in status/events/logs/fixtures | **PASS** | `hack/no-secrets.sh` clean; `kubectl get jbws -o yaml` contains no secret value (status carries names only); no events; the Secret is read once at startup (`get secrets` ×1). |
| **SC-006** ready in < 5 s with the gateway unreachable | **PASS** | With `--hypershell-url` pointed at a blackhole (`192.0.2.1:8000`): container started `17:13:54Z`, Ready `17:13:55Z` — **1 s**. With the real platform: 1 s. Adapters resolve in the background. |

## Live exercises (Workspace edits only; the sandbox was never touched)

| Exercise | Observed |
|---|---|
| Second Workspace claiming `sandbox-1` | both `Degraded`, `Ready=False/DuplicateClaim`; after deleting it, the original returned `Ready=True/Reconciled` |
| Workspace pinning `joczbox-gone` | `Degraded`, `Deployed=False/SandboxNotFound`; cluster-wide sandbox count unchanged (2 → 2), so nothing was created |
| Change `sandbox.name` without the confirmation annotation | `Valid=False/SandboxMoveUnconfirmed`, `Ready=True` preserved, `boundSpec.sandbox.name` still `sandbox-1`; revert → `Valid=True` |
| Delete the Workspace | no finalizer; deleted immediately; sandbox still `sandbox-1`, `Ready=True` |
| Re-apply the adoption sample | `Ready=True/Reconciled` |

## Bootstrap performed (platform-side, recorded for audit)

The platform's intended path is a user with `gateway:owner`/`admin` creating a
service account in the console. No non-human identity had that binding, so the
following was done explicitly and is reproducible:

1. **Platform client** `joczbox-operator-platform` created in realm `hypershell`
   (client-credentials only, `fullScopeAllowed=false`, default scopes
   `profile|email|roles`), with an `oidc-audience-mapper` for **`hypershell-api`**.
2. **Role binding** `gateway:viewer` for its local user
   (`service-account-joczbox-operator-platform`) scoped to `example-gateway`. This is
   the operator's permanent platform grant; it is one row in `role_bindings`.
3. **Gateway service account** `joczbox-operator-s0` provisioned through the
   platform API with role `openshell-user`; its credential carries the gateway
   audience and was written to the operator Secret.
4. **Workspace membership**: the gateway required it (`not a member of workspace
   'default'`). A one-shot `openshell-admin` service account plus the CLI's own
   `workspace member add --workspace default --subject <sa-subject> --role user`
   granted it; the admin service account and its temporary CLI profile were then
   deleted, and the platform binding was restored to `gateway:viewer`.

Cleanup verified: no `ClusterRole`/`ClusterRoleBinding` for the operator; no
admin service account; no temporary CLI profile; the temporary control-plane
binding was revoked. One revoked service-account record (`joczbox-operator`,
from an early attempt whose client was hand-edited) remains in the platform and
is inert.

## Findings that changed the code

| Finding | Change |
|---|---|
| The platform API accepts only `aud=hypershell-api`; the gateway accepts only `aud=<gateway-client>`; the platform's reconciler removes extra mappers from its service-account clients, so one credential cannot serve both | **Two credentials** in one Secret (`client-*` for the gateway, `platform-*` for the API), `hypershell.Credentials`, wiring builds the platform client from one grant and the gateway client from the other |
| The Gateway record's endpoint is a URL (`grpcs://host:443`); the SDK appends its own port → `too many colons` | `normalizeEndpoint` converts to `host:port` at the adapter boundary |
| `Health().GetGatewayInfo` requires `openshell-admin` | `Status` proves reachability with a sandbox listing (the role the operator holds) and reports the version from the platform record |
| The gateway requires workspace membership, not just the gateway client role | Recorded as a bootstrap prerequisite; no code change (the operator cannot grant it) |
| OKD's buildah ignores `**` re-includes in `.dockerignore`, so `COPY . .` shipped no sources | Explicit `!cmd`, `!api`, `!internal` |
| The hypershell SDK's `ListAll` dereferences a nil `*ListOptions` | Pass an empty value; regression test in `internal/hypershell/client_test.go` |

## Residual risks

- The platform client is a **manual** Keycloak client; the platform's own
  provisioning does not create it. Recreating the realm or the gateway loses it,
  and the bootstrap must be repeated. This belongs in the S4 credential
  increment as a manifest (KeycloakRealmImport) plus a platform-API grant.
- One Secret holds both grants. Rotation of either is a Secret update; the
  operator re-reads it only on restart (the adapter is built once, though its
  tokens renew). A Secret watch is future work.
- `status.exposedServices` reports the gateway's service URL, which uses port
  8080 internally (`https://default--sandbox-1--svc.gw.example.com:8080/`)
  rather than the routed 443. That is what the gateway reports; the operator
  does not rewrite it.
- No events are emitted (by design), so transitions are visible only in status.
- Metrics are plain HTTP on `:8080` in the project namespace.

## Reproduction

```sh
# build and deploy (in-cluster registry reference, digest pinned)
oc start-build joczbox-operator --from-archive=<context>.tgz -n joczbox
kubectl apply -k .opencode/tmp/shadow        # ServiceAccount, Role, RoleBinding, Service, Deployment

# evidence
kubectl -n joczbox get jbws joczbox -o yaml
hack/capture-golden.sh --redact-hosts > test/fixtures/workspace-joczbox.golden.json
hack/parity-diff.sh
kubectl -n joczbox auth can-i --list --as=system:serviceaccount:joczbox:joczbox-operator-controller-manager
oc adm node-logs --role=master --path=kube-apiserver/audit.log |
  sed 's/^[^ ]* //' |
  jq -r 'select(.user.username=="system:serviceaccount:joczbox:joczbox-operator-controller-manager") |
         [.verb, .objectRef.resource, .objectRef.subresource] | @tsv' | sort | uniq -c
```

## Follow-up, same day: bootstrap durability and fixture shape

**Shape decision.** `status.gateway.endpoint` is the platform's published address
(`grpcs://…:443`); `status.gateway.address` is the `host:port` the operator
dials. `status.exposedServices[].url` stays the gateway's verbatim URL, which
carries the gateway's internal port (`:8080`) — the routed 443 URL belongs to the
increment that owns exposure.

**Fixture.** `--redact-hosts` now rewrites only the host, so scheme and port are
part of the compared shape. `hack/check-golden-scripts.sh` proves that a port
change fails parity, a host change does not, and both endpoint forms survive
redaction. The fixture was re-captured deliberately; it now pins
`grpcs://gateway.example:443`, `gateway.example:443` and
`https://example.test:8080/`.

**Drift check.** `manager verify` performs the reconciler's own reads (load both
grants, resolve exactly one gateway, list sandboxes) and exits non-zero on the
first failure. It runs as the optional `verify` CronJob every 15 minutes with
the operator's ServiceAccount, so it needs no admin credential. First manual job:
`1 succeeded`, output `verify: ok gateway=example-gateway … sandboxes=1`.

**Bootstrap.** `hack/bootstrap-platform.sh` consolidates the four platform acts
(client + `hypershell-api` audience, `gateway:viewer` binding, gateway service
account + Secret, workspace membership). All four were re-run idempotently
against the live cluster: no change to the client, the binding, the service
account or the membership, and the Secret kept both grants. The two writes that
are platform-side (the role-binding row and the admin-only membership grant) are
gated on `PLATFORM_ADMIN=yes`.

**Why not KeycloakRealmImport.** The operator is installed, but Keycloak is a
plain Deployment whose realm is rendered from hypershell's own ConfigMap. A realm
import is all-or-nothing and would replace that realm; the script leaves
ownership with hypershell and makes the gap explicit.

### Incident caught by the drift run

The first 5-minute re-discovery retargeted the gateway client with the
**published URL** (`grpcs://…:443`) instead of the derived address, so the SDK
appended a second port and every read failed with `too many colons`. Startup used
the address, which is why the operator was healthy until the first refresh.

- Detected by `hack/parity-diff.sh` (status flipped to `GatewayReachable=False`)
  and explained by the new failure log; `verify` stayed green because it builds
  the adapter from scratch.
- The envtest assertion had encoded the same mistake (`Retarget` expected the
  endpoint). It now expects the address, which is the regression guard.
- Fixed in `refreshGateway`: retarget with `record.Address`, skip when empty.
  After redeploy: no read failures across a refresh, `reachable=true`, parity
  identical.

**Hygiene follow-up.** `kubectl get jbws` now shows `READY  PHASE  SANDBOX  AGE`;
`joczbox_workspace_sandbox_ready{namespace,name}` is set to 1/0 per reconcile and
removed when the Workspace is deleted; the Kind e2e scaffold and its Makefile
targets were removed, since S0 evidence is envtest plus this runbook and the
verify CronJob.
