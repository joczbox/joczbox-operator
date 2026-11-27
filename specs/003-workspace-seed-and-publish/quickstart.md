# Quickstart: Workspace Seed and Publish

**Feature**: `003-workspace-seed-and-publish` | **Date**: 2026-11-27

Live runbook for the OKD cluster. Assumes the operator is deployed with writes
enabled (`config/overlays/write-mode`) and `legacy-workspace` (or a newer workspace) is
`Ready`.

## 1. Seed a workspace

```sh
kubectl -n joczbox annotate jbws legacy-workspace joczbox.kieley.io/reconcile=$(date +%s) --overwrite

kubectl -n joczbox get jbws legacy-workspace \
  -o jsonpath='{.status.conditions[?(@.type=="Seeded")].reason}{"\n"}'

kubectl -n joczbox get jobs -l joczbox.kieley.io/workspace=legacy-workspace
```

Expected: `Seeded` appears with reason `Seeded` (or `SeedSkipped` on a second
run with the same revisions), and the seed Job completes.

Verify inside the workspace:

```sh
kubectl -n openshell-example-default exec legacy-workspace -- sh -c '
  ls /sandbox/src/<host>/<org>/
  test -f /sandbox/src/<host>/<org>/AGENTS.md && echo agents-md-ok
  test -d /sandbox/worktrees && echo worktrees-ok
  ls /sandbox/context/
'
```

Verify the org project is registered: the project picker (or the service's
project listing) contains `/sandbox/src/<host>/<org>`. Selecting it is a UI
choice, not setup; the org `AGENTS.md` applies once selected. If registration
is not available from the service, selecting the directory once is the
documented fallback (T026a).

## 2. Publish a task branch

```sh
# commit work in the workspace first, on a task branch
kubectl -n joczbox exec -it deploy/… # or use the OpenCode terminal

kubectl -n joczbox annotate jbws legacy-workspace \
  "joczbox.kieley.io/publish=joczbox-operator:task/003-seed" --overwrite

kubectl -n joczbox get jbws legacy-workspace \
  -o jsonpath='{.status.publish.phase} {.status.publish.prURL}{"\n"}'
```

Expected: a publish Job runs; `status.publish.phase` goes
`Pending → Running → Succeeded`; `prURL` is set; the PR exists against the
repository's base branch, which is the default branch observed at seed time and
recorded in `status.publish.base`.

## 3. Refusal cases (each must deliver nothing)

```sh
# default branch
kubectl -n joczbox annotate jbws legacy-workspace \
  "joczbox.kieley.io/publish=joczbox-operator:main" --overwrite
# expect: phase Refused, reason default-branch, no PR, no push

# not ahead
kubectl -n joczbox annotate jbws legacy-workspace \
  "joczbox.kieley.io/publish=joczbox-operator:unchanged" --overwrite
# expect: phase Refused, reason not-ahead

# secret in the diff
printf 'token = "ghp_%s"\n' "$(head -c 20 /dev/urandom | base64 | tr -d '/+=')" \
  > /sandbox/src/…/leak.txt   # in the workspace, commit on task/leak
kubectl -n joczbox annotate jbws legacy-workspace \
  "joczbox.kieley.io/publish=joczbox-operator:task/leak" --overwrite
# expect: phase Refused, reason secret-detected

# secret added then removed on the same branch (history scope)
printf 'token = "ghp_%s"\n' "$(head -c 20 /dev/urandom | base64 | tr -d '/+=')" \
  > /sandbox/src/…/leak2.txt   # commit on task/leak-history
git -C /sandbox/src/… rm leak2.txt && git -C /sandbox/src/… commit -m "remove"
kubectl -n joczbox annotate jbws legacy-workspace \
  "joczbox.kieley.io/publish=joczbox-operator:task/leak-history" --overwrite
# expect: phase Refused, reason secret-in-history
```

## 4. Least privilege check

```sh
kubectl -n openshell-example-default exec legacy-workspace -- sh -c \
  'env | grep -E "^(GH_TOKEN|GITHUB_TOKEN)=" | sed "s/=.*/=<set>/"'

# expect after stage 2: GH_TOKEN=openshell:resolve:env:… (placeholder) or absent
openshell sandbox provider list legacy-workspace     # expect github-ro attached
```

After stage 3, the publish Job environment contains the placeholder only; the
gateway is the credential holder:

```sh
kubectl -n joczbox get job -l joczbox.kieley.io/publish-request -o yaml | grep -c 'ghp_'
# expect 0
```

## 5. Failure handling

- A seed Job failure leaves the workspace usable and names the repository in
  `status.seed.repos`.
- A publish failure leaves the branch in the sandbox untouched and records the
  reason. Fix the branch and annotate with a **new** value to retry.
- Deleting the workspace while a Job runs removes the Job via its owner
  reference; no credential survives the delete.
