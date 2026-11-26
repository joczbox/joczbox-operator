#!/usr/bin/env bash
# Re-extract a pinned kubeconfig from a live host context, usually right after
# `oc login`. The host's current context is not trusted: pass the context
# explicitly. The token is never printed.
#
#   hack/kubeconfig-repin.sh --context <context> --out <path>
#
# Example (the joczbox org workspace):
#   hack/kubeconfig-repin.sh \
#     --context default/api-okd-kieley-io:6443/cluster-admin \
#     --out ../.opencode/kube/okd.yaml
#
# The written file is mode 600 and is validated against the API before it
# replaces the destination.
set -euo pipefail

usage() {
  sed -n '2,12p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'
}

context=""
out=""
check=""
while [ $# -gt 0 ]; do
  case "$1" in
    --context) [ $# -ge 2 ] || usage; context=$2; shift 2 ;;
    --out)     [ $# -ge 2 ] || usage; out=$2; shift 2 ;;
    --check-context) [ $# -ge 2 ] || usage; check=$2; shift 2 ;;
    -h|--help) usage; exit 0 ;;
    *) echo "kubeconfig-repin: unknown argument $1" >&2; usage >&2; exit 2 ;;
  esac
done

[ -n "$context" ] || { echo "kubeconfig-repin: --context is required" >&2; exit 2; }
[ -n "$out" ] || { echo "kubeconfig-repin: --out is required" >&2; exit 2; }
if [ -n "$check" ] && [ "$context" != "$check" ]; then
  echo "kubeconfig-repin: context '$context' is not the expected '$check'" >&2
  exit 1
fi

mkdir -p "$(dirname "$out")"
umask 077
tmp=$(mktemp "$out.tmp.XXXXXX")
trap 'rm -f "$tmp"' EXIT

# Read the host configuration explicitly: the caller's KUBECONFIG may already
# point at the stale pinned file.
env -u KUBECONFIG kubectl config view --context "$context" --minify --raw > "$tmp"
chmod 600 "$tmp"

if ! env -u KUBECONFIG kubectl --kubeconfig "$tmp" get --raw /version >/dev/null 2>&1; then
  echo "kubeconfig-repin: the extracted config for '$context' does not authenticate" >&2
  exit 1
fi

mv "$tmp" "$out"
trap - EXIT
echo "kubeconfig-repin: wrote $out for context $context"
