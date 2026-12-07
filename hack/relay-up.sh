#!/usr/bin/env bash
# Deploy the pre-deployed SSH relay on the operator image digest.
#
# The operator image carries both /manager and /relay. This applies
# config/relay and points the relay at the image the manager is already
# running, so no separate image build is needed.
#
# Usage:
#   hack/local-build.sh --deploy   # build/push locally, deploy the manager
#   hack/relay-up.sh               # deploy the relay on the same image
set -euo pipefail

root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
cd "$root"

NAMESPACE=${NAMESPACE:-joczbox}
DEPLOYMENT=${DEPLOYMENT:-joczbox-ssh-relay}
MANAGER_DEPLOYMENT=${MANAGER_DEPLOYMENT:-joczbox-operator-controller-manager}

command -v oc >/dev/null || { echo "relay-up: oc is not on PATH" >&2; exit 1; }
oc whoami >/dev/null || { echo "relay-up: not logged in to the cluster" >&2; exit 1; }

# The manager image carries both /manager and /relay. Use the image the manager
# is already running (local build or in-cluster build), so the relay never
# drifts from the controller.
image=${IMAGE:-$(oc -n "$NAMESPACE" get deploy "$MANAGER_DEPLOYMENT" -o jsonpath='{.spec.template.spec.containers[0].image}')}
if [ -z "$image" ]; then
  echo "relay-up: cannot read the manager image; run hack/local-build.sh --deploy first" >&2
  exit 1
fi

echo "relay-up: applying config/relay with $image"
oc apply -k config/relay
oc -n "$NAMESPACE" set image "deploy/$DEPLOYMENT" relay="$image"
oc -n "$NAMESPACE" rollout status "deploy/$DEPLOYMENT" --timeout=180s
oc -n "$NAMESPACE" get deploy "$DEPLOYMENT" -o jsonpath='{.metadata.name} {.spec.template.spec.containers[0].image}{"\n"}'
