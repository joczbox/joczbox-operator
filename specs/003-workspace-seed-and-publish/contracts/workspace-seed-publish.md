# Contracts: Workspace Seed and Publish

**Feature**: `003-workspace-seed-and-publish` | **Date**: 2026-11-27

## 1. Workspace CRD contract (additions)

```yaml
spec:
  mode:
    type: string
    enum: [interactive, task]
    default: interactive
  seed:
    type: object
    properties:
      forgeURL: {type: string, maxLength: 256, pattern: '^https://[^/]+(/[^/]+)*$'}
      owner:    {type: string, maxLength: 128, pattern: '^[A-Za-z0-9._-]+$'}
      repos:
        type: array
        maxItems: 10
        items:
          type: object
          required: [name]
          properties:
            name:     {type: string, pattern: '^[a-z0-9]([-a-z0-9]*[a-z0-9])?$'}
            revision: {type: string, maxLength: 128}
      context:
        type: object
        properties:
          ref:   {type: string, maxLength: 256}
          paths:
            type: array
            maxItems: 50
            items: {type: string, maxLength: 256}
  task: {type: object, x-kubernetes-preserve-unknown-fields: false}
status:
  seed:
    type: object
    properties:
      observedGeneration: {type: integer, format: int64}
      layoutHash: {type: string}
      repos:
        type: array
        items:
          type: object
          properties:
            name: {type: string}
            requestedRevision: {type: string}
            revision: {type: string}
            defaultBranch: {type: string}
            result: {type: string, enum: [Seeded, Skipped, Failed]}
            message: {type: string}
      finishedAt: {type: string, format: date-time}
  publish:
    type: object
    properties:
      request: {type: string}
      repo: {type: string}
      branch: {type: string}
      base: {type: string}
      phase: {type: string, enum: [Pending, Running, Succeeded, Refused, Failed]}
      jobName: {type: string}
      sandboxName: {type: string}
      prURL: {type: string}
      startedAt: {type: string, format: date-time}
      finishedAt: {type: string, format: date-time}
      message: {type: string}
```

Conditions `Seeded` and `Published` follow the existing `metav1.Condition`
shape with `observedGeneration`.

## 2. Publish annotation contract

```
joczbox.kieley.io/publish: example-repo:<branch>
```

- Exactly one `:`. `repo` is a DNS label; `branch` is a valid git ref.
- `branch` MUST NOT be the repository's default branch. The default branch is
  observed at seed time and recorded in `status.seed.repos[].defaultBranch`;
  the publish Job receives it as `BASE` and its value is recorded in
  `status.publish.base`.
- The operator records the value in `status.publish.request` before starting a
  Job. A reconcile starts a Job only when the value differs from the recorded
  request and no Job for the previous request is active.
- Invalid values set `Published=False`, reason `PublishRefused`, with a message
  naming the problem; no Job is created.

## 3. Publish Job interface

Created by the operator in the project namespace, labelled
`joczbox.kieley.io/workspace=<name>` and `joczbox.kieley.io/publish-request=<hash>`.

| Property | Contract |
|---|---|
| Image | A publish image carrying `openshell`, `git`, `curl`, `jq`; `pre-commit` is used when the repository configures it and the image provides it (pinned by digest in the overlay) |
| Service account | `joczbox-publish`, minimal: read the operator OIDC Secret only; the write token is the gateway provider credential |
| Environment | `REPO`, `BRANCH`, `BASE`, `ORG`, `OWNER`, `SANDBOX`, `WORKSPACE`, `PUSH_SANDBOX`, `PUSH_TOKEN_SOURCE=provider`, `GATEWAY_NAME`, `GATEWAY_ENDPOINT`, `FORGE_URL`, `FORGE_API_URL`, `RESULT_PATH`; `OIDC_*` from `joczbox-operator-oidc`. No `PUSH_TOKEN` |
| Network | Egress to the gateway; the push sandbox has Forgejo egress through the provider; no ingress |
| Deadline | `activeDeadlineSeconds` 600; `backoffLimit: 0` (a failed publish is reported, not retried invisibly) |
| Result | `RESULT_PATH` JSON conforming to §4, also written to the container termination message (the operator reads the message; the file is for debugging); exit 0 only for `outcome: succeeded` |
| Gateway auth | The Job mints an OpenShell CLI token from `joczbox-operator-oidc` and writes the CLI metadata record, so `openshell sandbox download` needs no interactive login |
| Provider mode (only mode) | The Job validates the branch, creates a git bundle, uploads it plus `publish.env` to `/sandbox/publish` in `PUSH_SANDBOX`, and writes `outcome: prepared`. The operator executes `push.sh` in the sandbox. |
| Cleanup | Owner reference to the Workspace; `ttlSecondsAfterFinished` 3600 |

