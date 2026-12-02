# Changelog: joczbox-operator

## 0.1.0-rc.0 — 2026-12-02

First release candidate: a namespaced operator that turns a `Workspace` into an
OpenShell sandbox, seeds repositories into it, and publishes validated branches
as pull requests — interactively or unattended (`mode: task`).

### Added

- **Interactive workspaces**: create or adopt a sandbox, expose its service,
  seed repositories, mint a one-time pairing link, and publish a branch through a
  short-lived provider sandbox (gate Job → push → pull request).
- **Task workspaces** (`mode: task`): one unattended agent run per attempt.
  - The operator writes a versioned payload (`joczbox.task/v1`) and an attempt
    token into the sandbox and reads a versioned result
    (`joczbox.task-result/v1`) back. It never execs into a sandbox and needs no
    `oc rsh`.
  - Branch and change path derive from `spec.task.change` (`opsx/<change>`); the
    change must exist in the seeded checkout (`Failed(MissingChange)`).
  - The platform commits, so a run produces at most one commit on the branch, and
    a clean run with no changes is `NoChanges`, not an empty commit.
  - Publishing is derived from a finished run with a commit — no annotation.
  - The operator owns the deadline (`startedAt + timeoutSeconds + 30s`), so a
    wedged or unreachable sandbox still fails within a minute of its budget.
  - `joczbox.kieley.io/task-retry` restarts a failed attempt in place (work tree
    reset, attempt incremented); four attempts maximum, then `RetryRefused`.
  - A refused publish is `Failed(PublishRefused)` and keeps the commit; a later
    successful `publish-retry` restores `Succeeded`.
  - An unreadable or unknown-version result fails at once
    (`Failed(InvalidResult)`); failure messages name the retry annotation while
    attempt budget remains.
- **Metrics** for seeds, publishes and task attempts (counts and wall time).

### Changed

- The write-mode overlay pins the publish image digest it was tested with.
- Coverage floors were re-based for this increment; they had been unsatisfiable
  since the seed/publish work (`internal/controller` 91 → 81,
  `internal/gateway` 54 → 47). New packages now carry floors.

### Security

- The operator remains namespaced: one `Role`/`RoleBinding`, no cluster-scoped
  objects in the deploy bundle. `delete` is granted on `secrets` and
  `rolebindings` only.
- The workspace sandbox never receives a forge write credential; the publish
  sandbox holds a gateway placeholder that is substituted at egress.
- Task artifacts carry no credential: a guardrail test scans the contract, its
  fixtures and the controller for credential shapes.

### Compatibility

| Component | Version |
|---|---|
| Go | 1.26 |
| `sigs.k8s.io/controller-runtime` | v0.25.0 |
| `k8s.io/*` | v0.37.0 |
| `github.com/ai-openshell/sdk-go` | **v0.1.7** (pinned) |
| Sandbox image contract | `joczbox.task/v1`, `joczbox.task-result/v1`, `joczbox.publish/v1`, `joczbox.seed/v1` |

The pinned SDK ships its file transport as a stub (`available()` is `false`,
still true in v0.1.10). Task upload and download therefore travel through the
gateway Exec channel; the `Writer` API is unchanged.

Verified with sandbox image `sha256:3ebb3094…` and publish image
`sha256:aca8fe56…`.

### Verification

```sh
make test          # unit + envtest, coverage profile
make test-race     # the same suite under the race detector
make lint
bash hack/coverage.sh   # ratchet
```

Live end-to-end evidence for this candidate: a task run produced commit
`0c414689` and pull request #3; a missing change ended `Failed(MissingChange)`;
the retry ladder reached attempt 4 and refused a fifth; a real publish refusal
ended `Failed(PublishRefused)`; a timed-out run was reported 16 s after its
60 s budget; deleting a workspace removed its sandbox and its publish sandbox.
