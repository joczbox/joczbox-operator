# Quickstart: validating task-mode workspaces

Five validation levels. Levels 1–3 need no cluster; level 4 proves the feature
end to end; level 5 proves nothing else moved.

Contract details live in [contracts/task-api.md](./contracts/task-api.md); the
entity and state model lives in [data-model.md](./data-model.md).

## Prerequisites

```sh
cd /wip/src/github.com/joczbox/joczbox-operator
make generate manifests          # CRD carries the new additive fields
```

A cluster run also needs the delivered publish path: the operator deployed with
`--enable-writes`, `--publish-provider`, `--publish-policy-profile`,
`--job-image`, `--gateway-listener`, and an image whose entrypoint implements the
`/sandbox/task/` contract.

## Level 1 — contract units (no cluster)

```sh
go test ./internal/task/... -count=1
```

Expected:

- `TestPayloadGolden` — the payload built for a fixed task equals
  `internal/task/testdata/task-payload.golden.json` byte for byte.
- `TestPayloadRejectsChangeName` / `TestPayloadRejectsTimeout` — schema bounds
  from `contracts/task-payload.schema.json`.
- `TestResultParsing` — valid, non-zero exit, timed out, missing file, unknown
  schema, stale attempt.
- `TestAgentExitMapping` — `0`→`Succeeded`, `124`→`TimedOut`,
  `1`+`Model unavailable`→`ModelUnavailable`, other `1`→`AgentFailed`.

## Level 2 — controller behaviour (envtest)

```sh
make test
```

Expected new cases:

- `TestValidateTaskMode` — `task` accepted; task fields rejected in
  `interactive`; a `repo` that is not seeded is rejected.
- `TestMissingChangeRejectedBeforeSandbox` — the fake runners record zero calls.
- `TestPublishWaitsForTaskCompletion` — no publish request until the task reports
  a finished run with a commit.
- `TestTaskAttemptBoundary` — attempts 1–3 retry, the fourth request is refused,
  and a repeated reconcile does not re-run.
- `TestTaskRetryRequiresNewToken` — the same token is a no-op.
- `TestTaskDeadlineFailsIndependently` — a wedged sandbox still yields
  `TimedOut` at the deadline.
- `TestDeleteRemovesPublishSandbox` — the short-lived sandbox is deleted before
  the finalizer releases.

## Level 3 — sandbox contract (image repository, stub agent)

```sh
cd /wip/src/github.com/joczbox/joczbox-image
bash images/task/test/task-payload-test.sh
```

The test puts a stub `opencode` on `PATH` and asserts:

- argv is `run <message>` with **no** `--format`,
- the process exit status is propagated into `failureKind`/`timedOut`,
- the output tail is truncated to 1 KiB and redacted,
- `result.json` is replaced atomically and carries the attempt number,
- a changed `attempt` file triggers a work-tree reset before the next run.

## Level 4 — live end to end

```sh
# 1. declare a task workspace
oc apply -f - <<'YAML'
apiVersion: joczbox.kieley.io/v1alpha1
kind: Workspace
metadata:
  name: task-demo
  namespace: joczbox
spec:
  mode: task
  org: <host>/<org>
  image: { stream: joczbox-image }
  seed:
    forgeURL: https://<forge>
    owner: <owner>
    repos: [{ name: <repo>, revision: main }]
  task: { repo: <repo>, change: <change> }
  exposure: { mode: none }
YAML

# 2. watch progress
oc get jbws task-demo -n joczbox -w
```

Expected sequence: `Pending` → `Running` → `Succeeded`, then
`status.publish.phase: Succeeded` with `prURL` set, and a pull request containing
exactly one commit on `opsx/<change>`.

```sh
oc get jbws task-demo -n joczbox -o jsonpath='{.status.task.phase} {.status.task.commit} {.status.publish.prURL}{"\n"}'
```

### Failure and retry

```sh
# force a failure, then retry
oc annotate jbws task-demo -n joczbox joczbox.kieley.io/task-retry=1 --overwrite
oc get jbws task-demo -n joczbox -o jsonpath='{.status.task.attempt} {.status.task.phase}{"\n"}'
```

Expected: attempt increments to 2 and the run repeats; after the third retry a
fourth token is refused with a message naming the cap, and the phase stays
terminal.

### Publication refusal

Point the task at a repository whose pull requests are disabled. Expected: the
task ends `Failed(PublishRefused)` with a message naming the repository setting,
and no branch is pushed.

## Level 5 — regression

```sh
cd /wip/src/github.com/joczbox/joczbox-operator
make test && make lint          # 0 issues, coverage floors hold
cd /wip/src/github.com/joczbox/joczbox-image
bash .opencode/scripts/post-check.sh
```

- An existing interactive workspace reconciles unchanged (`status`, credentials,
  exposure).
- `grep -r 'FORGEJO_TOKEN' ` on captured task fixtures finds nothing but
  placeholders.
- The publish shell tests still pass: `ok`, `pull-requests-disabled`,
  `pr-create-failed`, `existing-open`, `closed-only`.

## Cleanup

```sh
oc delete jbws task-demo -n joczbox
```

Expected: the workspace finalizer deletes the sandbox and any short-lived publish
sandbox before releasing; no `pub-<hash>` pod remains for the workspace.
