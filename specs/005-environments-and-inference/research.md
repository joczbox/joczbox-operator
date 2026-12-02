# Research: environments and inference classes

Decisions taken before implementation, with the evidence behind each. Numbering
continues the project's pattern; spec 004 used R1–R14.

## R1 — Two namespaces on one cluster, one gateway

- **Decision**: development and the production-ish installation are two
  namespaces (`joczbox-dev`, `joczbox-prod`) on one cluster, sharing one gateway
  and one CRD. A second gateway stays one `--gateway-name` away; a second cluster
  is not built.
- **Rationale**: the operator is namespaced by construction — cache, RBAC,
  Secrets and watched Workspaces are all scoped by `--namespace`. The only shared
  risk is the cluster-scoped CRD, which R6 addresses with a gate. A second
  gateway adds a credential domain to operate without removing that risk.
- **Consequence**: both installations' sandboxes live in the gateway's single
  `default` OpenShell workspace, so names must be unique across installations
  (R8).

## R2 — `spec.inference` is a first-class field

- **Decision**: a workspace declares `spec.inference: local | remote`. It is not
  inferred from `spec.providers`, and it is distinct from `spec.mode`.
- **Rationale**: it gives validation something to enforce (R3), the image
  something to select a model from (R4), and it survives a provider rename. An
  inference class derived from a provider list would have to be re-derived
  whenever the allowlist changed.
- **Consequence**: `spec.providers` keeps its current meaning (extra providers a
  workspace wants) but the two inference providers are no longer declared there.

## R3 — Allowlist, and no deployment-wide default provider

- **Decision**: `--allowed-inference-providers` (default
  `local-llm,remote-rh-enmaas`) bounds the inference providers a workspace may
  end up with; `--require-inference` (empty, `local`, or `remote`) locks an
  installation. Non-inference providers (`github-ro`, `forgejo`, …) are not
  constrained, so existing specs keep working. The deployment-wide `--provider` default is dropped from the
  example deployment so the spec decides, but the flag keeps working for
  installations that want a forced extra provider.
- **Rationale**: `ResolveProviders` is an add-only union by design, which is
  right for a credential the platform requires and wrong for a choice the
  workspace must make. An allowlist is the smallest mechanism that keeps "only
  these two providers" true while letting the workspace choose.
- **Consequence**: a workspace that declares no class stays unclassified and is
  treated as remote for backward compatibility (R10).

## R4 — The class reaches the image through the sandbox environment

- **Decision**: the operator sets `JOCZBOX_INFERENCE=local|remote` in
  `CreateSpec.Environment`. The image maps it to a model: `local` selects
  `lab/$OPENCODE_LLM_MODEL`, `remote` selects `hosted/<model>` (default
  `hosted/rits/deepseek-ai/DeepSeek-V4.1-Flash-1017`). The task runner reads the same value instead of
  hardcoding `hosted/…`; `TASK_MODEL` remains the escape hatch for a specific
  model.
- **Rationale**: the sandbox environment is the only per-sandbox channel the
  operator has; it already carries the runtime password and the web origin. A
  contract file would be overkill for one enum.
- **Consequence**: an image-side change is required, and the task runner's
  hardcoded model becomes a lookup. Both are covered by the image contract test.

## R5 — The class is immutable once a sandbox exists

- **Decision**: changing `spec.inference` on a workspace with a live sandbox is
  refused with a condition naming the recreate path; it is not applied to the
  running sandbox.
- **Rationale**: provider attachment happens at create, and an attached provider
  cannot be removed (add-only union). Re-pointing a running sandbox would leave a
  provider behind that the new class forbids — the exact failure the feature
  prevents.
- **Consequence**: switching class means a new sandbox, which is data loss; the
  operator says so rather than doing it silently.

## R6 — A CRD compatibility gate in CI

- **Decision**: CI fails a schema change that removes a property, changes a
  property's type, adds a required property, or adds a default to a nested
  optional property. The gate runs on the CRD generated from `api/`.
- **Rationale**: the CRD is the one object every installation shares. An
  installation pinned to an older operator must keep reconciling after
  development upgrades the schema. The nested-default rule is not theoretical:
  a default on `task.timeoutSeconds` materialised an empty task block and failed
  53 envtests at once.
- **Consequence**: a genuinely breaking schema change needs a new API version
  (`v1beta1`), not an edit to `v1alpha1`.

## R7 — A release manifest per installation state

- **Decision**: each release is one checked-in file naming the operator, sandbox
  and publish digests, the CRD API version and the contract versions. The
  install procedure applies CRD (additive) → operator image → job image →
  verify, and is idempotent.
- **Rationale**: tags describe source; digests describe what runs. A
  production-ish installation needs the second, and an idempotent apply means a
  re-run is safe during a maintenance window.
- **Consequence**: a rollout is a manifest change plus an apply; no new
  controller logic.

## R8 — Naming convention for the shared gateway workspace

