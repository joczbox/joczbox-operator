#!/usr/bin/env bash
# Test hack/apply-release.sh without a cluster: a stub `oc` answers reads and
# records writes. Two cases matter — a drifted installation is updated once, and
# a matching installation is not touched at all (the maintenance-window re-apply).
set -euo pipefail

here=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

fail() { echo "FAIL: $*" >&2; exit 1; }

manifest="$work/release.yaml"
cat >"$manifest" <<'YAML'
version: 9.9.9-rc.0
crd: v1alpha1
operator: registry.example.com/joczbox/joczbox-operator@sha256:1111111111111111111111111111111111111111111111111111111111111111
sandbox: registry.example.com/joczbox/joczbox-image@sha256:2222222222222222222222222222222222222222222222222222222222222222
publish: registry.example.com/joczbox/joczbox-publish@sha256:3333333333333333333333333333333333333333333333333333333333333333
YAML

mkdir -p "$work/bin"
cat >"$work/bin/oc" <<'STUB'
#!/usr/bin/env bash
# Answers the reads apply-release.sh makes, keeps state so the post-apply
# verification sees the new values, and records every mutation.
printf '%s\n' "$*" >>"$OC_LOG"
state_dir=${OC_STATE:?}
operator_file="$state_dir/operator"
publish_file="$state_dir/publish"
[ -f "$operator_file" ] || printf '%s' "$STUB_OPERATOR" >"$operator_file"
[ -f "$publish_file" ] || printf '%s' "$STUB_PUBLISH" >"$publish_file"
case "$*" in
  "get deploy"*"-o jsonpath={.spec.template.spec.containers[0].image}")
    cat "$operator_file" ;;
  "get deploy"*"-o json")
    printf '{"spec":{"template":{"spec":{"containers":[{"args":["--job-image=%s"]}]}}}}' "$(cat "$publish_file")" ;;
  "get istag"*)
    printf '%s' "$STUB_SANDBOX" ;;
  "set image"*)
    for arg in "$@"; do
      case "$arg" in
        manager=*) printf '%s' "${arg#manager=}" >"$operator_file" ;;
      esac
    done ;;
  "patch"*)
    previous=""
    for arg in "$@"; do
      if [ "$previous" = "-p" ]; then
        printf '%s' "$arg" |
          jq -r '.[0].value[] | select(startswith("--job-image=")) | sub("^--job-image=";"")' >"$publish_file"
      fi
      previous=$arg
    done ;;
  *) : ;;
esac
STUB
chmod +x "$work/bin/oc"

WANT_OPERATOR="registry.example.com/joczbox/joczbox-operator@sha256:1111111111111111111111111111111111111111111111111111111111111111"
WANT_PUBLISH="registry.example.com/joczbox/joczbox-publish@sha256:3333333333333333333333333333333333333333333333333333333333333333"

run_case() { # operator publish log
  PATH="$work/bin:$PATH" OC_LOG="$3" OC_STATE="$4" \
    STUB_OPERATOR="$1" STUB_PUBLISH="$2" STUB_SANDBOX="registry.example.com/joczbox/joczbox-image@sha256:2222" \
    bash "$here/hack/apply-release.sh" --manifest "$manifest" --namespace testns >"$work/out" 2>&1 ||
    { cat "$work/out" >&2; fail "apply-release exited non-zero"; }
}

# 1. drifted: both images updated, CRD applied.
log="$work/drift.log"; : >"$log"
mkdir -p "$work/state-drift"; run_case "old-operator" "old-publish" "$log" "$work/state-drift"
grep -q '^apply -f config/crd/bases' "$log" || fail "the CRD was not applied"
grep -q '^set image .*manager=' "$log" || fail "the operator image was not set"
grep -q '^patch .*--job-image' "$log" || fail "the publish image was not patched"
grep -q 'verified: operator and publish images match' "$work/out" || fail "no verification line"

# 2. matching: nothing is touched, no rollout is triggered.
log="$work/same.log"; : >"$log"
mkdir -p "$work/state-same"; run_case "$WANT_OPERATOR" "$WANT_PUBLISH" "$log" "$work/state-same"
grep -q '^apply -f config/crd/bases' "$log" || fail "the CRD should still be applied (idempotent)"
grep -q '^set image' "$log" && fail "a matching operator image must not be set again"
grep -q '^patch ' "$log" && fail "a matching publish image must not be patched again"
grep -q '^rollout ' "$log" && fail "a no-op apply must not trigger a rollout"
grep -q 'already' "$work/out" || fail "the no-op case should say the images already match"

# 3. dry run: no mutations at all.
log="$work/dry.log"; : >"$log"
mkdir -p "$work/state-dry"
PATH="$work/bin:$PATH" OC_LOG="$log" OC_STATE="$work/state-dry" STUB_OPERATOR=old STUB_PUBLISH=old STUB_SANDBOX=sandbox \
  bash "$here/hack/apply-release.sh" --manifest "$manifest" --namespace testns --dry-run >"$work/dry.out" 2>&1 ||
  fail "dry run exited non-zero"
grep -q '^set image' "$log" && fail "a dry run must not set images"
grep -q '^patch ' "$log" && fail "a dry run must not patch"
grep -q 'dry run: nothing was changed' "$work/dry.out" || fail "no dry-run marker"

echo 'apply-release test: PASS (drift, no-op, dry run)'
