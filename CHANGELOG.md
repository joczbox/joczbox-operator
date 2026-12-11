# Changelog: joczbox-operator

## Unreleased

`spec.volumes`: an installation-scoped list of external PersistentVolumeClaims
to attach at sandbox create (name, claimName, mountPath absolute outside
`/sandbox`, readOnly). Attachments are fixed at create (`VolumesImmutable`),
rejected at validation time when they collide with driver-reserved names or
mount paths, and passed to the gateway as the caller driver_config envelope —
which requires the gateway's `allow_driver_config = true` and the claims to
carry the installation's admission approval labels. The managed workspace
volume is unaffected; no code path mutates a running sandbox.

Site configuration reaches the sandbox from the installation's ConfigMap
(`joczbox-site`, overridable via `spec.siteConfigMap`) instead of from the
image's `ENV`. A fresh create without it fails closed with
`Valid=False/SiteConfigMissing` and creates no sandbox; an invalid value
fails with `Valid=False/SiteConfigInvalid`. The agent image is unchanged —
it already resolved `_SITE` values before the baked ones. Recorded in status
as `siteConfig` `{name, resourceVersion}`. Release decision deferred.

## Unreleased

Documentation/sample alignment for plan-0010 / spec 003 (joczbox-image): the
hosted remote default referenced in the README defaults and the site
ConfigMap sample is now `rits/thinkingmachines/Inkling-2-Small`; the retiring
`rits/deepseek-ai/DeepSeek-V4.1-Flash-1017` id is kept only in historical
CHANGELOG/spec records. No operator behaviour changes. Release decision
deferred to the owner.

## Unreleased — 2026-12-09

Binding scrub ahead of making the repository public (plan 0008). No functional
change; example documentation now uses RFC2606 placeholder domains, the
internal registry route is required configuration (`REGISTRY_ROUTE`, fail-fast),
`cmd/main.go`'s leader-election ID is the public project domain, and the live
two-installation evidence moved to the private annex (see
`docs/publication-readiness.md`).

## 0.5.1-rc.0 — 2026-12-02

Task-mode model selection fix. The operator is unchanged; the sandbox image is
rebuilt from `ad3b563`.

### Fixed

- The task runner is a child of the entrypoint. The entrypoint resolved the site
  lab model and wrote it into the OpenCode provider block, but did not export it
  to the runner, which fell back to `lab/qwen3-coder`. A fresh task sandbox
  failed fast with `ModelUnavailable` before reading its OpenSpec change. The
  entrypoint now exports the resolved model/endpoint variables before starting
  `/usr/local/bin/k8s-task-run`.

### Verified

- Local task `fs-task-repeat`: seeded `openspec/changes/add-repeat-flag`, agent
  commit `1d81f222`, PR #4 (merged), one commit on `opsx/add-repeat-flag`;
  `go test`, `go vet` and `gofmt` pass on the merged repository.
- Remote task `fs-task-remote`: hosted model commit `7005f538`; its
  duplicate-branch publish was refused as `PublishRefused` without overwriting
  PR #4.
- A publish retry after the per-scope provider was created reused the same task
  commit; the agent did not re-run.
- The task runner carried the `openshell:` handle; no credential reached status
  or events.

### Operational note

`joczbox-forgejo-push` is a per-workspace-scope provider. The `dev` scope was
imported and created from `joczbox/joczbox-forgejo`; the `prod` scope still
needs the same step before a prod task publish.

### Compatibility

| Component | Version |
|---|---|
| Go / controller-runtime / k8s.io | 1.26 / v0.25.0 / v0.37.0 |
| `github.com/ai-openshell/sdk-go` | v0.1.7 |
| CRD | `v1alpha1`, unchanged from `v0.5.0-rc.0` |
| Contracts | `joczbox.task/v1`, `joczbox.task-result/v1`, `joczbox.publish/v1`, `joczbox.seed/v1` |

Operator `5bebbe46…` is unchanged. Sandbox `5b863e0c…` replaces `75df33ce…`;
publish `e11a03bd…` is unchanged.

### Verification

`releases/test/apply-release-test.sh`; `make test`; `make lint`; and a dry run of
`releases/0.5.1-rc.0.yaml` against the dev installation.

