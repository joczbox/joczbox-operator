# Feature Specification: Environments and inference classes

**Feature Branch**: `005-environments-and-inference`

**Created**: 2026-12-02

**Status**: Implemented in `v0.2.0-rc.0`

**Input**: User description: "Split daily development from a pinned, production-ish installation, and let every workspace declare whether it may use local or hosted inference. The only allowed providers are local-llm and enmaas. Interactive and task workspaces must both work on either class."

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Declare the inference class of a workspace (Priority: P1)

An operator declares a workspace that may only use local inference. The platform
attaches the local provider and nothing else, and the sandbox runs the model that
provider serves. The hosted endpoint is unreachable from inside that sandbox, and
the workspace reports which class it is.

**Why this priority**: This is the feature. It turns a deployment-wide decision
into a per-workspace one, which is what makes the four workload shapes possible.

**Independent Test**: Create a workspace declaring local inference in an
installation that permits both classes. Confirm the sandbox carries only the
local provider, that the hosted endpoint is unreachable from it, and that a
hosted-class workspace in the same namespace behaves the opposite way.

**Acceptance Scenarios**:

1. **Given** an installation that permits both classes, **When** a workspace
   declares local inference, **Then** its sandbox carries the local provider
   only and cannot reach the hosted endpoint.
2. **Given** the same installation, **When** a workspace declares remote
   inference, **Then** its sandbox carries the hosted provider only and cannot
   reach the lab endpoints.
3. **Given** a workspace declaring a class, **When** its status is read, **Then**
   the declared class is visible.

---

### User Story 2 - Run either mode on either class (Priority: P1)

`interactive` and `task` workspaces behave identically apart from the model they
run on. A task workspace using local inference completes the same payload/result
flow, produces the same commit and publishes the same kind of pull request as one
using hosted inference.

**Why this priority**: The two axes must be independent. If a class only worked
in one mode, the matrix would collapse to two shapes and the split would be
pointless.

**Independent Test**: Declare the same OpenSpec change as a task workspace on
each class and confirm both reach a finished run with a commit, differing only in
the model recorded in the payload and in the provider attached.

**Acceptance Scenarios**:

1. **Given** a task workspace declaring local inference, **When** it runs,
   **Then** the agent uses the local model and the flow completes as for hosted.
2. **Given** an interactive workspace declaring local inference, **When** it
   starts, **Then** the default model is the local one and the hosted provider is
   absent.
3. **Given** any workspace, **When** its class changes in the spec, **Then** the
   change is refused or requires a new sandbox; the running sandbox is never
   silently re-pointed.

---

### User Story 3 - Pin a production-ish installation (Priority: P2)

An operator applies a release manifest to a second namespace. The installation
runs exactly the digests the manifest names and keeps doing so while development
moves on. Updating it is a decision, not a side effect of a development release.

**Why this priority**: This is what makes the environment "production-ish": the
software is identical, the pinning is not.

**Independent Test**: Apply the manifest to the production namespace twice; the
second apply changes nothing. Then merge and release a development change; the
production namespace still reports the pinned digests.

**Acceptance Scenarios**:

1. **Given** a release manifest, **When** it is applied to the production
   namespace, **Then** the operator, sandbox and publish images are exactly the
   named digests.
2. **Given** the same manifest re-applied, **Then** no object changes.
3. **Given** a development release, **Then** the production namespace is
   untouched until its manifest is updated.

---

### User Story 4 - Refuse a provider the installation does not allow (Priority: P2)

A workspace names a provider outside the installation's allowlist, or a class the
installation forbids. It is rejected with a validation condition and no sandbox
is created.

**Why this priority**: The allowlist is the mechanism that keeps "only these two
providers" true, and a lock is only useful if it fails closed.

**Independent Test**: Declare a workspace naming an unlisted provider in a
two-class installation, and a remote-class workspace in a local-only
installation. Both report `Valid=False` with a reason naming the rule, and no
sandbox appears in the gateway.

**Acceptance Scenarios**:

1. **Given** an allowlist of `local-llm,remote-rh-enmaas`, **When** a workspace
   names `some-other-provider`, **Then** it is invalid and no sandbox exists.
2. **Given** an installation deployed with `--require-inference=local`, **When**
   a workspace declares remote inference, **Then** it is invalid and no sandbox
   exists.
3. **Given** a provider name the gateway does not define, **When** it is
   attached, **Then** the failure is reported on the workspace rather than
   leaving a half-configured sandbox.

---

### Edge Cases

- A manifest that names a digest the registry no longer serves: the rollout is
  refused and the previous deployment keeps running.
- Two installations on one gateway with the same workspace name: names collide in
  the gateway's single scope; the naming convention must prevent it before the
  create is attempted.
- A workspace whose declared class needs a provider the gateway has not been
  given: invalid at validation time if the name is unlisted, or a condition at
  attach time if the gateway rejects it.
- A CRD upgraded by development while production runs an older operator: the
  production operator must keep reconciling; an additive change is safe, a
  removed field is not.
