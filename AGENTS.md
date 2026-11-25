# AGENTS.md — joczbox-operator

Kubernetes operator for joczbox workspaces on OKD/OpenShell. Product context,
the migration ladder and the architecture decisions live in
`joczbox-image/docs/` (`operator-migration.md`, `operator-s0-requirements.md`,
`reference-operator-review.md`, `operator-relay-identity.md`,
`operator-agent-sandbox-impact.md`).

The current increment is `specs/001-workspace-operator-s0/` — **read-only S0**:
report workspace state, never mutate. Later increments add writes.

## Non-negotiable rules for S0

1. **Read-only by construction.** No write verbs in RBAC beyond the status
   subresource, no finalizers, no gateway write calls, no `client.Apply` of
   workload objects. The `Gateway` interface exposes reads only; a test asserts
   it.

   **Namespaced by construction.** One project namespace, a `Role` and a
   `RoleBinding` — never a `ClusterRole`/`ClusterRoleBinding`, never a
   cluster-scoped object in the deploy bundle (CRDs are install-time only). The
   manager cache is scoped to the same namespace. Tests assert all of it.
2. **OpenShell owns the `Sandbox` CR** (`agents.x-k8s.io/v1beta1`). S0 is
   contained to one namespace, so it does not even read that CR (it lives in the
   gateway's namespace): sandbox state comes from the gateway API. Never create,
   patch or delete it, and never widen the Role to reach it. Same for gateway
   service exposure and policy.
3. **No secrets in status, events, logs or fixtures.** Credential values never
   leave `internal/hypershell`; status carries names and versions only.
4. **Fail closed.** Zero or multiple gateway matches, an empty discovery result,
   or unparseable API output must yield a condition — never a partial
   configuration.
5. **Cross-namespace access is network and credentials, not RBAC.** hypershell
   and the OpenShell gateway are APIs; the operator holds no permission in their
   namespaces. The only Kubernetes object outside the project namespace is the
   agent-sandbox `Sandbox`, which S0 does not read; its opt-in grant in
   `config/cross-namespace/` is `get`-only, namespaced, and must stay out of
   every deploy target. No `ClusterRole` or `ClusterRoleBinding`, ever, without
   an explicit decision recorded here.
6. **No CRD deletion or re-apply.** Upgrading or removing the agent-sandbox
   CRDs previously garbage-collected a live workspace.

## Conventions (from the reference operator)

- kubebuilder v4 layout: root `main.go`, `api/<group>/<version>`, controller
  package, `config/` kustomize, generated `bundle/` later.
- Owner references set before create; `Owns()` watches per child; fixed apply
  order for owned resources.
- **Error taxonomy**: `ValidationError` (terminal until generation changes) vs
  `TransientError` (retry with backoff), both carrying a `ConditionReason`.
- **Status model**: `Valid` / `Deployed` / `Ready` with `observedGeneration`,
  plus `GatewayReachable`; `status.boundSpec` firewall so a bad spec never
  disturbs a running sandbox.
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

Task list: `specs/001-workspace-operator-s0/tasks.md` (T001…T048). Work in
order; tests before implementation within a user story; commit per task or
logical group.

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