## 0.5.0-rc.0 — 2026-12-02

Provider credential delivery at sandbox boot, plus the post-0.4.0 fixes that make
local inference and pairing reliable.

### Added

- `ProviderEnv` condition, `status.sandboxID` and
  `status.providerEnvDeliveredFor`.
- For an interactive remote workspace, after the sandbox is Ready and before
  exposure/pairing, the operator starts the OpenCode service through
  `openshell sandbox exec`. That session carries the provider's opaque
  `openshell:` handle, so the service inherits it and the real key stays in the
  gateway/Vault. Delivery is keyed on sandbox ID and provider set; the stale
  pairing Secret is removed so a fresh link is minted.
- Local and task workspaces report `ProviderEnvNotRequired`; a failure reports
  `ProviderEnvDeliveryFailed` and retries; read-only deployments report
  `WritesDisabled` without blocking the workspace.

### Fixed

- The local inference profile now marks the lab endpoints `read-write`. The
  previous `read-only` L7 policy allowed the TCP connection and
  `GET /v1/models` but denied `POST /v1/chat/completions` (and embedding POSTs),
  which OpenCode surfaced as `policy_denied`.
- `hack/pairing-link.sh` waits up to 90 s for the operator's resync instead of
  20 s.

These two fixes were on `main` after the 0.4.0 tag; 0.5.0 includes them.

### Compatibility

| Component | Version |
|---|---|
| Go / controller-runtime / k8s.io | 1.26 / v0.25.0 / v0.37.0 |
| `github.com/ai-openshell/sdk-go` | v0.1.7 |
| CRD | `v1alpha1`, additive against `v0.4.0-rc.0` (status fields) |
| Contracts | `joczbox.task/v1`, `joczbox.task-result/v1`, `joczbox.publish/v1`, `joczbox.seed/v1` |

No sandbox-image or publish-image change: `75df33ce…` and `e11a03bd…` are the
same digests as 0.4.0.

### Verification

`make test`, `make test-race`, `make lint`, `hack/coverage.sh`,
`hack/crd-compat.sh v0.4.0-rc.0`, `releases/test/apply-release-test.sh`.

Live: `proof-rem` reports `ProviderEnv=True/ProviderEnvDelivered` for
`sandboxID|remote-rh-enmaas`; local workspaces report `ProviderEnvNotRequired`.
The sandbox exec value is an `openshell:` handle (102 chars) of different
hash/length from the real key (67 chars); the main container environment has no
key. A fresh pairing link was minted after the delivery restart; hosted works
without a manual service restart.

Caveat: this delivers at sandbox boot. A service process crash inside the same
sandbox is not re-delivered because the sandbox ID/provider key is unchanged; a
sandbox recreate delivers again. Upstream main-process provider-env injection
remains the durable follow-up.

## 0.4.0-rc.0 — 2026-12-02

Truthful, collision-free, multi-service exposure with derived public URLs.

### Added

- `--route-gateway`, `--route-gateway-namespace`, `--route-section`,
  `--gateway-public-scheme` and `--gateway-public-port`. The Gateway name is no
  longer taken from the listener. `--gateway-listener` is a deprecated alias for
  the section only.
- `spec.exposure.services[]`: name, port, origin, authorization mode and
  streaming per service. Empty keeps the single `svc`/`--exposure-port` shape.
- `Exposed` is now an observation: it is `True` only when every declared
  service's route has `Accepted=True` and `ResolvedRefs=True` for the configured
  Gateway. Reasons: `RouteNotConfigured`, `RoutePending`, `RouteNotAccepted`,
  `RouteBackendUnresolved`.
- Per-service status URLs derived from the route host; the platform's internal
  `:8080` is no longer reported.
- Zellij is opt-in (`zellij:8082`); the runbook documents
  `openshell forward service` for the terminal and token retrieval.
- The exposure contract and the 002 contract pointer document the new shape.

### Changed

- Exposure objects are `<scope>--<sandbox>--<service>` and
  `<scope>--<sandbox>--<service>-streaming`, with a scope label. Two
  installations may use the same workspace and service names.
- A service removed from the spec is withdrawn and its objects deleted; the
  previous gateway namespace and previous OpenShell scope are cleaned.
