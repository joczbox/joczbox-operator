# Phase 0 Research: Task-mode workspaces

All unknowns from the Technical Context are resolved. Each decision records the
alternatives that were rejected and why.

## R1 — Headless agent invocation

- **Decision**: run the agent as `opencode run "<message>"` in the **default
  output format**, from the project directory inside the sandbox.
- **Rationale**: measured in a live sandbox on 2026-12-01 (opencode v2.3.2,
  lab model): a read-only prompt returned `OK` on stdout with exit 0 in 18 s.
- **Alternatives rejected**: `--format json` — the streaming request failed
  mid-response with `ECONNRESET` (status 200) against the lab endpoint and
  retried until the timeout; a command mode — the CLI exposes no `--command`
  flag, and a leading `/name` is expanded as a prompt template, not executed
  deterministically.

## R2 — Outcome classification from process exit

- **Decision**: classify as `Succeeded` (0), `TimedOut` (124 from an external
  `timeout`), `ModelUnavailable` (fast exit 1 whose output contains
  `Model unavailable`), otherwise `AgentFailed` (1).
- **Rationale**: those are the three distinct observed behaviours. A transport
  failure retries internally for ~85 s before exiting 1, so the operator's own
  deadline must be the outer bound.
- **Alternatives rejected**: parsing structured output — the JSON stream is
  unusable (R1); treating every exit 1 as retryable — a bad prompt or a broken
  change would retry three times pointlessly.

## R3 — Payload and result transport

- **Decision**: extend `gateway.Writer` with
  `Upload(ctx, sandbox, localPath, remotePath)` and
  `Download(ctx, sandbox, remotePath, localPath)`, implemented on `SDKWriter`
  with `client.Files().Upload/Download` (SDK v0.1.7), and faked in
  `FakeWriter`.
- **Rationale**: the pinned SDK already provides the file client; it keeps every
  sandbox action behind the write adapter (repository rule 3) and needs no new
  dependency or process.
- **Alternatives rejected**: `Exec` with a shell redirect — the exec channel is
  not a file API and carries quoting/streaming hazards; a Job per transfer — the
  publish gate Job pattern adds a pod, a scheduling delay and a race for every
  attempt; the `openshell` CLI inside the operator image — the operator image
  does not ship it and adding it duplicates the SDK.

## R4 — Versioned payload and result documents

- **Decision**: `joczbox.task/v1` payload and `joczbox.task-result/v1` result,
  both JSON, both carrying the attempt number; the payload also carries a
  content hash, and the result is written atomically.
- **Rationale**: the schemas are the only interface between two repositories.
  Versioning makes drift detectable; the hash makes a stale payload
  distinguishable from a re-run; atomic writes prevent a half-read result.
- **Alternatives rejected**: environment variables — no file transfer needed but
  no retry token and no size headroom; status-only exchange — the sandbox cannot
  write status.

## R5 — Readiness

- **Decision**: never gate task progress on the sandbox phase. Write the payload
  after seeding, and treat the result document plus the operator's deadline as
  the only progress signals.
- **Rationale**: a sandbox reports `Ready` up to ~36 s before its supervisor is
  serving; a phase-gated runner would race.
- **Alternatives rejected**: waiting for a readiness marker file — works, but
  adds a second marker to the contract for no benefit once the deadline exists.

## R6 — Two retry mechanisms

- **Decision**: `joczbox.kieley.io/task-retry` advances a task attempt (reset the
  work tree, increment, re-run; cap three). `joczbox.kieley.io/publish-retry`
  re-publishes a failed or refused publish and never re-runs the agent. A
  `Succeeded` publish is final. The attempt is persisted **before** the retry is
  triggered.
- **Rationale**: the two retries repair different things; conflating them
  re-runs the agent to fix a forge problem. Persisting first makes the counter
  crash-safe.
- **Alternatives rejected**: one token for both — ambiguous re-entry point;
  counting from the number of past results — the results live in the sandbox and
  can be lost.

## R7 — Sandbox naming

