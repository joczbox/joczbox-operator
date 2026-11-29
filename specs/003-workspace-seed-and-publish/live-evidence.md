# Live evidence — 2026-11-28

Environment: OKD cluster, namespace `joczbox`, workspace `legacy-workspace`, gateway
`grpcs://gw-openshell.example.com:443`. The in-cluster
Forgejo is `https://forgejo.example.com`; owner `forgejo`; repository
`example-repo`. No credential values are recorded here.

## Seed

`legacy-workspace` was seeded host-side on 2026-11-27 with
`/sandbox/src/github.com/joczbox/{joczbox-operator,joczbox-image}`, `AGENTS.md`,
`opencode.json` and the worktree directory. The live seed Job was not run on
`legacy-workspace`; the operator reports `Seeded=True/SeedSkipped` for the declared
repository because its requested revision is recorded.

The forge-neutral seed source (`spec.seed.forgeURL` + `owner`), the clone URL,
and the Job's OIDC token mint are covered by
`internal/seed/plan_test.go`, `internal/seed/job_test.go` and the stub-driven
`images/publish/test/seed-context-test.sh`.

## Publish — success

Annotation:

```
joczbox.kieley.io/publish=example-repo:agent/publish-test
```

Result (`status.publish`):

```json
{
  "base": "main",
  "branch": "agent/publish-test",
  "jobName": "publish-job-1",
  "message": "published eb1ba5bd3db8f8000dbd8457c7d73699b7015562 to https://forgejo.example.com/forgejo/example-repo/pulls/1",
  "phase": "Succeeded",
  "prURL": "https://forgejo.example.com/forgejo/example-repo/pulls/1",
  "repo": "example-repo",
  "request": "example-repo:agent/publish-test"
}
```

Condition: `Published=True/Published`. The Job termination message carried the
`joczbox.publish/v1` result with `outcome: succeeded`, `reason: none` and the
same PR URL. The branch was verified from the workstation with `ls-remote`.

## Publish — refusals

Each annotation changed the request; each refusal set
`Published=False/PublishRefused` and left the branch absent from the forge.

| Request | Refusal message | Forge |
|---|---|---|
| `example-repo:main` | `publish branch "main" is the repository default branch; publish a task branch` | no Job |
| `example-repo:agent/empty` | `branch agent/empty has no commits ahead of main` | absent |
| `example-repo:agent/protected` | `changed path .github/workflows/ci.yml is protected` | absent |
| `example-repo:agent/secret` | `a credential shape was found in the branch history` | absent |

The `agent/secret` branch committed a `ghp_…`-shaped value and then removed it;
the scan still reported `secret-in-history` and nothing was pushed.

## Credential relief (stage 2)

The raw token was removed from the live workspace:

```
token_file=absent
helper=unset
env_token=0
```

A new branch (`agent/publish-test-2`) was created from the existing clone and
published:

```json
{
  "request": "example-repo:agent/publish-test-2",
  "phase": "Succeeded",
  "prURL": "https://forgejo.example.com/forgejo/example-repo/pulls/2"
}
```

The publish Job read `joczbox-forgejo` host-side; the sandbox held no write
credential. The forge repository is private, so an anonymous `git fetch` from
the sandbox cannot update the clone; that read capability is a separate
stage-3 provider concern.

## Provider probe

The admin created `joczbox-forgejo-push` from
`config/bootstrap/forgejo-push-profile.yaml` and `joczbox-forgejo`, in workspace
`default`. A throwaway sandbox (`forgejo-push-probe`) was created with only the
provider and `config/bootstrap/policy-publish.yaml`. It reported:

```
token=openshell:resolve:env:v6
pushed 54d3385 to agent/provider-probe
54d33855690a79a224be8bfc9a95ba18bfa097bd  refs/heads/agent/provider-probe
```

The L4 `forgejo` rule in the base policy had to be omitted: a credentialed
provider for the same endpoint is rejected as L4-only. The publish policy does
that, and the provider supplies the L7 read-write rule for git and curl.

## Credential relief (stage 3) — live

Deployment inputs:

```
JOCZBOX_PUBLISH_PROVIDER=joczbox-forgejo-push
JOCZBOX_PUBLISH_POLICY_PROFILE=joczbox-publish-policy
```

`joczbox-publish-policy` was created from
`config/bootstrap/policy-publish.yaml`. A publish of
`agent/provider-publish` produced:

```json
{
  "request": "example-repo:agent/provider-publish",
  "phase": "Succeeded",
  "sandboxName": "publish-sandbox-1",
  "jobName": "publish-job-1",
  "prURL": "https://forgejo.example.com/forgejo/example-repo/pulls/3",
  "message": "published f8e1e19b7e68af0c000e3f5bf08b24545c408cec to https://forgejo.example.com/forgejo/example-repo/pulls/3"
}
```

The gate Job's environment contained `PUSH_SANDBOX=publish-sandbox-1` and
`PUSH_TOKEN_SOURCE=provider`, and **no** `PUSH_TOKEN`. The sandbox was deleted
after the push (`openshell sandbox list` showed only `legacy-workspace`). The first live
attempt exposed a bundle-clone bug: the clone exposes the branch as
`refs/remotes/origin/<branch>`, not `HEAD`; `push.sh` now checks out the explicit
ref, and `images/publish/test/push-test.sh` pins it.

## Deployment artifacts

| Artifact | Reference |
|---|---|
| Operator commit | `78bab39` on `003-workspace-seed-and-publish` |
| Image commit | `1c2d62e` on `joczbox-image` `main` |
| Operator image | `registry.example.com/joczbox/joczbox-operator@sha256:ac8ff96c4e480557ea26f58ad8808ce8a50813aa5e8ce6285f0befb2c11d4842` |
| Publish image | `registry.example.com/joczbox/joczbox-publish@sha256:584e3f40c41d1b6bcfc08a57ab20f1e30b59607de24fb3b6c85dc399ceff5c23` (`JOCZBOX_JOB_IMAGE`) |
| Provider | `joczbox-forgejo-push` (type `joczbox-forgejo-push`, credential key `FORGEJO_TOKEN`) |
| Publish policy | ConfigMap `joczbox-publish-policy`, key `policy.yaml` |
| Gate policy | `config/bootstrap/policy-publish.yaml` (no L4 `forgejo` rule) |

The operator GitHub remote push is blocked: the token in
`.opencode/tmp/gh.env` is rejected (`gh auth status` reports it invalid), so the
commits are local. Refresh the token and push `003-workspace-seed-and-publish`.

## Remaining

`T029` (operator seed Job on a fresh workspace) and `T053` (full quickstart on a
fresh workspace) are not run. The Forgejo repository is private, and the seed Job
deliberately carries no write token; a read provider for the seed path is the
next increment.