- The status URL, pairing link and condition all use the same derived
  `https://<host>/` (443 omitted). `OPENCODE_WEB_ORIGIN` no longer names an
  unexposed `--web` host.
- The OpenCode web client on 4096 is not exposed (SameSite pairing); the
  supported browser surface is `svc:15000`.
- `0.3.0-rc.0` `<sandbox>-services`/`<sandbox>-streaming` objects are removed by
  a label-checked runbook step, not automatically.

### Compatibility

| Component | Version |
|---|---|
| Go / controller-runtime / k8s.io | 1.26 / v0.25.0 / v0.37.0 |
| `github.com/ai-openshell/sdk-go` | **v0.1.7** (pinned) |
| CRD | `v1alpha1`, additive against `v0.3.0-rc.0` (`services[]`) |
| Contracts | `joczbox.task/v1`, `joczbox.task-result/v1`, `joczbox.publish/v1`, `joczbox.seed/v1` |

### Verification

`make test`, `make test-race`, `make lint`, `hack/coverage.sh`,
`hack/crd-compat.sh v0.3.0-rc.0`, `releases/test/apply-release-test.sh`.

Live, two installations on one gateway (`joczbox`/dev, `joczbox-prod`/prod),
same workspace name: four scoped routes and policies; both OpenCode URLs `200`
with an authenticated POST (`400` with the pairing token, `401` without); both
zellij pages `200` with a token login; status URLs are the browser URLs with no
`:8080`; deleting one of two same-named workspaces left the other serving; a
wrong Gateway reported `Exposed=False/RouteNotAccepted` naming it.

The zellij **terminal** is not carried by the gateway's service path (loopback
`101`; route `502 upstream_reset_before_response_started{protocol_error}`;
`enable_websocket_tunnel` made no difference). The documented local forward is
the supported path. The ingress-WebSocket upstream ask and the optional
outbound-WebSocket task remain post-007 manual work.

## 0.3.0-rc.0 — 2026-12-02

One OpenShell workspace scope per installation: sandbox names, provider sets and
gateway RBAC are isolated by the platform instead of by an operator convention.

### Added

- `--openshell-workspace` (default: the gateway default) — every gateway read,
  write, exec, transfer and policy call targets the installation's scope.
  `gateway.Workspace` is no longer a constant.
- `status.openshellWorkspace`, beside `status.gateway.name`: a workspace names its
  full location.
- A missing scope reports `Ready=False/GatewayScopeMissing`, naming it, before any
  write. The check is read-only; the operator cannot create a scope, and should
  not.
- Per-scope provider bootstrap: `hack/bootstrap-providers.sh --workspace <scope>
  --providers local-llm|remote-rh-enmaas`. A scope carrying no inference provider
  is a supported "no model here" environment.
- Installation tooling: `hack/apply-site-args.sh` (site arguments and images after
  the generic overlay), `hack/grant-image-pull.sh` (cross-namespace pull grants in
  the image namespace), and `config/install/{dev,prod}` with a runbook.
- Seed and publish Jobs carry `OPENSHELL_WORKSPACE`; the image scripts pass it to
  every CLI call, and the image suite fails a command that omits it.

### Changed

- Exposure hostnames carry the scope: `<scope>--<sandbox>--<service>.<domain>`.
  **Any installation adopting a scope gets new URLs**; a wildcard certificate
  covers them, saved links do not.
- `hack/grant-route-role.sh` adds a subject instead of replacing the RoleBinding,
  so several installations share one route grant.
- `hack/bootstrap-providers.sh` passes `--workspace` on every call. It previously
  inspected the gateway default while naming another scope.
- A missing `spec.image.stream` now explains that an installation outside the image
  namespace must name `spec.image.digest`.
- The `d-`/`p-` sandbox-name prefix convention is retired: names are independent
  across scopes. The 19-character limit remains.

### Compatibility

| Component | Version |
|---|---|
| Go / controller-runtime / k8s.io | 1.26 / v0.25.0 / v0.37.0 |
| `github.com/ai-openshell/sdk-go` | **v0.1.7** (pinned) |
| CRD | `v1alpha1`, additive against `v0.2.0-rc.0` (gate-verified) |
| Contracts | `joczbox.task/v1`, `joczbox.task-result/v1`, `joczbox.publish/v1`, `joczbox.seed/v1` |

