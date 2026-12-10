# `Workspace` CRD reference (v1alpha1)

Group `joczbox.kieley.io`, kind `Workspace`, short name `jbws`, namespaced. One
resource per organization workspace; the sandbox is an instance it references.

## spec

| Field | Type | Required | Notes |
|---|---|---|---|
| `org` | string | yes | Full organization path, e.g. `github.com/joczbox`. Its last segment should equal `metadata.name`. Immutable. |
| `sandbox.name` | string | no | Pins an existing sandbox (**adoption only**). A missing pinned sandbox is an error, never a create. Changing it on a live workspace needs the confirmation annotation. |
| `image.digest` | string | no | A full image reference (used verbatim) or a bare `sha256:…` digest (combined with `image.stream`). Wins over `stream`. A change is a create-time input: it does not recreate a running sandbox (rollout is plan 0003). |
| `image.stream` | string | no | ImageStream name in the operator's namespace; its `latest` digest is resolved at create. Used when `digest` is empty. |
| `size` | string | no | Reported only. Storage is the gateway default (2 Gi); there is no per-sandbox size field. |
| `exposure.mode` | `service` \| `none` | no | Default `service`. `none` withdraws the service and removes the route objects. |
| `exposure.port` | integer 1–65535 | no | Default `15000`. The port the sandbox listens on. |
| `exposure.baseDomain` | string | no | Public domain, e.g. `gw.example.com`. Empty falls back to `--gateway-base-domain`; a `service` exposure without either reports `BaseDomainMissing`. |
| `exposure.serviceName` | string | no | Gateway service name, default `svc`. Changing it exposes the new name; the previous gateway service is not withdrawn automatically. |
| `policyProfile` | string | no | ConfigMap holding the sandbox policy, default `joczbox-sandbox-policy`. Read once per new generation and passed at create; a missing or invalid profile sets `Valid=False` and leaves a running sandbox untouched. A change does not re-apply policy to a running sandbox (plan 0003). |
| `siteConfigMap` | string | no | ConfigMap holding the installation's site configuration (endpoint and model selection), default `joczbox-site`. Read at create; a missing or invalid ConfigMap sets `Valid=False` with `SiteConfigMissing` or `SiteConfigInvalid` and creates no sandbox. A change does not re-apply config to a running sandbox (plan 0009). |
| `mode` | string | no | Workspace purpose: `interactive` (default) or `task`. The mode selects the behaviour bundle (image default, entrypoint, policy, providers, exposure, lifecycle, stages). |
| `inference` | `local` \| `remote` | no | Which inference class the sandbox runs on. **Absent means `local`** (privacy-preserving default). Immutable while a sandbox exists; a change needs a new sandbox. `spec.providers` may not name an inference provider. |
| `task.repo` | string | with `mode: task` | A repository declared in `spec.seed.repos`. Runtime-validated: the schema cannot require it conditionally, so a missing or unseeded value reports `Valid=False`. |
| `task.change` | string | with `mode: task` | OpenSpec change name (kebab-case); the branch is derived as `opsx/<change>` and the change directory must exist in the seeded checkout. |
| `task.timeoutSeconds` | integer 60–7200 | no | Bounds the agent run. No CRD default: a nested default would materialise an empty `task` block and fail every interactive workspace. The operator applies 1800 s. |
| `seed.repos[]` | list | no | Repositories to materialise: `name` (DNS label, at most 10, unique) and `revision` (branch, tag or commit; empty means the default branch). |
| `seed.forgeURL` | string | no | Clone base for the declared repositories, e.g. `https://forgejo.example.com`. It is independent of the `/sandbox/src/<host>/<org>` layout, so the same workspace works for Forgejo and GitHub. Empty derives `https://github.com`. The publish target uses the same base. |
| `seed.owner` | string | no | Repository owner in the clone URL. Empty uses the last segment of `spec.org` (`github.com/joczbox` → `joczbox`). For the in-cluster Forgejo the owner is usually `forgejo`. |
| `seed.context` | object | no | Task context staged for the agent: `ref` (e.g. `issue:42`) and `paths` (repository-relative, at most 50). |
| `secrets.forgejo` | string | no | Names the Secret holding `FORGEJO_TOKEN`. The publish Job reads it for the push; it is **not** injected into the workspace after the stage-2 security flip. The value never reaches status. |
| `providers` | []string | no | Gateway credential providers attached to the sandbox, in addition to the deployment's `--provider` set. Each name is a DNS label; at most 16. Attach happens in the create request, so the sandbox receives placeholders and the provider's egress policy rather than the real credential. A workspace can add a provider but cannot remove one the deployment declares. |
| `egressPolicyRefs` | []string | no | Reserved for the policy increment; reported only. |
| `secrets.runtime` | string | no | Secret **name**, default `joczbox-runtime`. The generated OpenCode server password reaches the sandbox as an environment entry and never appears in the resource or status. |
| `secrets.github` | string | no | Deprecated and unused: no GitHub token is injected into a workspace. The field remains for compatibility. |