The Job MUST NOT receive the workspace PVC, MUST NOT run in the sandbox, and
MUST NOT write the credential anywhere except its own process environment.

Before any git read of the downloaded repository the Job MUST sanitise it:
remove `.git/hooks`, reject absolute or workspace-escaping symlinks, disable
replace refs (`GIT_NO_REPLACE_OBJECTS`), remove `info/grafts`, disable the
commit graph (`core.commitGraph=false`), and strip agent-added `Signed-off-by`
trailers.

The credential MUST be redacted from every sink the Job can write: container
logs (stdout/stderr), the result file, Kubernetes events, and the Workspace
status. A log line or result field containing it is a defect, not a warning.

### 3a. Provider-backed push (stage 3)

When `--publish-provider` names a gateway provider, the operator creates a
short-lived sandbox with that provider and a policy that omits the L4 `forgejo`
rule (the provider supplies the L7 endpoint). The gate Job runs the same
sanitisation and gates, then uploads a bundle; the operator executes
`push.sh` in the sandbox. The sandbox holds `FORGEJO_TOKEN` as
`openshell:resolve:env:…` and the gateway substitutes the real token at egress.
The sandbox and gate Job are deleted after the result is recorded.

## 4. Publish result schema (`joczbox.publish/v1`)

```json
{
  "$schema": "https://json-schema.org/draft/2020-12/schema",
  "title": "joczbox.publish/v1",
  "type": "object",
  "required": ["schema", "repo", "branch", "base", "outcome", "reason", "finishedAt"],
  "properties": {
    "schema": {"const": "joczbox.publish/v1"},
    "repo": {"type": "string"},
    "branch": {"type": "string"},
    "base": {"type": "string"},
    "outcome": {"enum": ["succeeded", "refused", "failed", "prepared"]},
    "reason": {
      "enum": [
        "none", "default-branch", "not-ahead", "secret-detected",
        "secret-in-history", "pre-commit-failed", "path-denied",
        "download-failed", "sanitise-failed", "push-rejected",
        "pr-create-failed", "credential-expired", "prepared"
      ]
    },
    "prURL": {"type": "string"},
    "commit": {"type": "string"},
    "filesChanged": {"type": "integer", "minimum": 0},
    "message": {"type": "string"},
    "finishedAt": {"type": "string", "format": "date-time"}
  }
}
```

An `outcome: succeeded` without a non-empty `prURL` is treated as
`failed`/`pr-create-failed` by the reconciler. `outcome: prepared` is internal to
the provider flow: it says the gate Job uploaded a validated bundle and the
operator must run the push script in the sandbox. The final workspace status is
always `succeeded`, `refused` or `failed`.

Secret scanning covers every commit in `base..branch` and the final tree; a
secret present in an earlier commit and removed later is reported as
`secret-in-history` and refuses the publication.

## 5. Seed Job interface

Created by the operator when `spec.seed.repos` differs from the recorded
`status.seed.repos[].revision`.

| Property | Contract |
|---|---|
| Image | The publish image (same toolchain) |
| Service account | `joczbox-seed`: read the operator OIDC Secret and the optional read-only `joczbox-forgejo-ro` Secret; repositories are cloned read-only from the declared forge |
| Environment | `ORG`, `SANDBOX`, `WORKSPACE`, `REPOS` (JSON array of `{name, revision, url, dest}`), `GATEWAY_NAME`, `GATEWAY_ENDPOINT`, `RESULT_PATH`; `OIDC_*` from `joczbox-operator-oidc`; `FORGEJO_TOKEN` from `joczbox-forgejo-ro` when present (sent as `Authorization: token`) |
| Behaviour | For each repo: clone `url` (the forge-neutral `<forgeURL>/<owner>/example-repo.git`) at the revision with `Authorization: token` passed via `GIT_CONFIG_*`, and upload with `--no-git-ignore` to the parent of `/sandbox/src/<host>/<org>/example-repo` so `.git` and the directory name are preserved; write the layout and a result per repo |
| Result | `joczbox.seed/v1`: `{schema, layoutHash, repos: [{name, revision, result, message}], finishedAt}`, written to `RESULT_PATH` and to the container termination message (the operator reads the message) |
| Deadline | `activeDeadlineSeconds` 600; `backoffLimit: 1` (a transient registry/forge error may retry once) |

A partial result (some repos failed) sets `Seeded=False`, reason
`SeedPartial`, and lists the failures; the successful repos are still present.
