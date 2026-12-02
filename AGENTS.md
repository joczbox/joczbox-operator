# AGENTS.md — joczbox-operator

Kubernetes operator for joczbox workspaces on OKD/OpenShell. Product context,
the migration ladder and the architecture decisions live in
`joczbox-image/docs/` (`operator-migration.md`, `operator-s0-requirements.md`,
`reference-operator-review.md`, `operator-relay-identity.md`,
`operator-agent-sandbox-impact.md`).

The delivered increments are `specs/001-workspace-operator-s0/` (**read-only
S0**, delivered) and `specs/002-workspace-create-expose/` (**create, expose,
confirmation-gated delete**, delivered). Plan 0003 (policy updates, seeding,
image rollout) and 0004 (relay, OIDC user access) are next.

## Non-negotiable rules

1. **Writes are opt-in and structural.** The read `Gateway` interface has no
   write methods; `gateway.Writer` exists only when `--enable-writes` is set and
   `internal/wiring` constructs it. A deployment without it writes only the
   status subresource: no finalizers, no gateway writes, no `client.Apply` of
   workload objects. Tests assert both the read interface and the read-only
   paths.
2. **Namespaced by construction.** One project namespace with a `Role` and a
   `RoleBinding` — never a `ClusterRole`/`ClusterRoleBinding`, never a
   cluster-scoped object in the deploy bundle (CRDs are install-time only). The
   manager cache is scoped to the same namespace.
3. **OpenShell owns the `Sandbox` CR, PVC and Service** (`agents.x-k8s.io`,
   `v1`). The operator never creates, patches or deletes them through the
   Kubernetes API: every sandbox, service and storage action goes through the
   gateway write adapter. The operator holds no permission on the `Sandbox` CR.
   The only objects outside the project namespace are the exposure
   `HTTPRoute`/`BackendTrafficPolicy` in the gateway namespace, granted by
   `config/bootstrap/` (never by the operator's own Role). `delete` is granted on
   exactly `secrets` and `rolebindings` in the project namespace, for the
   credentials and pull grant the operator owns. A pinned sandbox with no
   ownership markers is adopted only with
   `joczbox.kieley.io/adopt-unmarked: "true"`; a sandbox labeled for another
   workspace or operator is never adopted.
4. **No secrets in status, events, logs or fixtures.** Credential and pairing
   values stay in Secrets and never reach status, events, logs or captured
   fixtures. Pairing links are single-use and expire in five minutes; they are
   minted on request (`joczbox.kieley.io/pair`) and never on a timer.
5. **Fail closed.** Zero or multiple gateway matches, an empty discovery result,
   or unparseable API output must yield a condition — never a partial
   configuration.
6. **Deletion is confirmation-gated and verified.** A `Workspace` the operator
   created carries the finalizer only in write mode; deletion requires
   `joczbox.kieley.io/confirm-delete: <name>`, waits for verified sandbox
   absence, and removes the route objects, pairing Secret and pull grant before
   releasing. Deleting a sandbox garbage-collects its PVC; treat it as data
   loss. An adopted workspace has no finalizer and is never deleted by the
   operator.
7. **No CRD deletion or re-apply.** Upgrading or removing the agent-sandbox
   CRDs previously garbage-collected a live workspace.

## Conventions (from the reference operator)

- kubebuilder v4 layout: `cmd/main.go`, `api/<group>/<version>`, controller
  package, `config/` kustomize, generated `bundle/` later.
- Owner references set before create; `Owns()` watches per child; fixed apply
  order for owned resources.
- **Error taxonomy**: `ValidationError` (terminal until generation changes) vs
  `TransientError` (retry with backoff), both carrying a `ConditionReason`.
- **Status model**: `Valid` / `Deployed` / `Ready` / `GatewayReachable` /
  `Exposed`, each with `observedGeneration`; `status.boundSpec` firewall so a
  bad spec never disturbs a running sandbox.
- Reconcile triggers: watch + 60 s resync + `reconcile` annotation.
- Idempotent writes; events only on condition transitions.

## Code and testing

- Go 1.26; `sigs.k8s.io/controller-runtime` v0.25.0; `k8s.io/*` v0.37.0;
  `github.com/ai-openshell/sdk-go` **v0.1.7** (pinned; upgrade only with the
  compatibility test updated).
- External systems only through `internal/gateway` and `internal/hypershell`.
  Controllers must not import the SDKs directly.
- Tests: envtest (Ginkgo/Gomega) for CRD/status behaviour, table-driven unit
  tests per behaviour, interface fakes for external clients, golden fixtures
  with a normalised parity diff.
- Coverage gate: ≥80% on new packages, 100% of error-classification branches.
- `make generate manifests`, `make test`, `make lint` must pass before a commit
  that claims a task.

## Workflow

Follow the organization AGENTS.md (`<workspace>/AGENTS.md`):
work runs in the `github.com:joczbox` zellij session, `joczbox-operator` tab,
with the shell rooted at `<workspace>`.
Worktrees are driven from this tab with `git -C <worktree>`.

**A promoted plan's implementation runs on its SpecKit feature branch, never on
`main`.** The branch is `NNN-slug`, created with
`.specify/scripts/bash/create-new-feature.sh` (the same branch name in
`joczbox-image` when the increment crosses both repositories). The specification
may be committed to `main` before the branch exists; implementation starts only
once the branch is created and checked out, and `main` moves again only by
merge.

Task list: the active spec's `specs/NNN-…/tasks.md` (currently
`specs/005-environments-and-inference/tasks.md`). Work in order; tests before
implementation within a user story; commit per task or logical group.

## Convention Packs

This repository uses convention packs scaffolded by
unbound-force. Agents MUST read the applicable pack(s)
before writing or reviewing code.

- `.opencode/uf/packs/default.md`
- `.opencode/uf/packs/severity.md`
- `.opencode/uf/packs/content.md`
- `.opencode/uf/packs/ci.md`
- `.opencode/uf/packs/review-voice.md`
- `.opencode/uf/packs/go.md`