- **Decision**: derive the task sandbox name from a hash of workspace, change and
  attempt, and validate the result is ≤ 19 characters.
- **Rationale**: the gateway rejects names over 19 characters; publish already
  derives `pub-<hash>` this way.
- **Alternatives rejected**: `<workspace>-task-<n>` — length grows with the
  workspace name and already fails for a 19-character workspace.

## R8 — Mode guards and publish derivation

- **Decision**: relax the interactive-only guards in **both** seed and publish.
  In task mode the publish request is derived from the task (`repo:opsx/<change>`)
  rather than read from the annotation, and publish runs only once the task
  reports a finished run with a commit.
- **Rationale**: SC-001 requires no manual step, and annotations are declared
  triggers rather than operator-written state; deriving the request keeps that
  contract intact.
- **Alternatives rejected**: having the operator write the publish annotation —
  violates the documented "triggers, not state" rule and fights the watch.

## R9 — Status model

- **Decision**: add `status.task = {phase, attempt, startedAt, finishedAt,
  commit, payloadHash, message}` and conditions `TaskRunning`, `TaskSucceeded`,
  `TaskFailed`, `NoChanges`. The pull-request URL stays in `status.publish`;
  task status references it implicitly rather than duplicating it.
- **Rationale**: matches the existing `status.publish` shape, keeps one owner per
  fact, and gives every terminal outcome a place to live across restarts.
- **Alternatives rejected**: duplicating `prURL` — two sources of truth that can
  disagree.

## R10 — Commit authorship

- **Decision**: the platform commits on `opsx/<change>` with the workspace git
  identity, only when the work tree is non-empty.
- **Rationale**: the agent is not trusted to commit or to touch the remote; the
  publish gate already sanitises and validates the checkout before any push.
- **Alternatives rejected**: letting the agent commit — it would need the branch
  and identity contract and would make `NoChanges` indistinguishable from an
  agent error.

## R11 — Deadline

- **Decision**: the operator computes `startedAt + timeoutSeconds + slack`,
  requeues for that instant, and records `TimedOut` independently of the
  sandbox. The supervisor also wraps the run in `timeout` so a wedged agent does
  not outlive its budget.
- **Rationale**: the sandbox may be unreachable or the supervisor wedged; the
  operator must not depend on the thing it is supervising.
- **Alternatives rejected**: relying on the supervisor's `timeout` alone — a dead
  supervisor leaves the workspace `TaskRunning` forever.

## R12 — Lifecycle and cleanup

- **Decision**: delete the short-lived publish sandbox before releasing the
  workspace finalizer; add `observeTask(outcome, attempt, seconds)`; allow an
  optional `ttlSecondsAfterFinished` for terminal task workspaces.
- **Rationale**: the publish sandbox has no owner reference today, and a deleted
  workspace mid-publish currently orphans it; task workspaces accumulate
  otherwise.
- **Alternatives rejected**: a global reaper only — leaves a window and cannot
  distinguish stages.

## R13 — Entrypoint work lives in the image repository

- **Decision**: the payload inbox and result writer are changes to
  `joczbox-image` (`scripts/k8s-entrypoint.sh`), delivered with the operator
  change and pinned by the same image digest. The contract is tested on both
  sides: golden payload in Go, stub-`opencode` shell test in the image.
- **Rationale**: the supervisor owns process lifecycle in the sandbox; the
  operator must not exec into it.
- **Alternatives rejected**: a sidecar container — the sandbox runtime owns the
  pod template, and rule 3 forbids the operator touching it.

## R14 — Testing strategy

- **Decision**: unit tests in `internal/task` (payload, result, outcome, runner)
  with golden fixtures; envtest for the controller state machine; `FakeWriter`
  gains upload/download recording; a shell contract test in the image asserts
  the argv, exit propagation and tail truncation with a stub `opencode`; the
  publish shell tests already cover the gate/push half.
- **Rationale**: it satisfies the constitution's testability gate without a
  cluster, and `internal/task` carries the ≥ 80 % floor the repository requires.
- **Alternatives rejected**: live-only testing — slow, flaky and not reproducible
  in CI.
