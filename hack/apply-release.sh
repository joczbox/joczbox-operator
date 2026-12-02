#!/usr/bin/env bash
# Apply a release manifest to one installation.
#
# The manifest names the digest tuple that installation runs. This script applies
# the CRD (additive), the operator image, and the publish image, then verifies.
# It is idempotent: a value that already matches is not touched, so a re-apply
# during a maintenance window changes nothing and triggers no rollout.
#
# Usage: hack/apply-release.sh --manifest releases/0.1.0-rc.0.yaml --namespace joczbox
#        hack/apply-release.sh --manifest ... --dry-run
#
# The namespace is the installation: one operator, one Role, one set of Secrets.
# The CRD is cluster-scoped and identical for every installation in the cluster.
set -uo pipefail

manifest=""
namespace=${JOCZBOX_NAMESPACE:-joczbox}
deployment=${JOCZBOX_DEPLOYMENT:-joczbox-operator-controller-manager}
crd_file="config/crd/bases/joczbox.kieley.io_workspaces.yaml"
dry_run=0

while [[ $# -gt 0 ]]; do
  case $1 in
    --manifest) manifest=${2:?--manifest needs a file}; shift 2 ;;
    --namespace) namespace=${2:?--namespace needs a name}; shift 2 ;;
    --deployment) deployment=${2:?--deployment needs a name}; shift 2 ;;
    --dry-run) dry_run=1; shift ;;
    -h|--help) sed -n '2,18p' "$0"; exit 0 ;;
    *) echo "unknown option: $1" >&2; exit 2 ;;
  esac
done

say() { printf '%s\n' "$*"; }
fail() { echo "apply-release: $*" >&2; exit 1; }
run() {
  if [[ $dry_run -eq 1 ]]; then
    say "  + $*"
    return 0
  fi
  "$@"
}

[[ -n $manifest ]] || fail "--manifest is required"
[[ -f $manifest ]] || fail "manifest not found: $manifest"
[[ -f $crd_file ]] || fail "CRD not found: $crd_file (run from the operator repository root)"
command -v oc >/dev/null || fail "oc is not on PATH"

# The manifest is a flat key/value document above the contracts block.
field() { awk -v key="$1:" '$1==key {print $2; exit}' "$manifest"; }
version=$(field version)
operator=$(field operator)
sandbox=$(field sandbox)
publish=$(field publish)
[[ -n $version && -n $operator && -n $sandbox && -n $publish ]] ||
  fail "$manifest is missing one of version/operator/sandbox/publish"

say "release $version -> $namespace"

current_operator=$(oc get deploy -n "$namespace" "$deployment" -o jsonpath='{.spec.template.spec.containers[0].image}' 2>/dev/null || true)
[[ -n $current_operator ]] || fail "deployment $namespace/$deployment not found"

# 1. CRD first: an image may depend on an additive field it now reads.
say "crd: $crd_file"
run oc apply -f "$crd_file" >/dev/null || fail "cannot apply the CRD"

# 2. Operator image. A matching image means no rollout.
if [[ $current_operator == "$operator" ]]; then
  say "operator: already $operator"
else
  say "operator: $current_operator -> $operator"
  run oc set image -n "$namespace" "deploy/$deployment" "manager=$operator" >/dev/null ||
    fail "cannot set the operator image"
  run oc rollout status -n "$namespace" "deploy/$deployment" --timeout=180s >/dev/null ||
    fail "operator rollout did not finish"
fi

# 3. Publish image (the seed/gate/push toolchain), carried as an argument.
current_job=$(oc get deploy -n "$namespace" "$deployment" -o json 2>/dev/null |
  jq -r '.spec.template.spec.containers[0].args[] | select(startswith("--job-image=")) | sub("^--job-image="; "")' 2>/dev/null || true)
if [[ $current_job == "$publish" ]]; then
  say "publish image: already $publish"
else
  say "publish image: ${current_job:-none} -> $publish"
  if [[ $dry_run -eq 1 ]]; then
    say "  + oc patch --job-image=$publish"
  else
    args=$(oc get deploy -n "$namespace" "$deployment" -o json |
      jq -c --arg v "--job-image=$publish" \
        '.spec.template.spec.containers[0].args | map(if startswith("--job-image=") then $v else . end)')
    oc patch -n "$namespace" "deploy/$deployment" --type=json \
      -p "$(jq -cn --argjson a "$args" '[{"op":"replace","path":"/spec/template/spec/containers/0/args","value":$a}]')" >/dev/null ||
      fail "cannot set the publish image"
    oc rollout status -n "$namespace" "deploy/$deployment" --timeout=180s >/dev/null ||
      fail "operator rollout did not finish"
  fi
fi

# The sandbox image is data, not a deployment field: new workspaces resolve the
# installation's ImageStream, existing ones keep the image they were created
# with. Report the drift rather than pretending to change it.
current_sandbox=$(oc get istag -n "$namespace" joczbox-image:latest -o jsonpath='{.image.dockerImageReference}' 2>/dev/null || true)
if [[ -n $current_sandbox && $current_sandbox != "$sandbox" ]]; then
  say "note: joczbox-image:latest is $current_sandbox, manifest says $sandbox"
  say "      new workspaces get the stream's image; existing sandboxes keep theirs (recreate to move)"
fi

if [[ $dry_run -eq 1 ]]; then
  say "dry run: nothing was changed"
  exit 0
fi

# 4. Verify.
got_operator=$(oc get deploy -n "$namespace" "$deployment" -o jsonpath='{.spec.template.spec.containers[0].image}')
got_job=$(oc get deploy -n "$namespace" "$deployment" -o json |
  jq -r '.spec.template.spec.containers[0].args[] | select(startswith("--job-image=")) | sub("^--job-image="; "")')
[[ $got_operator == "$operator" ]] || fail "operator image is $got_operator, want $operator"
[[ $got_job == "$publish" ]] || fail "publish image is $got_job, want $publish"
say "verified: operator and publish images match $version"
say "next: the sandbox image applies to new workspaces; recreate an existing one to move it"
