# Phase 0 Research: Workspace Seed and Publish

**Feature**: `003-workspace-seed-and-publish` | **Date**: 2026-11-27

Each decision below resolves an unknown from the plan's Technical Context or
the spec's Assumptions.

## R1 — How repository content reaches the workspace

**Decision**: seed content travels cluster → sandbox as a git bundle streamed by
`openshell sandbox upload`. The operator runs a seed Job (the same vehicle as
publish) that fetches each declared repository at its revision with a read-only
use of the host-side forge credential, produces a bundle per repository, and
uploads it. The sandbox does not clone from the forge during seed.

**Rationale**: the workspace egress policy is deny-by-default and the sandbox
must not hold a forge write credential. A bundle is content-addressed by the
commit it carries, needs no registry or forge access from inside the sandbox,
and makes the "declared revision" exact: the bundle's head is the revision the
workspace reports. Running seed as a Job keeps the manager free of git and the
forge credential, mirroring the publish vehicle.

**Alternatives considered**: (a) sandbox-side `git clone` through a read-only
provider — viable as an override, but it couples seed success to forge egress
and provider availability; (b) a read-only seed PVC mounted at `/seed` — needs
gateway `allow_driver_config`, an administrative trust decision that is out of
scope for this increment; (c) baking content into the image — unsuitable for
private or per-task content.

## R2 — What makes seed idempotent

**Decision**: the operator records a per-repository content identity (the
commit the bundle was produced from) in `status.seed.repos[].revision`. A seed
whose declared revision equals the recorded one is a no-op. The layout
(AGENTS.md, `opencode.json`, worktrees) is re-applied only when its own
recorded hash differs.

**Rationale**: comparing declared revision to observed revision is stable
across retries and restarts, unlike timestamps or file mtimes. Re-applying the
layout is cheap but must not fight an agent writing files, so it is keyed to a
hash of the generated content.

**Alternatives considered**: hashing the working tree (expensive, and changes
with agent edits); always re-copying (breaks agent state and cannot be called
idempotent).

## R3 — Publish execution vehicle

**Decision**: a Kubernetes Job in the project namespace, owned by the
Workspace, created by the reconciler when the publish annotation names a new
target. The Job runs the publish toolchain (openshell CLI, git, gh, gitleaks,
pre-commit) and writes a result file; the reconciler reads the Job status and
result, updates the Workspace status, and lets the Job be garbage-collected.

**Rationale**: the manager image is deliberately minimal and holds no git/gh.
Running the toolchain in a Job gives an isolated, time-bounded, restartable
unit with its own service account and secret mount; a long push/PR sequence
never blocks a reconcile. The Job is the same shape the task-mode flow will
reuse.

**Alternatives considered**: in-manager execution (widens the manager image and
its secrets; blocks reconciles); an OpenShell sandbox for publish (the stage-3
target, but premature here because it requires the gateway provider and a
sandbox lifecycle for a short deterministic step).

## R4 — What sanitisation must remove

**Decision**: before any git read of the downloaded repo: remove `.git/hooks`,
reject absolute or escaping symlinks, disable replace refs
(`GIT_NO_REPLACE_OBJECTS`), remove `info/grafts`, and disable the commit graph
(`core.commitGraph=false`). Strip agent-added `Signed-off-by` trailers from
candidate commits.

**Rationale**: the downloaded repository is untrusted input produced by an
agent that processed untrusted content. Hooks execute on git operations;
symlinks can escape the workspace; replace refs and grafts rewrite ancestry and
would let an agent forge "already merged" or "descends from" claims; the commit
graph can mask the same. Trailers are normalised so autonomous commits are not
mistaken for human sign-off.

**Alternatives considered**: trusting `openshell sandbox download` alone (it
transfers content; it is not a repository sanitiser); scanning only the diff
(does not address ancestry forgery).

## R5 — Single-flight and replay

**Decision**: the annotation value (`example-repo:<branch>`) is recorded verbatim in
`status.publish.request`. A reconcile starts a Job only when the annotation
value differs from the recorded request and no Job for that request is active.
Re-annotating with the same value does not restart a completed publish; a new
value is a new publish.

**Rationale**: the annotation is a trigger, not state. Recording the last
handled value gives at-most-once per value without a separate lock, and matches
the existing `pair`/`confirm-delete` pattern.

**Alternatives considered**: a generation counter (loses the target); a
`status.publish.phase` lock alone (does not distinguish a retried identical
annotation).

## R6 — Credential staging

**Decision**: the seed Job reads the read-only Forgejo Secret
`joczbox-forgejo-ro` and clones with `Authorization: token`; it never gets a
write credential. The publish path is a gate Job plus a short-lived sandbox with
the `joczbox-forgejo-push` provider. The gate Job uploads a validated bundle and
the operator executes `push.sh` in the sandbox, where the gateway substitutes the
real token at egress. Neither the workspace nor the gate Job holds the write
token.

**Rationale**: the placeholder model is only available to sandbox egress, so the
delivery step must be a sandbox. Keeping the semantic gates in the gate Job means
the sandbox only carries a pre-validated bundle. The read token is used only by
the seed Job, outside the workspace.

**Alternatives considered**: a GitHub PAT host-side (superseded when the forge
moved to the in-cluster Forgejo); a raw read token in the workspace (rejected:
the workspace uses the seeded snapshot and must hold no forge credential); a
gateway provider for the seed Job (Jobs cannot attach providers).

## R7 — Removing the workspace credential

**Decision**: the create path no longer injects `GH_TOKEN` or any forge token.
The workspace uses the seeded snapshot and the sealed/read-only layout; the seed
Job and the provider hold the only credentials, both outside the workspace.

**Rationale**: the source is the in-cluster Forgejo, not GitHub; the workspace
does not need a GitHub token, and a raw PAT is the exact exfiltration risk this
feature exists to remove. The seed Job has the read-only token; the provider has
the write token.

**Alternatives considered**: keeping the PAT (rejected: raw credential in the
workspace); attaching the fullsend `github-ro` provider (not needed for the
Forgejo source, and the existing profiles are uninspected REST providers); a
raw read-token file in the workspace (rejected: not a placeholder).

## R8 — Purpose on the CRD

**Decision**: add `spec.mode` (`interactive` | `task`, default `interactive`)
and resolve it to an internal profile (default image stream, command, policy,
providers, exposure, restart, lifecycle, stages). `task` is rejected until
implemented.

**Rationale**: purpose determines access and lifecycle, which an image cannot.
A single validated profile avoids unsafe field combinations while keeping the
per-object overrides that are safe (`image`, `policyProfile`, `providers`).

**Alternatives considered**: a second CRD now (premature; the task flow has no
inputs yet); image-per-purpose (does not enforce access or lifecycle).

## R9 — Verification strategy

**Decision**: envtest for mode validation, annotation handling, single-flight
and status transitions; pure-function unit tests for seed planning,
sanitisation and the publish gates; a fake Job runner interface so the
reconciler never needs a cluster to test; a live runbook that exercises a real
seed and a real publish, including each refusal case.

**Rationale**: the operator's existing conventions are envtest + table tests +
fakes; the publish gates are the security-critical part and must be pure and
exhaustively tested.

**Alternatives considered**: end-to-end-only testing (slow, and the gates need
case-by-case coverage); mocking git/gh (hides the real argument handling).
