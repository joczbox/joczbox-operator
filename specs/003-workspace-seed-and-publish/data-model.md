# Phase 1 Data Model: Workspace Seed and Publish

**Feature**: `003-workspace-seed-and-publish` | **Date**: 2026-11-27

## Workspace spec additions

```yaml
spec:
  mode: interactive            # interactive | task (enum, default interactive)
  seed:
    forgeURL: https://forgejo.example.com  # clone base (host root)
    owner: forgejo                               # repository owner; default org tail
    repos:
      - name: joczbox-operator # repository name under the org
        revision: main         # branch, tag or commit; default: default branch
    context:
      ref: "issue:42"          # optional: what the task is about
      paths: []                # optional: named files to stage
  publish: {}                  # no spec fields; the annotation names the target
  task: {}                     # reserved for mode: task (rejected until implemented)
```

Validation:

- `mode` must be `interactive` or `task`; `task` is rejected with
  `ReasonValidationFailed` until implemented.
- `seed.forgeURL` must be an https URL without a trailing slash; empty means
  `https://github.com`.
- `seed.owner` must be a safe path segment; empty uses the last segment of
  `spec.org`.
- `seed.repos[].name` must be a DNS label; at most 10 entries; duplicates
  rejected.
- `seed.repos[].revision` must be a git ref or 40/64-hex commit; empty means the
  repository default branch.
- `seed.context.paths` entries must be relative, without `..`, and at most 50.
- `mode: interactive` rejects `spec.task`; `mode: task` (when implemented) will
  reject `spec.sandbox.name` and any exposure.

## Annotations

| Annotation | Value | Meaning |
|---|---|---|
| `joczbox.kieley.io/publish` | `example-repo:<branch>` | Request publication of one branch of one repository. A new value is a new request; the value is recorded verbatim in status. |
| `joczbox.kieley.io/reconcile` | any | Existing manual reconcile trigger. |
| `joczbox.kieley.io/confirm-delete` | workspace name | Existing delete gate. Unchanged. |

Validation of the publish value: exactly one `:`, repo is a DNS label and
present in `spec.seed.repos` (or the workspace org), branch is a valid ref and
not the repository default branch.

## Conditions

Existing conditions are unchanged. Two are added:

| Condition | Reasons | Meaning |
|---|---|---|
| `Seeded` | `Seeded`, `SeedInProgress`, `SeedPartial`, `SeedFailed`, `SeedSkipped` | The declared repositories and layout are present at the declared revisions. |
| `Published` | `Published`, `PublishInProgress`, `PublishRefused`, `PublishFailed`, `PublishSkipped` | The latest publish request completed (successfully or not). |

## Status additions

```yaml
status:
  seed:
    observedGeneration: 4
    layoutHash: "sha256:…"        # hash of generated AGENTS.md/opencode.json/layout
    repos:
      - name: joczbox-operator
        requestedRevision: main
        revision: "a982bf9…"      # commit the bundle was produced from
        defaultBranch: main       # observed at seed; the publish base default
        result: Seeded            # Seeded | Skipped | Failed
        message: ""
    finishedAt: "2026-11-27T20:10:00Z"
  publish:
    request: "joczbox-operator:task/003-seed"   # annotation value handled last
    repo: joczbox-operator
    branch: task/003-seed
    base: main
    phase: Succeeded              # Pending | Running | Succeeded | Refused | Failed
    jobName: joczbox-publish-…
    sandboxName: pub-…           # short-lived provider sandbox (stage 3)
    prURL: https://…
    startedAt: "2026-11-27T20:12:00Z"
    finishedAt: "2026-11-27T20:13:10Z"
    message: ""
```

`status.publish.request` is the single-flight key. `status.seed.repos[].revision`
is the idempotence key. `status.publish.base` is derived from
`status.seed.repos[].defaultBranch`; there is no user-declared base in v1.

State vocabulary: the `Published` condition reports the request outcome, the
`status.publish.phase` records the lifecycle (`Pending | Running | Succeeded |
Refused | Failed`), and the Job result uses `outcome: succeeded | refused |
failed`. `Published=True` corresponds to phase `Succeeded` and outcome
`succeeded`; a refusal is `Published=False` with phase `Refused`. The gate Job
emits `outcome: prepared`; the final `succeeded|refused|failed` comes from
`push.sh` in the provider sandbox.

## Canonical field identifiers

Tasks cite constraints by these identities (all defined above):

```text
WorkspaceSpec.mode
WorkspaceSpec.seed.repos[].name
WorkspaceSpec.seed.repos[].revision
WorkspaceSpec.seed.repos[].defaultBranch
WorkspaceSpec.seed.context.paths
Metadata.annotations["joczbox.kieley.io/publish"]
WorkspaceStatus.publish.request
WorkspaceStatus.publish.base
WorkspaceStatus.seed.repos[].revision
Conditions Seeded/Published (reasons as listed in the Conditions table)
```

## Publish Job contract

Inputs (environment): `REPO`, `BRANCH`, `BASE`, `ORG`, `OWNER`, `SANDBOX`,
`WORKSPACE`, `PUSH_SANDBOX`, `PUSH_TOKEN_SOURCE=provider`, `GATEWAY_NAME`,
`GATEWAY_ENDPOINT`, `FORGE_URL`, `FORGE_API_URL`, `RESULT_PATH`; `OIDC_*` from
`joczbox-operator-oidc`. The gate Job receives no `PUSH_TOKEN`.

Outputs: exit code and `RESULT_PATH` containing:

```json
{
  "schema": "joczbox.publish/v1",
  "repo": "joczbox-operator",
  "branch": "task/003-seed",
  "base": "main",
  "outcome": "prepared|succeeded|refused|failed",
  "reason": "prepared|secret-detected|secret-in-history|pre-commit-failed|default-branch|not-ahead|path-denied|push-rejected|download-failed|sanitise-failed|pr-create-failed",
  "prURL": "https://…",
  "commit": "…",
  "filesChanged": 3,
  "finishedAt": "…"
}
```

The gate Job writes `outcome: prepared` after uploading the bundle; the
operator executes `push.sh` in the provider sandbox, which writes the final
result JSON to stdout. The reconciler reads the gate-Job result from the
terminated container's message; a missing or malformed result is
`PublishFailed`, never a success. The Job is never trusted to decide the
outcome class alone: `outcome: succeeded` without a `prURL` is a failure. The
result file never carries the credential; the reconciler redacts it from status
and events even if a Job writes it by mistake.

## Seed Job contract

Inputs: `ORG`, `SANDBOX`, `WORKSPACE`, `REPOS` (`{name, revision, url, dest}`),
`GATEWAY_NAME`, `GATEWAY_ENDPOINT`, `RESULT_PATH`, `OIDC_*`; `FORGEJO_TOKEN`
from the optional read-only Secret `joczbox-forgejo-ro`, passed as
`Authorization: token` via `GIT_CONFIG_*` (never argv). The Job uploads with
`--no-git-ignore` to the parent of the declared destination so `.git` and the
repository directory are preserved.

## Metrics

| Metric | Labels | Meaning |
|---|---|---|
| `joczbox_workspace_seed_total` | `result` (`seeded|partial|failed|skipped`) | Seed attempts by outcome. |
| `joczbox_workspace_publish_total` | `result` (`succeeded|refused|failed`) | Publish attempts by outcome. |
| `joczbox_workspace_publish_duration_seconds` | – | Publish Job wall time. |
