# joczbox-operator

Kubernetes operator for joczbox workspaces on OKD/OpenShell.

The current increment is **S0: read-only**. It declares an organization workspace
as a `Workspace` custom resource and reports what the OpenShell gateway and the
platform API observe. It does not create, change or delete anything except its
own status.

Specification, plan, data model, contracts and the task list live in
[`specs/001-workspace-operator-s0/`](specs/001-workspace-operator-s0/).

## What S0 does

- Reports `phase`, `sandboxName`, the gateway identity, exposed service
  endpoints, the loaded policy version and four conditions.
- Adopts an existing sandbox by name (`spec.sandbox.name`) and never creates a
  differently named one.
- Refreshes its gateway credential automatically and recovers from a rejection
  without restarting.
- Detects two workspaces claiming the same sandbox and marks both unhealthy.
- Preserves the last known phase across a gateway outage, and the last validated
  spec across a rejected one.

## What S0 does not do

No sandbox, route, service, policy, secret or role is created, patched or
deleted. No finalizers. No events. No NetworkPolicy changes. The `Sandbox` CR
owned by OpenShell (`agents.x-k8s.io/v1beta1`) is watched, never written.

## Architecture

```text
                       reads only
  Workspace CR  ──►  controller  ──►  internal/gateway  ──►  OpenShell gateway
  (cluster)                          (SDK v0.1.7, OIDC)
       ▲                 │
       │ status write    └──►  internal/hypershell ──►  platform API (Gateway record)
       │                          (discovery + credential)
   agents.x-k8s.io
   Sandbox (watch by name)
```

Both external adapters are interfaces with fakes, so the reconciler is tested
without a cluster or a gateway.

## Guarantees and where they are proven

| Guarantee | Evidence |
|---|---|
| No write verb except the workspace status | `test/guardrails` parses the shipped `config/rbac/role.yaml` |
| The gateway interface has no write methods | `internal/gateway/interface_test.go` (reflection) |
| A full reconcile writes only the status subresource | `internal/controller/readonly_test.go` (recording client over envtest) |
| A steady workspace writes nothing at all | same, second reconcile asserts one write total |
| Deleting a workspace deletes nothing | `internal/controller/readonly_test.go`, no finalizers |
| No secrets in status, logs or fixtures | `hack/no-secrets.sh` in CI; credentials never leave `internal/hypershell`/`internal/gateway` |
| A missing gateway cannot crash the operator | `internal/wiring/build_test.go` and the nil-gateway envtest spec |

## Quick start

```sh
make install                                   # CRDs
make deploy IMG=quay.io/example/joczbox-operator:dev
kubectl apply -f config/samples/workspace_joczbox_adopt.yaml
kubectl -n joczbox get jbws joczbox -o yaml
```

The manager needs three things to reach the platform:

| Flag | Default | Meaning |
|---|---|---|
| `--hypershell-url` | empty | Platform API base URL; empty disables the adapters and reports `GatewayReachable=False` |
| `--gateway-name` | `$JOCZBOX_GATEWAY` | Platform `Gateway` name (or namespace) to resolve |
| `--credential-secret` | `joczbox/joczbox-operator-oidc` | Secret with `client-id`, `client-secret`, `issuer`, `audience`, `token-endpoint` |
| `--read-only` | `true` | Must stay true; `false` is rejected at startup |
| `--resync` | `60s` | Periodic requeue for remote state |

Startup discovery failure is logged and leaves `GatewayReachable=False`; the
operator keeps running and recovers on the next resync.

## Status at a glance

```console
$ kubectl -n joczbox get jbws
NAME      READY   SANDBOX     AGE
joczbox   True    sandbox-1   6d
```

Conditions: `Valid` (this generation passed validation), `Deployed` (a sandbox
exists), `Ready` (the workspace is usable), `GatewayReachable` (platform and
gateway responded). Each carries `observedGeneration`. See
[`docs/crd-reference.md`](docs/crd-reference.md).

## Metrics

| Metric | Type | Meaning |
|---|---|---|
| `joczbox_workspace_reconcile_total{phase}` | counter | Reconciles by reported phase (`error` on failure) |
| `joczbox_workspace_reconcile_duration_seconds` | histogram | Reconcile latency, including remote reads |
| `joczbox_gateway_request_duration_seconds{operation,outcome}` | histogram | Gateway latency by operation and outcome |
| `joczbox_gateway_auth_failures_total` | counter | Rejected credentials (a sustained rate means the credential is wrong) |

## Development

```sh
make generate manifests     # deepcopy + CRD + RBAC (must leave no diff)
make vet
make test                   # envtest; writes cover.out
bash hack/coverage.sh       # ratchet against hack/coverage-baseline.txt
make lint
bash hack/no-secrets.sh
```

Live compatibility spike (read-only, skipped without a gateway):

```sh
OPENSHELL_COMPAT_ENDPOINT=... \
OPENSHELL_COMPAT_ISSUER=... \
OPENSHELL_COMPAT_CLIENT_ID=... \
OPENSHELL_COMPAT_CLIENT_SECRET=... \
go test ./internal/gateway -run TestLiveGatewayCompatibility -v
```

## Layout

```text
api/v1alpha1/            Workspace types, conditions and reasons
cmd/                     manager flags and wiring
internal/controller/     reconciler, validation, status helpers, metrics
internal/gateway/        read-only OpenShell adapter, renewing OIDC credential
internal/hypershell/     platform discovery and credential loading
internal/wiring/         startup construction of both adapters
config/                  kustomize: crd, rbac, manager, samples
hack/                    guardrail, coverage and secret-scan scripts
test/guardrails/         artifact-level read-only assertions
specs/001-.../           spec, plan, research, data model, contracts, tasks
docs/                    CRD reference and shadow runbook
```

## Product context

Migration ladder, platform findings (routes, exposure, rollout, CRD hazards) and
the reference-operator review are in `joczbox-image/docs/`, starting at
`operator-migration.md`.