When `sandbox.name` is empty the operator **creates** a sandbox named after the
resource. With a pin it only adopts; a set-but-missing sandbox is an error.

## status

| Field | Meaning |
|---|---|
| `phase` | `Pending`, `Ready`, `Degraded` or `Stopped`, derived from the conditions and the sandbox phase. Preserved across a gateway outage. |
| `sandboxName` | The observed sandbox (pinned name or resource name). |
| `sandboxID` | The gateway identity of the observed sandbox. A recreated sandbox has a new ID. |
| `providerEnvDeliveredFor` | `<sandboxID>\|<sorted providers>\|process=<mainProcessStartedAtMs>` for which the app service was started with the provider environment. The process start is the runtime generation: a container restart, stop/start or pod recreation changes it, so delivery is repeated for the new process. Older gateways that do not report it omit the last segment. |
| `gateway` | `{name, namespace, endpoint, address, version, reachable}`. `endpoint` is the platform's published address (`grpcs://host:443`); `address` is the `host:port` the operator dials. |
| `exposedServices` | `[{name, port, url}]`, ordered by name. `port` is the sandbox target port; `url` is the derived public URL (`https://<scope>--<sandbox>--<service>.<baseDomain>/`, 443 omitted). It never carries the gateway's internal `:8080`. |
| `policyVersion` | Highest policy version observed for the sandbox. |
| `siteConfig` | `{name, resourceVersion}` | Informational: the ConfigMap applied at create and its `metadata.resourceVersion`. Not used for reconcile decisions. |
| `imageDigest` | The image reference resolved and used at create. Empty for an adopted sandbox. |
| `boundSpec` / `boundGeneration` | The last spec that passed validation, and its generation. Never overwritten by a rejected spec. |
| `observedGeneration` | The generation `phase` describes. |
| `seed` | `{observedGeneration, layoutHash, repos:[{name, requestedRevision, revision, defaultBranch, result, message}], finishedAt}`. `defaultBranch` is the publish base observed at seed time. |
| `publish` | `{request, repo, branch, base, phase, jobName, sandboxName, prURL, startedAt, finishedAt, message}`. `request` is the single-flight key; `sandboxName` is the short-lived provider sandbox when stage 3 is enabled. |
| `conditions` | See below. |

## Conditions

