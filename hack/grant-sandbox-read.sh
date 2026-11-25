#!/usr/bin/env bash
# Grant or revoke the opt-in agent-sandbox read for one workspace namespace.
#
# S0 does not read the Sandbox CR, so this is not part of the deployment. Use it
# only when the corroboration read exists in the binary, with the namespace the
# sandbox actually lives in:
#
#   hack/grant-sandbox-read.sh openshell-<gateway-id>-default
#   hack/grant-sandbox-read.sh --delete openshell-<gateway-id>-default
#
# The grant is `get` only and lives in that one namespace; nothing becomes
# cluster-scoped.
set -euo pipefail

root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
manifest="$root/config/cross-namespace/agent-sandbox-reader.yaml"
operator_namespace=${OPERATOR_NAMESPACE:-joczbox}
service_account=${SERVICE_ACCOUNT:-joczbox-operator-controller-manager}

usage() {
  echo "usage: $0 [--delete] <sandbox-namespace>" >&2
  exit 2
}

delete=0
if [ "${1:-}" = "--delete" ]; then
  delete=1
  shift
fi
namespace=${1:-}
[ -n "$namespace" ] || usage

# Refuse anything that is not an OpenShell workspace namespace: the grant is
# scoped to one, and a typo must not create a role somewhere else.
case "$namespace" in
  openshell-*-*)
    ;;
  *)
    echo "grant-sandbox-read: $namespace does not look like an OpenShell workspace namespace (openshell-<id>-<workspace>)" >&2
    exit 1
    ;;
esac

# Optional context assertion: when the workspace pins a cluster, never mutate a
# different one. Unset OKD_CONTEXT means the operator is being used elsewhere.
if [ -n "${OKD_CONTEXT:-}" ]; then
  current=$(kubectl config current-context 2>/dev/null || true)
  if [ "$current" != "$OKD_CONTEXT" ]; then
    echo "grant-sandbox-read: current context '$current' is not OKD_CONTEXT '$OKD_CONTEXT'" >&2
    exit 1
  fi
fi

if ! kubectl get namespace "$namespace" >/dev/null 2>&1; then
  echo "grant-sandbox-read: namespace $namespace does not exist" >&2
  exit 1
fi

render() {
  sed -e "s|__SANDBOX_NAMESPACE__|$namespace|g" \
      -e "s|namespace: joczbox$|namespace: $operator_namespace|" \
      -e "s|name: joczbox-operator-controller-manager$|name: $service_account|" \
      "$manifest"
}

if [ "$delete" -eq 1 ]; then
  render | kubectl delete --ignore-not-found -f -
  echo "grant-sandbox-read: revoked in $namespace"
  exit 0
fi

render | kubectl apply -f -

# Prove the grant is what we intended: one namespace, one verb.
if kubectl auth can-i list sandboxes -n "$namespace" \
    --as="system:serviceaccount:$operator_namespace:$service_account" >/dev/null 2>&1; then
  echo "grant-sandbox-read: list is allowed; revoke and keep the grant get-only" >&2
  exit 1
fi
kubectl auth can-i get sandboxes -n "$namespace" \
  --as="system:serviceaccount:$operator_namespace:$service_account" >/dev/null

echo "grant-sandbox-read: get granted in $namespace (no list, no watch, no cluster scope)"