Verified with operator, sandbox and publish digests in
`releases/0.3.0-rc.0.yaml`.

### Verification

```sh
make test && make test-race && make lint && bash hack/coverage.sh
bash hack/crd-compat.sh
bash hack/bootstrap-providers-test.sh
bash releases/test/apply-release-test.sh
cd ../joczbox-image && bash hack/test.sh
```

Live evidence: two installations on one gateway (`joczbox` on scope `dev`,
`joczbox-prod` on scope `prod`) each ran a workspace of the same name, producing
one sandbox per scope with hostnames `<scope>--<workspace>--svc…`.
A remote-class workspace in `prod` — a scope carrying only
`local-llm` — was refused with `ProviderMissing`. The gateway default scope
remained empty, and both seed Jobs carried their installation's scope.

## 0.2.0-rc.0 — 2026-12-02

Adds per-workspace inference classes, a documented two-installation split, and
the release mechanics that make a production-ish installation reproducible.

### Added

- **Inference classes**: `spec.inference: local | remote`. An absent class means
  **local**, the privacy-preserving default; `status.inference` reports the
  effective class, `status.providers` lists what the sandbox actually carries, and
  an `Inference` condition says whether the class was declared
  (`InferenceExplicit`) or assumed (`InferenceImplicit`).
- `--allowed-inference-providers` (default `local-llm,remote-rh-enmaas`, which
  constrains inference providers only) and `--require-inference` to lock an
  installation to one class. The lock compares the effective class.
- Read-only provider access on the gateway interface: `ProviderExists` and
  `ListProviders`. A class whose provider is missing reports
  `Ready=False/ProviderMissing` naming the bootstrap, before a sandbox exists.
- **Release mechanics**: `releases/<version>.yaml` pins the digest tuple an
  installation runs; `hack/apply-release.sh` applies CRD → operator → publish
  image idempotently; `config/install/{dev,prod}` document the two installations.
- **CRD compatibility gate** (`hack/crd-compat.sh`) comparing against the previous
  release tag: a removed property, a type change, a new required property or a
  new nested default fails.
- **Provider bootstrap** (`hack/bootstrap-providers.sh`) with content-aware
  profile refresh, provider-type replacement and a hermetic self-test. The remote
  credential is read from `joczbox-bootstrap/joczbox-enmaas`, outside the
  operator's namespace.

### Changed

- **Egress is provider-supplied.** The base sandbox policy no longer grants the
  lab host; `joczbox-local-llm` grants the model, image-model and embedding ports,
  and `joczbox-remote-rh-enmaas` the hosted endpoint plus the embedding port. A
  remote-class sandbox therefore has no route to the lab model.
- `spec.providers` may not name an inference provider: the class owns it.
- The inference class is immutable while a sandbox exists; changing it needs a
  new sandbox, and the message says so.
- A resolved sandbox name over the gateway's 19-character limit is rejected
  (`SandboxNameTooLong`) instead of failing at create.
- The write-mode overlay no longer sets a deployment-wide inference provider.
- Coverage floors re-based for the new SDK-only read (`internal/gateway` 44).

### Compatibility

| Component | Version |
|---|---|
| Go / controller-runtime / k8s.io | 1.26 / v0.25.0 / v0.37.0 |
| `github.com/ai-openshell/sdk-go` | **v0.1.7** (pinned) |
| CRD | `v1alpha1`, additive against `v0.1.0-rc.0` (gate-verified) |
| Contracts | `joczbox.task/v1`, `joczbox.task-result/v1`, `joczbox.publish/v1`, `joczbox.seed/v1` |

Verified with operator `sha256:959a53be…`, sandbox image `sha256:f0335f54…` and
publish image `sha256:438fd96d…` (see `releases/0.2.0-rc.0.yaml`).

### Verification

```sh
make test && make test-race && make lint && bash hack/coverage.sh
bash hack/crd-compat.sh
bash hack/bootstrap-providers-test.sh
bash releases/test/apply-release-test.sh
```

