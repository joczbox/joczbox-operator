# Live evidence — 2026-11-28

Environment: OKD cluster, namespace `joczbox`, workspace `legacy-workspace`, gateway
`grpcs://gw-openshell.example.com:443`. The in-cluster
Forgejo is `https://forgejo.example.com`; owner `forgejo`; repository
`example-repo`. No credential values are recorded here.

## Seed — fresh workspace `example-workspace`

A fresh workspace was created with:

```yaml
spec:
  mode: interactive
  org: github.com/joczbox
  image: {stream: joczbox-image}
  seed:
    forgeURL: https://forgejo.example.com
    owner: forgejo
    repos: [{name: example-repo, revision: main}]
  exposure: {mode: none}
```

The operator created the sandbox and ran the seed Job. The Job read the
read-only Secret `joczbox-forgejo-ro` (key `FORGEJO_TOKEN`, optional) and sent it
as `Authorization: token`; the write token was not available to it. Result:

```json
{
  "reason": "Seeded",
  "message": "repositories and layout are present at /sandbox/src/github.com/joczbox",
  "repos": [{
    "name": "example-repo",
    "requestedRevision": "main",
    "revision": "f6af7852effce2f3e659e67046ee4dd383043d58",
    "defaultBranch": "main",
    "result": "Seeded"
  }]
}
```

The sandbox was verified directly: `repo=present` (with `.git`), `agents=present`,
`opencode=present`, and `f6af785 Initial commit`. The requested revision is
recorded, so the next reconcile is a no-op.

Two seed-upload defects were found and fixed:

- the upload CLI copies a directory *into* the destination, so the Job uploads
  the clone to the parent (`dest/example-repo`, not `dest/example-repo/example-repo`);
- the upload honours git-ignore by default and dropped `.git`; the Job now uses
  `--no-git-ignore`.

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
token=openshell:resolve:env:…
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

## Publish from a freshly seeded workspace

After `Seeded=True`, a task branch was committed in `example-workspace` and published
through the provider sandbox:

```json
{
  "request": "example-repo:agent/example-workspace",
  "phase": "Succeeded",
  "sandboxName": "publish-sandbox-1",
  "jobName": "publish-job-1",
  "prURL": "https://forgejo.example.com/forgejo/example-repo/pulls/4",
  "message": "published 82c91de73c30d97400a5baeb679e02be29addb22 to .../pulls/4"
}
```

`refs/heads/agent/example-workspace` = `82c91de73c30d97400a5baeb679e02be29addb22`;
PR #4 is open with head `agent/example-workspace` and base `main`. The workspace was
deleted afterwards (sandbox and PVC removed).

## Deployment artifacts

| Artifact | Reference |
|---|---|
| Operator commit | `e48eef2` on `main` (rewritten `003-workspace-seed-and-publish`; the genericized tree is the final local head) |
| Image commit | `fb34b67` on `joczbox-image` `main` |
| Operator image | `registry.example.com/joczbox/joczbox-operator@sha256:<digest>` |
| Publish image | `registry.example.com/joczbox/joczbox-publish@sha256:<digest>` (`JOCZBOX_JOB_IMAGE`, pinned in the write-mode overlay) |
| Provider | `joczbox-forgejo-push` (type `joczbox-forgejo-push`, credential key `FORGEJO_TOKEN`) |
| Publish policy | ConfigMap `joczbox-publish-policy`, key `policy.yaml` |
| Gate policy | `config/bootstrap/policy-publish.yaml` (no L4 `forgejo` rule) |

The operator GitHub remote push is blocked: the token in
`.opencode/tmp/gh.env` is rejected (`gh auth status` reports it invalid), so the
commits are local. Refresh the token and push `003-workspace-seed-and-publish`.

## Final verification — post-merge-readiness

After removing the raw `GH_TOKEN`, making the provider the only publish path,
hardening the seed token and pinning the deployment config, a fresh `example-workspace`
workspace was run again:

```
Seeded=True  (requestedRevision=main, revision=f6af785)
repo=present agents=present opencode=present
workspace credentials: gh_token=0 forgejo_token=0
publish agent/example-workspace-final: Succeeded
sandboxName=publish-sandbox-1
PR: https://forgejo.example.com/forgejo/example-repo/pulls/5
commit: 8725e84b705dec5807024ce3d07b548f6aca6946
```

The gate Job carried `PUSH_SANDBOX` and no `PUSH_TOKEN`; the publish service
account reads only the OIDC Secret; the seed Job read `joczbox-forgejo-ro` and
passed it through `GIT_CONFIG_*`, not argv. The workspace was deleted after the
test.

`legacy-workspace` still contains the pre-change `GH_TOKEN` from its original create; it is
a legacy exception. New workspaces contain no forge credential. Recreating
`legacy-workspace` would remove it but destroys its PVC.

## Remaining

`T029`, `T053` and `T055`–`T061` are complete. The only outstanding item is
`T062`, the branch push. The operator `main` is a normal fast-forward to
`origin` (the old local synthetic-literal commits were never on GitHub), but the
operator **gogs** remote still has the pre-rewrite `main`; pushing it requires
`git push --force-with-lease gogs main`. The `joczbox-image` `main` commits also
need pushing to its gogs remote. Both remotes require credentials: the GitHub
token is invalid and gogs prompts for a username.
