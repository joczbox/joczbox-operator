# Contracts: task-mode workspaces

Three interfaces change. Two are internal Go interfaces; one crosses the
operator/image boundary and is versioned.

## 1. Custom resource surface

```go
// api/v1alpha1/workspace_types.go

type TaskSpec struct {
    // Repo names a seeded repository (spec.seed.repos[].name).
    // +kubebuilder:validation:MinLength=1
    // +kubebuilder:validation:MaxLength=63
    // +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
    Repo string `json:"repo"`

    // Change is the OpenSpec change name; branch and spec path derive from it.
    // +kubebuilder:validation:MinLength=1
    // +kubebuilder:validation:MaxLength=63
    // +kubebuilder:validation:Pattern=`^[a-z0-9]+(-[a-z0-9]+)*$`
    Change string `json:"change"`

    // TimeoutSeconds bounds the agent run. No CRD default: a default on a
    // nested field materialises an otherwise-empty `task` block, which would
    // make every interactive workspace fail the "task fields in interactive
    // mode" check. The operator applies 1800 s at run time instead.
    // +kubebuilder:validation:Minimum=60
    // +kubebuilder:validation:Maximum=7200
    // +optional
    TimeoutSeconds int32 `json:"timeoutSeconds,omitempty"`
}

type TaskStatus struct {
    // +optional
    Phase string `json:"phase,omitempty"`
    // +optional
    Reason string `json:"reason,omitempty"`
    // +optional
    Attempt int32 `json:"attempt,omitempty"`
    // +optional
    StartedAt *metav1.Time `json:"startedAt,omitempty"`
    // +optional
    FinishedAt *metav1.Time `json:"finishedAt,omitempty"`
    // +optional
    Commit string `json:"commit,omitempty"`
    // +optional
    PayloadHash string `json:"payloadHash,omitempty"`
    // RetryToken is the task-retry value that started the current attempt.
    // +optional
    RetryToken string `json:"retryToken,omitempty"`
    // +optional
    Message string `json:"message,omitempty"`
}
```

`Repo` and `Change` are `+optional` in the schema because Kubernetes cannot
express "required when mode is task" across sibling fields; `validateTask`
enforces both at reconcile time and reports `Valid=False` instead.

Conditions: `TaskRunning`, `TaskSucceeded`, `TaskFailed`, `NoChanges`, each with
`observedGeneration`. The pull-request URL stays in `status.publish`.

### Annotations

| Annotation | Value | Semantics |
|---|---|---|
| `joczbox.kieley.io/task-retry` | opaque token | A token different from the recorded one restarts a **terminal** task: reset the work tree, increment the attempt, re-run. Refused at attempt 4. |
| `joczbox.kieley.io/publish-retry` | opaque token | A token different from the recorded one re-publishes a **failed or refused** publish. A `Succeeded` publish is final. |

Both are input-only: the operator reads them and never writes them.

## 2. Gateway write adapter

```go
// internal/gateway/writer.go — additions
Upload(ctx context.Context, sandbox string, localPath, remotePath string) error
Download(ctx context.Context, sandbox string, remotePath, localPath string) error
```

Implementation (`sdk_writer.go` + `transfer.go`) runs the transfer through the
gateway Exec channel:

```sh
mkdir -p <dir> && printf '%s' <base64> | base64 -d > <path>.tmp && mv <path>.tmp <path>
base64 -w0 <path>
```

The pinned SDK v0.1.7 (and v0.1.10, the newest) ships the file transport as a
stub: `defaultSSHTransport.available()` returns `false`, so `Files().Upload` and
`Files().Download` always fail with `ErrTransportNotAvailable`. Exec is the
gateway channel that works and that the publish path already uses. The
documents are small and bounded by these contracts, so the command line stays
short, and the staged write keeps a half-written payload unreadable.

`FakeWriter` gains `UploadFn`/`DownloadFn` and records `Uploads`/`Downloads`, so
controller tests assert both the paths and the payload bytes.

Failure mapping follows the existing writer: a missing transport is
`ErrUnavailable`; a bad path or sandbox is `ErrInvalid`; a missing sandbox is
`ErrNotFound`.

## 3. Operator ↔ image contract

Versioned documents under `/sandbox/task/`:

| File | Writer | Reader | Schema |
|---|---|---|---|
| `attempt` | operator | supervisor | decimal integer, written **before** the payload |
| `payload.json` | operator | supervisor | `contracts/task-payload.schema.json` |
| `result.json` | supervisor | operator | `contracts/task-result.schema.json` |

Supervisor obligations (image repository):

1. On start, if a payload exists, validate `schema`, ensure the checkout is on
   `branch`, then run the agent.
2. While the sandbox lives, watch `attempt`; a changed value means: reset the
   work tree (`git reset --hard`, `git clean -fd`), re-read the payload, run
   again.
3. Run the agent as `opencode run "<message>"` in the **default** output format
   under `timeout <timeoutSeconds>`.
4. Classify: `0` → `failureKind: none`; `124` → `timedOut: true`; otherwise
   `model-unavailable` when the output contains `Model unavailable`, else
   `agent`.
5. Write `result.json` atomically (temp file + rename), with a redacted tail
   capped at 1 KiB.
6. Never write credentials into the payload, result or log.

Operator obligations:

1. Upload the payload only after `Seeded=True` and after the change directory is
   verified.
2. Read the result with `Download`; ignore a result whose `attempt` does not
   match (stale); treat a missing result past the deadline as `TimedOut`.
3. Ignore a result with an unknown `schema` version and fail terminally with a
   message naming the unsupported version.

### Exit mapping (supervisor → result → status)

| Agent outcome | Supervisor writes | Operator records |
|---|---|---|
| exit 0, tree changed | `failureKind: none`, `commit` set | `Succeeded` |
| exit 0, tree unchanged | `failureKind: none`, empty commit | `NoChanges` |
| `timeout` fired | `timedOut: true`, `exitCode: 124` | `TimedOut` |
| fast exit 1, "Model unavailable" | `failureKind: model-unavailable` | `Failed(ModelUnavailable)` |
| any other non-zero | `failureKind: agent` | `Failed(AgentFailed)` |

### Compatibility rule

The payload and result carry their schema names; the operator refuses unknown
versions instead of guessing. Any change to either document is a new version
(`v2`), added alongside `v1` rather than replacing it.