- **Decision**: workspace names carry an environment and shape prefix
  (`d-int-loc`, `p-tsk-rem`), documented and validated with a warning above a
  threshold; sandbox names equal workspace names and must stay within 19
  characters.
- **Rationale**: the gateway has one OpenShell workspace, so two installations
  share a name space. A collision is refused at create, which is safe but
  confusing; the convention prevents it.
- **Consequence**: the operator does not enforce a prefix (names are free-form);
  it documents the convention and warns on length.

## R9 — The class is visible in status

- **Decision**: `status.inference` reports the class the sandbox actually runs
  (empty for a workspace created before this feature).
- **Rationale**: "which model is this workspace allowed to use" must be
  answerable from the resource, not from the image or the provider list.
- **Consequence**: one more status field, additive.

## R10 — An unclassified workspace is local

- **Decision**: a workspace with no `spec.inference` is treated as **local**, not
  remote. `status.inference` reports the effective class and the workspace
  carries an `InferenceImplicit` warning; the spec stays empty.
- **Rationale**: local inference cannot leak work off the lab host. Making that
  the default means a missing declaration errs toward privacy and costs speed,
  which is the right direction for an unattended default. The image's own default
  model (`lab/…`) already matches.
- **Consequence**: a workspace that wants hosted inference must say so. Declaring
  `remote` on an unclassified workspace that already has a sandbox is a class
  change and is refused; it needs a new sandbox. The two workspaces that existed
  at the release candidate were deleted rather than migrated, which is why this
  default is safe to take now.
- **Consequence for the lock**: `--require-inference=local` accepts unclassified
  (it is local) and refuses only an explicit `remote`; `--require-inference=remote`
  refuses unclassified.

## R11 — Provider names, and renaming the hosted one

- **Decision**: the two inference providers are `local-llm` and
  `remote-rh-enmaas`. The gateway currently defines the hosted provider as
  `enmaas`; it is renamed (or a second provider with the same profile is created
  and the old one retired) as a site step, before any workspace declares
  `remote`. The provider keeps injecting `ENMAAS_API_KEY`, so the image needs no
  change beyond its comments.
- **Rationale**: the name should say which remote it is. A bare `enmaas` does not
  distinguish it from a future second remote, and the allowlist is the place
  where that distinction matters.
- **Migration order**: create/rename on the gateway → update
  `--provider` in the installation → update the workspaces that name it. The
  add-only union means the old name keeps working until it is removed from the
  deployment and the specs, so the switch is not atomic.

## R12 — Egress is documented by role and port, never by address

- **Decision**: the spec and docs name the egress each class needs by role and
  port — the model API, the image-model port and the embeddings port for
  `local-llm`; HTTPS for `remote-rh-enmaas`, supplied by the provider's L7 rule.
  The addresses live in the installation's policy profile and provider
  definition, both site-side.