| Type | Question | False means |
|---|---|---|
| `Valid` | Did this generation pass validation? | `ValidationFailed`, `SandboxMoveUnconfirmed`, `SiteConfigMissing` or `SiteConfigInvalid`. The running workspace is untouched. |
| `Deployed` | Does a sandbox exist for this workspace? | `SandboxNotFound` (a pinned sandbox is gone, never created), `SandboxCollision` (a same-name sandbox is not ours), `ImagePullDenied`, `CreateFailed`, `WritesDisabled`. |
| `Ready` | Is the workspace usable? | Sandbox not ready, stopped, terminating or claimed twice; a blocked create; or `DeleteConfirmationRequired` while deletion waits for its annotation. |
| `GatewayReachable` | Can the platform and gateway be read? | `GatewayUnreachable` (retry on resync) or `GatewayUnauthenticated` (retry in 30 s with a new token). |
| `Exposed` | Is the declared service published and its route applied? | `ExposureDisabled` (mode `none` or the write path is off), `BaseDomainMissing`, `GatewayExposeFailed`, `RouteNotApplied`, `RouteNotConfigured`, `RoutePending`, `RouteNotAccepted`, `RouteBackendUnresolved`. A false `Exposed` never disturbs the sandbox. |
| `ProviderEnv` | Was the app service started with the provider credential handle? | `ProviderEnvPending` (sandbox not ready), `ProviderEnvDeliveryFailed` (exec/start failed; retry), `WritesDisabled` (read-only). `ProviderEnvNotRequired` is True for local/task workspaces. The real credential never reaches the sandbox. |
| `Seeded` | Are the declared repositories, layout and context present? | `SeedInProgress`, `SeedPartial` (some repos failed), `SeedFailed`, `SeedSkipped` (no repos declared; True). A false `Seeded` never disturbs the sandbox. |
| `Published` | Did the latest publish request succeed? | `PublishInProgress`, `PublishRefused` (invalid or unsafe target; no push), `PublishFailed` (the Job failed or produced no PR URL). |
| `Inference` | Which inference class does the sandbox run on? | `True` with `InferenceExplicit` or `InferenceImplicit` (the class was assumed as local). |
| `TaskRunning` | Is an attempt in flight? | Cleared to `False` as soon as the attempt is terminal. |
| `TaskSucceeded` | Did the attempt produce a commit? | `Succeeded`; `status.task.commit` names it and the publish request is derived from it. |
| `TaskFailed` | Is the attempt terminal without a deliverable result? | `TimedOut`, `ModelUnavailable`, `AgentFailed`, `MissingChange`, `PublishRefused`, `RetryRefused`. |

Reasons: `ValidationSucceeded`, `ValidationFailed`, `SandboxMoveUnconfirmed`,
`SandboxCreated`, `SandboxAdopted`, `SandboxFound`,
`SandboxNotFound`, `SandboxCollision`, `SandboxNotReady`, `SandboxStopped`,
`SandboxTerminating`, `DuplicateClaim`, `CreateFailed`, `WritesDisabled`,
`ImagePullDenied`, `SiteConfigMissing`, `SiteConfigInvalid`,
`ExposureReady`, `ExposureDisabled`, `BaseDomainMissing`,
`GatewayExposeFailed`, `RouteNotApplied`, `DeleteConfirmationRequired`,
`Seeded`, `SeedInProgress`, `SeedPartial`, `SeedFailed`, `SeedSkipped`,
`Published`, `PublishInProgress`, `PublishRefused`, `PublishFailed`,
`PublishSkipped`,
`DeleteFailed`, `GatewayReady`, `GatewayUnreachable`, `GatewayUnauthenticated`,
`ReadFailed`, `Reconciled`.

## Annotations

| Annotation | Effect |
|---|---|
| `joczbox.kieley.io/reconcile` | Changing its value triggers a reconcile. Never written by the operator. |
| `joczbox.kieley.io/confirm-move: <new-sandbox>` | Required before `spec.sandbox.name` may change on a live workspace. Must name the new sandbox exactly. |
| `joczbox.kieley.io/confirm-delete: <name>` | Required before the operator deletes a sandbox it created. The value must equal the resource name. **Deleting a sandbox garbage-collects its PVC: the workspace data is lost.** |
| `joczbox.kieley.io/pair: <nonce>` | Asks for a fresh one-time pairing link. Any new value mints; the link is written to `joczbox-pairing-<name>` and works once for five minutes. |
| `joczbox.kieley.io/adopt-unmarked: "true"` | Required to adopt a pinned sandbox that carries **no** ownership markers. Absent or any other value is a collision. |

## Finalizer