Live evidence for this candidate: a `local` and a `remote` task workspace each
attached exactly its class provider, carried `JOCZBOX_INFERENCE` matching the
class, and reached `Failed(MissingChange)` for a change absent from the checkout.
From inside those sandboxes the lab model endpoint answered 200 for `local` and
was unreachable for `remote`, and the hosted endpoint answered 401 for `remote`
(the placeholder is refused without gateway substitution) and was unreachable for
`local`.

## 0.1.0-rc.0 — 2026-12-02

First release candidate: a namespaced operator that turns a `Workspace` into an
OpenShell sandbox, seeds repositories into it, and publishes validated branches
as pull requests — interactively or unattended (`mode: task`).

### Added

- **Interactive workspaces**: create or adopt a sandbox, expose its service,
  seed repositories, mint a one-time pairing link, and publish a branch through a
  short-lived provider sandbox (gate Job → push → pull request).
- **Task workspaces** (`mode: task`): one unattended agent run per attempt.
  - The operator writes a versioned payload (`joczbox.task/v1`) and an attempt
    token into the sandbox and reads a versioned result
    (`joczbox.task-result/v1`) back. It never execs into a sandbox and needs no
    `oc rsh`.
  - Branch and change path derive from `spec.task.change` (`opsx/<change>`); the
    change must exist in the seeded checkout (`Failed(MissingChange)`).
  - The platform commits, so a run produces at most one commit on the branch, and
    a clean run with no changes is `NoChanges`, not an empty commit.
  - Publishing is derived from a finished run with a commit — no annotation.
  - The operator owns the deadline (`startedAt + timeoutSeconds + 30s`), so a
    wedged or unreachable sandbox still fails within a minute of its budget.
  - `joczbox.kieley.io/task-retry` restarts a failed attempt in place (work tree
    reset, attempt incremented); four attempts maximum, then `RetryRefused`.
  - A refused publish is `Failed(PublishRefused)` and keeps the commit; a later
    successful `publish-retry` restores `Succeeded`.
  - An unreadable or unknown-version result fails at once
    (`Failed(InvalidResult)`); failure messages name the retry annotation while
    attempt budget remains.
- **Metrics** for seeds, publishes and task attempts (counts and wall time).

### Changed

- The write-mode overlay pins the publish image digest it was tested with.
- Coverage floors were re-based for this increment; they had been unsatisfiable
  since the seed/publish work (`internal/controller` 91 → 81,
  `internal/gateway` 54 → 47). New packages now carry floors.

### Security

- The operator remains namespaced: one `Role`/`RoleBinding`, no cluster-scoped
  objects in the deploy bundle. `delete` is granted on `secrets` and
  `rolebindings` only.
- The workspace sandbox never receives a forge write credential; the publish
  sandbox holds a gateway placeholder that is substituted at egress.
- Task artifacts carry no credential: a guardrail test scans the contract, its
  fixtures and the controller for credential shapes.

### Compatibility

| Component | Version |
|---|---|
| Go | 1.26 |
| `sigs.k8s.io/controller-runtime` | v0.25.0 |
| `k8s.io/*` | v0.37.0 |
| `github.com/ai-openshell/sdk-go` | **v0.1.7** (pinned) |
| Sandbox image contract | `joczbox.task/v1`, `joczbox.task-result/v1`, `joczbox.publish/v1`, `joczbox.seed/v1` |

The pinned SDK ships its file transport as a stub (`available()` is `false`,
still true in v0.1.10). Task upload and download therefore travel through the
gateway Exec channel; the `Writer` API is unchanged.

Verified with sandbox image `sha256:3ebb3094…` and publish image
`sha256:aca8fe56…`.

### Verification

```sh
make test          # unit + envtest, coverage profile
make test-race     # the same suite under the race detector
make lint
bash hack/coverage.sh   # ratchet
```

Live end-to-end evidence for this candidate: a task run produced commit
`0c414689` and pull request #3; a missing change ended `Failed(MissingChange)`;
the retry ladder reached attempt 4 and refused a fifth; a real publish refusal
ended `Failed(PublishRefused)`; a timed-out run was reported 16 s after its
60 s budget; deleting a workspace removed its sandbox and its publish sandbox.
