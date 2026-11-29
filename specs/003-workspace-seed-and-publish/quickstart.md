# Quickstart: Workspace Seed and Publish

**Feature**: `003-workspace-seed-and-publish` | **Date**: 2026-11-27 | **Status**: Implemented

Live runbook for the OKD cluster. Assumes the operator is deployed with writes
enabled (`config/overlays/write-mode`), the publish policy/provider exist, and
the read-only Forgejo Secret exists.

## 0. Prerequisites

```sh
# Publish-sandbox policy (no L4 forgejo rule; the provider supplies L7).
kubectl apply -f config/bootstrap/publish-policy.yaml

# Seed and gate Job credentials. The gate Job reads only OIDC; the seed Job
# reads the read-only Forgejo Secret.
kubectl apply -f config/bootstrap/publish-rbac.yaml

# Read-only token for the private forge, read from the shell without printing it.
printf 'FORGEJO_TOKEN=%s\n' "$FORGEJO_TOKEN_RO" |
  kubectl -n joczbox create secret generic joczbox-forgejo-ro \
    --from-env-file=/dev/stdin --dry-run=client -o yaml | kubectl apply -f -

# The write provider is a workspace-admin hand-off (one-time).
openshell profile import --file config/bootstrap/forgejo-push-profile.yaml
kubectl -n joczbox get secret joczbox-forgejo -o jsonpath='{.data.FORGEJO_TOKEN}' |
  base64 -d |
  openshell provider create --name joczbox-forgejo-push \
    --type joczbox-forgejo-push --credential FORGEJO_TOKEN
```

The write-mode overlay pins `--publish-provider=joczbox-forgejo-push`,
`--publish-policy-profile=joczbox-publish-policy` and the publish image digest.
A deployment without them reports `PublishFailed` (“no publish provider”) rather
than falling back to a Job-held token.

## 1. Seed a fresh workspace

```sh
kubectl apply -f - <<'YAML'
apiVersion: joczbox.kieley.io/v1alpha1
kind: Workspace
metadata:
  name: example-workspace
  namespace: joczbox
spec:
  mode: interactive
  org: github.com/joczbox
  image:
    stream: joczbox-image
  seed:
    forgeURL: https://forgejo.example.com
    owner: forgejo
    repos:
      - name: example-repo
        revision: main
  exposure:
    mode: none
YAML

kubectl -n joczbox get jbws example-workspace \
  -o jsonpath='{.status.conditions[?(@.type=="Seeded")].reason}{"\n"}'
# expect: Seeded
```

Verify inside the workspace:

```sh
openshell sandbox exec example-workspace -- sh -c '
  cd /sandbox/src/github.com/joczbox
  test -d example-repo/.git && echo repo=present
  test -f AGENTS.md && echo agents=present
  test -f opencode.json && echo opencode=present
  git -C example-repo log --oneline -1
'
```

The seed Job uses `joczbox-forgejo-ro` as `Authorization: token`; the workspace
itself holds no forge credential.

## 2. Publish a task branch

```sh
openshell sandbox exec example-workspace -- sh -c '
  cd /sandbox/src/github.com/joczbox/example-repo
  git config user.email agent@joczbox.local
  git config user.name "joczbox agent"
  git checkout -q -B agent/example-workspace-final origin/main
  date > SEED-LIVE.md
  git add SEED-LIVE.md
  git commit -qm "test: publish from a freshly seeded workspace"
'

kubectl -n joczbox annotate jbws example-workspace \
  joczbox.kieley.io/publish=example-repo:agent/example-workspace-final --overwrite
kubectl -n joczbox annotate jbws example-workspace \
  joczbox.kieley.io/reconcile=$(date +%s) --overwrite

kubectl -n joczbox get jbws example-workspace \
  -o jsonpath='{.status.publish.phase} {.status.publish.prURL}{"\n"}'
# expect: Succeeded https://forgejo.example.com/forgejo/example-repo/pulls/N
```

The operator creates a short-lived sandbox (`status.publish.sandboxName`), the
gate Job validates and uploads a bundle, and the operator executes `push.sh`
there. The sandbox and gate Job are deleted after the result.

## 3. Refusal cases (each must deliver nothing)

Use a fresh branch name for each attempt; a terminal result is final for that
annotation value.

```sh
# default branch (validated before any sandbox)
kubectl -n joczbox annotate jbws example-workspace \
  joczbox.kieley.io/publish=example-repo:main --overwrite
# expect: Refused / PublishRefused / "is the repository default"

# a branch with no commits ahead
openshell sandbox exec example-workspace -- sh -c \
  'cd /sandbox/src/github.com/joczbox/example-repo && git checkout -q -B agent/empty origin/main'
kubectl -n joczbox annotate jbws example-workspace \
  joczbox.kieley.io/publish=example-repo:agent/empty --overwrite
# expect: Refused / "no commits ahead"

# a protected path
openshell sandbox exec example-workspace -- sh -c '
  cd /sandbox/src/github.com/joczbox/example-repo
  git checkout -q -B agent/protected origin/main
  mkdir -p .github/workflows
  printf "name: ci\n" > .github/workflows/ci.yml
  git add .github/workflows/ci.yml
  git commit -qm "protected path"
'
kubectl -n joczbox annotate jbws example-workspace \
  joczbox.kieley.io/publish=example-repo:agent/protected --overwrite
# expect: Refused / path-denied

# a secret added and then removed on the same branch
openshell sandbox exec example-workspace -- sh -c '
  cd /sandbox/src/github.com/joczbox/example-repo
  git checkout -q -B agent/secret origin/main
  token="ghp_$(printf 'a%.0s' $(seq 1 36))"
  printf 'token = "%s"\n' "$token" > leak.txt
  git add leak.txt && git commit -qm add-secret
  printf "clean\n" > leak.txt && git add leak.txt && git commit -qm remove-secret
'
kubectl -n joczbox annotate jbws example-workspace \
  joczbox.kieley.io/publish=example-repo:agent/secret --overwrite
# expect: Refused / secret-in-history
```

## 4. Credential boundary

```sh
# The workspace has no forge credential.
openshell sandbox exec example-workspace -- sh -c \
  'printf "gh=%s forgejo=%s\n" \
     "$(env | grep -c "^GH_TOKEN=" || true)" \
     "$(env | grep -c "^FORGEJO_TOKEN=" || true)"'
# expect: gh=0 forgejo=0

# The gate Job has no PUSH_TOKEN.
job=$(kubectl -n joczbox get jbws example-workspace -o jsonpath='{.status.publish.jobName}')
kubectl -n joczbox get job "$job" -o jsonpath='{.spec.template.spec.containers[0].env}' |
  jq -r '.[] | select(.name|test("PUSH_TOKEN|PUSH_SANDBOX|OIDC")) | .name'
```

The write token is the `joczbox-forgejo-push` provider credential; the sandbox
holds `FORGEJO_TOKEN=openshell:resolve:env:…` and the gateway substitutes it at
egress.

## 5. Cleanup and failure handling

```sh
kubectl -n joczbox annotate jbws example-workspace \
  joczbox.kieley.io/confirm-delete=example-workspace --overwrite
kubectl -n joczbox delete jbws example-workspace
```

- A seed failure leaves the workspace usable and names the repository in
  `status.seed.repos`.
- A publish failure leaves the branch in the sandbox untouched and records the
  reason. Change the annotation value to retry.
- The workspace uses the seeded snapshot; it does not fetch the private forge.
  Publish reads the workspace and pushes through the provider.