`joczbox.kieley.io/finalizer` is written **before** the first create and on later
reconciles of a sandbox the operator owns. With it present, deleting the
`Workspace` blocks until the annotation above confirms the delete and the
sandbox is verified gone.

An adopted workspace (a set pin, sandbox not created by the operator) has **no**
finalizer: deleting its `Workspace` releases the resource and leaves the sandbox
running, which is the documented adoption behaviour.

## State behaviour

| From | Event | Result |
|---|---|---|
| — | create, no pin | `Pending`, then `Ready` once the sandbox answers; `Deployed=True/SandboxCreated`, `imageDigest` recorded. |
| — | create, pin set | Adopts the sandbox (`SandboxAdopted`) if it is unmarked or ours; a foreign or unmarked same-name sandbox without a pin is a `SandboxCollision`. |
| `Ready` | gateway unreachable | `GatewayReachable=False`; `phase`, `Deployed` and `Ready` keep their last values. |
| `Ready` | credential rejected | `GatewayUnauthenticated`, retry in 30 s, then `True` again after renewal. |
| `Ready` | pinned sandbox missing | `Deployed=False`, `Ready=False`, `SandboxNotFound`, phase `Degraded`. Nothing is created. |
| `Ready` | sandbox missing, no pin | Recreated with the same image, policy and environment; the runtime password Secret is reused, not rotated. |
| `Ready` | second workspace claims the sandbox | both `Ready=False`, `DuplicateClaim`, phase `Degraded`. |
| `Ready` | exposure declared | `Expose` through the gateway, then `HTTPRoute` and `BackendTrafficPolicy` applied in the gateway namespace: `Exposed=True/ExposureReady`. A route failure keeps the sandbox and reports `RouteNotApplied`. |
| `Ready` | pairing requested | `k8s-pair` runs in the sandbox; the URL lands in `joczbox-pairing-<name>` with `refreshed-at` and `expires-at` (five minutes). Never written on a timer, because each link is single-use. |
| any | delete without confirmation | `Ready=False/DeleteConfirmationRequired`; nothing is removed. |
| any | gateway namespace changes | The route objects are deleted from the previous gateway namespace and applied in the new one. |
| any | pin changes with `confirm-move` | Adoption switches to the new sandbox; the previous sandbox is left running and is not deleted (a live move is out of scope). |
| any | delete with confirmation | Service withdrawn, sandbox deleted through the gateway and verified gone, route objects, pairing Secret and pull grant removed, finalizer released. |
| adopted | delete with confirmation | No finalizer, so nothing is deleted: the sandbox and its storage stay. |

## Known limitations (v1alpha1)

- Image and policy changes are create-time inputs; a running sandbox is not
  recreated or re-policied (plan 0003).
- A confirmed pin change switches adoption and leaves the previous sandbox
  running; there is no live-move operation.
- Changing `exposure.serviceName` does not withdraw the previous gateway
  service.
- A `mode: none` workspace still issues idempotent `Delete` calls for its route
  objects each resync when they are already absent (no state change, not a
  gateway write).

## Example

```yaml
apiVersion: joczbox.kieley.io/v1alpha1
kind: Workspace
metadata:
  name: joczbox
  namespace: joczbox
spec:
  org: github.com/joczbox
  sandbox:
    name: sandbox-1
  exposure:
    mode: service
    port: 15000
  secrets:
    runtime: joczbox-runtime
```

## Seed and publish state

Each workspace reports two extra conditions:

| Condition | Meaning |
|---|---|
| `Seeded` | The declared repositories and layout are present at the declared revisions (`Seeded`, `SeedSkipped`, `SeedInProgress`, `SeedPartial`, `SeedFailed`). |
| `Published` | The latest publish request completed (`Published`, `PublishSkipped`, `PublishInProgress`, `PublishRefused`, `PublishFailed`). |

`status.seed.repos[]` records the commit materialised and the default branch
observed at seed time; `status.publish` records the request (the annotation
value, also the single-flight key), the target, the derived base branch, the
Job, the PR URL and any failure reason.
