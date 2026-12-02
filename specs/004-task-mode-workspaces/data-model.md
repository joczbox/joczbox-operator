# Phase 1 Data Model: Task-mode workspaces

## Entities

### TaskSpec (inside `Workspace.spec`)

| Field | Type | Required | Rules |
|---|---|---|---|
| `repo` | string | yes | 1–63 chars, must match a `spec.seed.repos[].name`; same pattern as `SeedRepo.Name` |
| `change` | string | yes | 1–63 chars, lowercase kebab-case (`^[a-z0-9]+(-[a-z0-9]+)*$`); derives `branch = opsx/<change>` and `specPath = openspec/changes/<change>` |
| `timeoutSeconds` | int32 | no | 60–7200, default 1800; bounds the agent run |

Rejected/absent by design: `branch` and `ref` (derived from `change`), `base`
(observed at seed time), and any free-form objective.

### TaskStatus (inside `Workspace.status`)

| Field | Type | Meaning |
|---|---|---|
| `phase` | enum | `Pending`, `Running`, `Succeeded`, `NoChanges`, `Failed`, `TimedOut` |
| `reason` | string | terminal reason code when not successful: `AgentFailed`, `ModelUnavailable`, `MissingChange`, `InvalidResult`, `PublishRefused`, `RetryRefused`, `TimedOut` |
| `attempt` | int32 | 1-based; incremented only by an accepted retry, persisted before the run starts |
| `startedAt` / `finishedAt` | timestamp | attempt window |
| `commit` | string | SHA committed on the change branch, empty until committed |
| `payloadHash` | string | `sha256:` of the payload actually written, so a stale payload is detectable |
| `retryToken` | string | the `task-retry` value that started the current attempt; a reconcile with the same token is a no-op |
| `message` | string | human-readable, redacted, ≤ 512 chars |

Conditions added: `TaskRunning`, `TaskSucceeded`, `TaskFailed`, `NoChanges`,
each with `observedGeneration`. The pull-request URL remains owned by
`status.publish` and is **not** duplicated here.

### Annotations

| Annotation | Applies to | Meaning |
|---|---|---|
| `joczbox.kieley.io/task-retry` | task workspaces | A new value asks the terminal task to run again: reset the work tree, increment the attempt, re-run. Refused at attempt 4. |
| `joczbox.kieley.io/publish-retry` | any workspace | A new value re-publishes a **failed or refused** publish. A `Succeeded` publish is final. |

### Documents exchanged with the sandbox

| Document | Path | Direction | Schema |
|---|---|---|---|
| Payload | `/sandbox/task/payload.json` | operator → sandbox | `joczbox.task/v1` |
| Attempt token | `/sandbox/task/attempt` | operator → sandbox | decimal attempt number, written before the payload |
| Result | `/sandbox/task/result.json` | sandbox → operator | `joczbox.task-result/v1` |

Schemas are in `contracts/`. The payload is written **after** seeding and after
the change directory is verified; the result is written atomically after every
attempt.

## State transitions

| From | Trigger | To | Notes |
|---|---|---|---|
| *(none)* | task workspace validated, seed not ready | `Pending` | waits for `Seeded=True` |
| `Pending` | seed ready, payload uploaded | `Running` | attempt 1 |
| `Running` | result: exit 0, commit created | `Succeeded` | publish may now start |
| `Running` | result: exit 0, empty work tree | `NoChanges` | terminal, no publish |
| `Running` | deadline exceeded | `TimedOut` | terminal unless retried |
| `Running` | result: model unavailable | `Failed(ModelUnavailable)` | terminal unless retried |
| `Running` | result: other non-zero | `Failed(AgentFailed)` | terminal unless retried |
| `Running` | result: unreadable or unknown version | `Failed(InvalidResult)` | terminal at once; waiting cannot fix a bad document |
| `Running` | result: change directory absent (`missing-change`) | `Failed(MissingChange)` | terminal unless retried |
| `Succeeded` | publish refused | `Failed(PublishRefused)` | retry via `publish-retry` (no agent re-run) |
| `Succeeded` | publish succeeded | `Succeeded` + `Published=True` | terminal |
| `Failed` / `TimedOut` | `task-retry` with a new token, attempt < 4 | `Running` | work tree reset, attempt+1; the previous publish record is cleared |
| `Failed` / `TimedOut` | `task-retry` with a new token, attempt = 4 | `Failed` | `RetryRefused`, terminal, message names the cap |
| terminal | task reaches a terminal phase | terminal | a repeated reconcile must not re-run the agent |

## Validation rules

1. `mode: interactive` (or empty) rejects any non-empty `spec.task`
   (`reflect.DeepEqual(task, TaskSpec{})`).
2. `mode: task` requires `repo` and `change`; `repo` must name a seeded
   repository; `change` must match the pattern above.
3. `mode: task` in a read-only deployment (no writer) is refused with a
   condition — never half-run.
4. The change directory must exist on the seeded revision before the payload is
   written; otherwise `Failed(Invalid)` naming the missing change.
5. `attempt` never exceeds 4 (initial + three retries); a retry request at the
   cap is refused without touching the sandbox.
6. A result whose `schema` is not `joczbox.task-result/v1`, or whose `attempt`
   does not match the current attempt, is ignored as stale; a missing result past
   the deadline is `TimedOut`.

## Relationships

```text
Workspace 1 ── 1 TaskSpec            (only when mode: task)
Workspace 1 ── 1 TaskStatus          (current attempt; history stays in events/logs)
Workspace 1 ── 1 PublishStatus       (existing; owns the pull-request URL)
TaskStatus.commit ──▶ PublishStatus  (publish publishes exactly this commit)
```