- **Rationale**: a provider is only usable when its egress is granted, and that
  is the part that is easy to forget. The addresses are not needed to understand
  the requirement, and the endpoint must never enter the public history — it does
  not today (zero occurrences in either repository's tree or history).
- **Consequence**: the quickstart points at the policy profile for the concrete
  values; the repository stays free of them.

## R13 — Status carries the attached providers

- **Decision**: `status.providers` is the sorted list of providers the sandbox
  actually carries, alongside `status.inference`.
- **Rationale**: the class says what was asked for; the list says what is
  attached, which is what a credential or egress problem is diagnosed from.
  Attach is asynchronous (it converges an adopted sandbox), so the two can differ.
- **Consequence**: two additive status fields; the list is bounded by the
  existing 16-provider maximum.

## R14 — Inference providers are recreated per scope from joczbox profiles

- **Evidence** (gateway `default` scope, 2026-12-02):
  - `local-llm` is an instance of the `fullsend-local-llm` profile, which is
    `category=Inference` but **`inference=false`**, declares the lab model port and
    carries no credential.
  - `enmaas` is an instance of the `enmaas` profile: `inference=true`, credential
    `ENMAAS_API_KEY` (secret, stable placeholder), endpoint on port 443.
  - Profiles and provider instances are both `scope=workspace`, and a provider is
    created from a profile by name — there is no rename.
- **Decision**: both classes are served by **joczbox-owned profiles**
  (`joczbox-local-llm`, `joczbox-remote-rh-enmaas`), each declaring the endpoint,
  ports, binaries and credentials the class needs, with instances named
  `local-llm` and `remote-rh-enmaas`. `remote-rh-enmaas` is created new; `enmaas`
  is retired once it is in use. The fullsend-flavoured `local-llm` instance is
  replaced by one created from the joczbox profile, so the class does not inherit
  a profile that does not describe it.
- **Rationale**: the provider name is part of the allowlist contract, and its
  profile decides which endpoint is reachable and how the credential is injected.
  A local class built on a profile marked `inference=false` is exactly the kind of
  drift that reads as "works until it does not".
- **Bootstrap, not operator, creates providers**: creating one needs the
  credential value; the operator must not read it. The operator checks existence
  through `Providers().Get` (read-only) and reports a condition.
- **Consequence**: the repository carries **placeholder** profile files, in the
  same style as `forgejo-push-profile.yaml`; a site overlay supplies the real
  endpoints, so no address enters the public history.
- **Probe result (2026-12-02)**: the operator identity holds no workspace admin
  role — `profile import`, `provider create` and `provider delete` are refused
  with "workspace role 'admin' required in workspace 'default'", while
  `profile list` and `provider list` succeed. Creating a provider therefore
  cannot be an operator responsibility, which confirms the bootstrap split; the
  operator's `Providers().Get` preflight is the most it may do.
- **What the probe did establish**: several `category=Inference` profiles already
  coexist in one scope (`fullsend-local-llm` and `enmaas`), so the category is
  not exclusive. The `InferenceCapable` flag is per-profile metadata
  (`ProviderProfile.InferenceCapable`), not a pointer to "the" inference provider.
- **Probe result, part two (2026-12-02, run as a workspace admin)**: two
  profiles imported with `Inference capable: true`, and a provider created from
  each in the same scope. Both registered, both described as inference capable,
  both deleted afterwards with no leftovers. **The flag is not exclusive.**
- **Consequence**: `joczbox-local-llm` may be marked inference capable like the
  remote profile, so both classes describe themselves the same way. Nothing about
  the environment, gateway, scope or namespacing split changes: the split rests
  on one provider *attached* per sandbox, which the workspace spec chooses.

## R15 — A sandbox name longer than 19 characters is rejected

- **Decision**: validation fails a workspace whose resolved sandbox name exceeds
  the gateway's 19-character limit, with a reason naming the limit. The name is
  never truncated.
- **Rationale**: `ResolveSandboxName` returns the workspace name verbatim, so a
  long name reaches the gateway and fails late, or collides in the shared scope.
  Truncating would make the sandbox name differ from the workspace name and two
  workspaces could converge on one sandbox — the collision the naming convention
  exists to prevent.
- **Consequence**: this is new validation for every mode; the names in use are
  well under the limit.

## R16 — The remote credential lives outside the operator's namespace

- **Evidence**: the operator's Role grants `create, delete, get, list, patch,
  update, watch` on `secrets` with no `resourceNames`, scoped to `joczbox`. A
  namespace-scoped `list`/`watch` cannot be name-restricted, so **any Secret in
  `joczbox` is readable by the operator** — including the Forgejo write token
  today. The cached client uses an informer for `get` on Secrets, which is why
  `list`/`watch` are effectively required at the moment.
- **Decision**: the credential lives in **`joczbox-bootstrap/joczbox-enmaas`**
  (key `ENMAAS_API_KEY`); `hack/bootstrap-providers.sh` reads it as the admin and
  creates or refreshes `remote-rh-enmaas`. The operator has no RoleBinding or
  ClusterRole that reaches that namespace, so it can neither enumerate nor fetch
  the value. The script defaults to the Secret and accepts `--from-env` only as an
  explicit opt-in; it never falls back silently.
- **Rationale**: storing the value preserves repeatability and rotation, which is
  the whole reason to store it. Keeping it out of `joczbox` means the operator's
  blast radius does not grow: it never needs the key, only the provider name.
- **Consequence**: the bootstrap creates the namespace if missing; a guardrail
  test asserts the deploy bundle grants the operator no access to it; rotation
  updates the Secret and re-runs the bootstrap. The value is never written to a
  manifest or a commit, and the script refuses to print it.
- **Follow-up (not this increment)**: move the operator's two cached Secret reads
  to `APIReader` so the Role can drop `list`/`watch`, shrinking the surface for
  every Secret in `joczbox`. That is a code change with its own test, recorded in
  plan 0006.

## R17 — Egress comes from the class profile, not the base policy

- **Decision**: `joczbox-sandbox-policy` no longer grants the lab host. The
  `joczbox-local-llm` profile grants the model, image-model and embedding ports;
  `joczbox-remote-rh-enmaas` grants the hosted endpoint and the embedding port
  only.
- **Rationale**: a base policy that grants the lab to every sandbox makes the
  class nominal — a remote workspace could reach the lab model even though it
  carries no local provider. Putting each class's egress where its credential and
  model already live makes the boundary real, and it is the same mechanism the
  forge provider already uses.
- **Dewey**: embeddings (port 11434) stay on the installation's lab host in every
  class, because dewey runs inside the sandbox regardless of inference. Both
  profiles therefore carry that port; only the local profile carries the model
  (8080) and image-model (8090) ports.
- **Consequence**: a sandbox created before this change keeps the policy it was
  built with; new sandboxes get the class policy. The installation checklist
  covers the profile, and a guardrail asserts the port sets.
