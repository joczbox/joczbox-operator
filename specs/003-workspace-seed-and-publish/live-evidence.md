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

## Credential relief (stage 3) — blocked on workspace admin

`config/bootstrap/forgejo-push-profile.yaml` defines `joczbox-forgejo-push`
(Forgejo `443`, `rest`, read-write, `**/git`, `**/git-remote-http`,
`**/git-remote-https`, `**/curl`, credential `FORGEJO_TOKEN`). The provider
guardrail is `internal/publish/credential_test.go`.

`openshell profile import` is denied for the operator credential:

```
workspace role 'admin' required in workspace 'default'
```

The hand-off is documented in `docs/write-mode.md#credential-relief-stage-3`.
Until a workspace admin imports the profile and creates the provider, the
publish Job remains the credential holder; no placeholder publish was claimed.

## Deployment artifacts

| Artifact | Reference |
|---|---|
| Operator commit | `89d3caf` on `003-workspace-seed-and-publish` |
| Operator image | `registry.example.com/joczbox/joczbox-operator@sha256:05a14f8139025723462415a4f58c188ad593838fff09ddf13ffad2cda4af27c9` |
| Publish image | `registry.example.com/joczbox/joczbox-publish@sha256:c472d492c0d30cb3c93766a48562cce975a0069d0657961b1f98e9fbd9f63034` (`JOCZBOX_JOB_IMAGE`) |
| Image commit | `559e2d1` on `joczbox-image` `main` |

The operator GitHub remote push is blocked: the token in
`.opencode/tmp/gh.env` is rejected (`gh auth status` reports it invalid), so the
commits are local. Refresh the token and push `003-workspace-seed-and-publish`
to publish them.
