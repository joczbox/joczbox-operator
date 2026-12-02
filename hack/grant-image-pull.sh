#!/usr/bin/env bash
# Grant one installation's ServiceAccounts pull rights in the image namespace.
#
# An installation in its own namespace cannot pull the operator, seed, publish or
# sandbox images from the namespace that owns them: the roles are namespaced, so
# the grant must live beside the images. Without it the pods fail with
# "authentication required".
#
# Usage:
#   hack/grant-image-pull.sh --installation joczbox-prod --image-namespace joczbox \
#     --gateway-namespace openshell-xxxxxxxx --scope prod [--dry-run]
#
# Creates (idempotently):
#   <installation>-<sa>-puller  in the image namespace, for each SA
#   <installation>-sandbox-puller for <gateway-namespace>-<scope>:openshell-gateway-sandbox
set -uo pipefail

installation=""
image_namespace=${JOCZBOX_IMAGE_NAMESPACE:-joczbox}
gateway_namespace=""
scope=""
dry_run=0

while [[ $# -gt 0 ]]; do
  case $1 in
    --installation) installation=${2:?}; shift 2 ;;
    --image-namespace) image_namespace=${2:?}; shift 2 ;;
    --gateway-namespace) gateway_namespace=${2:?}; shift 2 ;;
    --scope) scope=${2:?}; shift 2 ;;
    --dry-run) dry_run=1; shift ;;
    -h|--help) sed -n '2,17p' "$0"; exit 0 ;;
    *) echo "grant-image-pull: unknown option: $1" >&2; exit 2 ;;
  esac
done

fail() { echo "grant-image-pull: $*" >&2; exit 1; }
[[ -n $installation && -n $image_namespace && -n $gateway_namespace && -n $scope ]] ||
  fail "--installation, --image-namespace, --gateway-namespace and --scope are required"
command -v oc >/dev/null || fail "oc is not on PATH"

grant() { # binding namespace:name [namespace]
  local binding=$1 subject_ns=$2 subject_name=$3
  if [[ $dry_run -eq 1 ]]; then
    echo "  + rolebinding $binding in $image_namespace for $subject_ns:$subject_name"
    return 0
  fi
  oc create rolebinding "$binding" -n "$image_namespace" \
    --clusterrole=system:image-puller \
    --serviceaccount="$subject_ns:$subject_name" \
    --dry-run=client -o yaml | oc apply -f - >/dev/null ||
    fail "cannot grant $binding"
  echo "  granted $binding for $subject_ns:$subject_name"
}

for sa in joczbox-operator-controller-manager joczbox-seed joczbox-publish; do
  grant "${installation}-${sa}-puller" "$installation" "$sa"
done
grant "${installation}-sandbox-puller" "${gateway_namespace}-${scope}" openshell-gateway-sandbox

if [[ $dry_run -eq 1 ]]; then
  echo "dry run: nothing was changed"
else
  echo "grant-image-pull: $installation can pull from $image_namespace"
fi
