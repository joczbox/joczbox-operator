#!/usr/bin/env bash
# Grant or revoke the operator's route ownership in one gateway namespace.
#
#   hack/grant-route-role.sh <gateway-namespace>
#   hack/grant-route-role.sh --delete <gateway-namespace>
#
# The gateway namespace is dynamic (openshell-<id>), so this is a bootstrap step,
# not part of the operator's own RBAC. The grant is a Role, limited to
# HTTPRoutes and BackendTrafficPolicies.
set -euo pipefail

root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
manifest="$root/config/bootstrap/gateway-route-role.yaml"
operator_namespace=${OPERATOR_NAMESPACE:-joczbox}
service_account=${SERVICE_ACCOUNT:-joczbox-operator-controller-manager}

usage() {
  echo "usage: $0 [--delete] <gateway-namespace>" >&2
  exit 2
}

delete=0
if [ "${1:-}" = "--delete" ]; then
  delete=1
  shift
fi
namespace=${1:-}
[ -n "$namespace" ] || usage

case "$namespace" in
  openshell-*)
    ;;
  *)
    echo "grant-route-role: $namespace does not look like an OpenShell gateway namespace (openshell-<id>)" >&2
    exit 1
    ;;
esac

if ! kubectl get namespace "$namespace" >/dev/null 2>&1; then
  echo "grant-route-role: namespace $namespace does not exist" >&2
  exit 1
fi

if [ -n "${OKD_CONTEXT:-}" ]; then
  current=$(kubectl config current-context 2>/dev/null || true)
  [ "$current" = "$OKD_CONTEXT" ] || {
    echo "grant-route-role: current context '$current' is not OKD_CONTEXT '$OKD_CONTEXT'" >&2
    exit 1
  }
fi

render() {
  sed -e "s|__GATEWAY_NAMESPACE__|$namespace|g" \
      -e "s|namespace: joczbox$|namespace: $operator_namespace|" \
      -e "s|name: $service_account$|name: $service_account|" \
      "$manifest"
}

if [ "$delete" -eq 1 ]; then
  render | kubectl delete --ignore-not-found -f -
  echo "grant-route-role: revoked in $namespace"
  exit 0
fi

render | kubectl apply -f -

subject="system:serviceaccount:$operator_namespace:$service_account"
if ! kubectl auth can-i create httproutes.gateway.networking.k8s.io -n "$namespace" --as="$subject" >/dev/null; then
  echo "grant-route-role: HTTPRoute create is still denied for $subject" >&2
  exit 1
fi
if kubectl auth can-i create sandboxes.agents.x-k8s.io -n "$namespace" --as="$subject" >/dev/null; then
  echo "grant-route-role: the operator can create Sandbox resources; revoke and keep the grant route-only" >&2
  exit 1
fi

echo "grant-route-role: HTTPRoute/BackendTrafficPolicy granted in $namespace (no sandbox, no cluster scope)"