- A sandbox created before this feature exists (no class recorded): it is left
  alone and reported as unclassified rather than recreated.

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001**: A workspace MAY declare its inference class as `local` or
  `remote`. **When it declares none, the platform MUST treat it as `local`** — the
  privacy-preserving default — and MUST report that effective class in status.
  The effective class MUST be immutable once a sandbox exists, because provider
  attachment is a create-time property.
- **FR-002**: The platform MUST attach the provider matching the effective class
  and MUST NOT attach the other inference provider.
- **FR-003**: The installation MUST define the allowed **inference** provider
  names, defaulting to `local-llm` and `remote-rh-enmaas`. A workspace naming an
  unlisted inference provider — or declaring a class whose provider is not
  allowlisted — MUST be rejected with `Valid=False` before any sandbox exists.
  The allowlist does not constrain providers that are not inference providers.
- **FR-004**: The declared class MUST reach the sandbox so the image selects the
  matching model. A sandbox MUST NOT run a model whose provider it does not
  carry.
- **FR-005**: `interactive` and `task` MUST both support both classes; no other
  behaviour may differ by class.
- **FR-006**: An installation MAY require one class. The lock compares the
  **effective** class, so a local-only installation accepts an unclassified
  workspace (which is local) and rejects one that declares `remote`; a
  remote-only installation rejects an unclassified workspace.
- **FR-007**: Each installation MUST be reproducible from a release manifest
  naming the operator, sandbox and publish digests and the contract versions.
- **FR-008**: A development CRD upgrade MUST NOT break a pinned operator. The
  schema MUST remain additive, and a gate MUST fail a change that removes a
  property, changes a type, adds a required property, or sets a default on a
  nested optional property.
- **FR-009**: Two installations MUST be able to share a cluster, a gateway and a
  CRD without colliding sandbox names. The naming convention that guarantees it
  MUST be documented and validated.
- **FR-010**: A provider the gateway rejects MUST surface as a condition on the
  workspace, never as a partially attached sandbox.
- **FR-011**: Status MUST report the effective class (`status.inference`) and the
  providers the sandbox actually carries (`status.providers`), so an operator can
  answer "which model may this workspace use, and what is attached" without
  reading the image or the gateway. A class the platform had to infer MUST be
  marked as inferred (`InferenceImplicit`), so nobody believes a workspace runs
  remote when it does not.
- **FR-014**: A workspace whose resolved sandbox name exceeds the gateway's
  19-character limit MUST be rejected with `Valid=False` and a reason naming the
  limit. The platform MUST NOT truncate the name silently.
- **FR-012**: The inference providers MUST be named `local-llm` and
  `remote-rh-enmaas`, each created from a profile that declares its own endpoint,
  ports, binaries and credentials. The egress each class requires MUST be
  documented by role and port, and the provider endpoints MUST NOT enter the
  repository or its history.
- **FR-013**: Every OpenShell workspace scope the operator uses MUST contain the
  allowed inference providers. A missing provider, or one that does not declare
  the class's endpoint, MUST be reported as a condition before any model call,
  and MUST NOT leave a half-configured sandbox. The remote provider's credential
  MUST be restorable from a Secret by the bootstrap step, never from a value
  copied into the repository.

### Key Entities

- **Inference class**: `local` or `remote`; selects the provider and the model.
- **Provider allowlist**: installation-level set of provider names a workspace
  may name (`local-llm`, `remote-rh-enmaas`), each an instance of a joczbox
  profile that describes the class.
- **Provider profile**: the workspace-scoped definition a provider instance is
  created from (`joczbox-local-llm`, `joczbox-remote-rh-enmaas`).
- **Release manifest**: the digest tuple that defines one installation's software.
- **Installation**: one namespace, one operator deployment, one gateway binding.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: All four shapes (interactive/task × local/remote) reach a working
  sandbox from a single declaration, with no manual provider step.
- **SC-002**: A local-class sandbox cannot reach the hosted endpoint, and a
  remote-class sandbox cannot reach the lab model or image-model ports. The lab
  embedding port is shared because dewey runs locally in every class. Both are
  proven by a policy assertion rather than by inspection.
- **SC-003**: The production-ish namespace stays on its manifest digests while
  development advances, and re-applying the manifest is a no-op.
- **SC-004**: After a development CRD release, a pinned operator still reconciles
  and reports no status regression.
- **SC-005**: An unlisted provider and a locked-out class are each refused with
  `Valid=False`, and no sandbox is created.
- **SC-006**: Interactive and task workspaces differ only in model and
  provider, proven by the same assertions run for both classes.

## Assumptions

- Both inference providers are created in each scope the operator uses, from
  joczbox profiles; the operator attaches by name and does not create providers
  (creating one needs the credential). A provider is usable only when its egress
  is granted in the installation's policy profile.
- The interactive workspace's image keeps working without a declared class
  (unclassified, treated as remote for backwards compatibility) until it is
  updated.
- A second gateway or cluster remains available through existing flags but is not
  required by this feature.
- Image rollout to an existing sandbox stays out of scope (plan 0003).
