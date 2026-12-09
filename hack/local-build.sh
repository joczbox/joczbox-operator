#!/usr/bin/env bash
# Build the operator image locally and push it to the OKD internal registry.
#
# Preferred over hack/live-build.sh: the cluster is shared, and in-cluster
# builds are much slower than a local build plus a push.
#
# Usage:
#   hack/local-build.sh                  # build + push, print the internal ref
#   hack/local-build.sh --deploy         # also roll the manager onto it
#   hack/local-build.sh --deploy --relay # also roll the relay onto it
#
# Environment:
#   NAMESPACE        image namespace and deployment namespace (default joczbox)
#   IMAGE            repository name (default joczbox-operator)
#   TAG              image tag (default the short git commit)
#   REGISTRY_ROUTE   internal registry route (default the OKD default route)
#   PLATFORM         build platform (default linux/amd64)
set -euo pipefail

root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
cd "$root"

NAMESPACE=${NAMESPACE:-joczbox}
IMAGE=${IMAGE:-joczbox-operator}
TAG=${TAG:-$(git rev-parse --short HEAD 2>/dev/null || echo dev)}
REGISTRY_ROUTE=${REGISTRY_ROUTE:?REGISTRY_ROUTE must point at your internal registry route (e.g. registry.example.com)}
PLATFORM=${PLATFORM:-linux/amd64}

deploy=0
relay=0
for arg in "$@"; do
  case "$arg" in
    --deploy) deploy=1 ;;
    --relay) relay=1 ;;
    -h|--help) sed -n '2,17p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'; exit 0 ;;
    *) echo "local-build: unknown argument: $arg" >&2; exit 2 ;;
  esac
done

command -v podman >/dev/null || { echo "local-build: podman is not on PATH" >&2; exit 1; }
command -v oc >/dev/null || { echo "local-build: oc is not on PATH" >&2; exit 1; }
oc whoami >/dev/null || { echo "local-build: not logged in to the cluster" >&2; exit 1; }

echo "local-build: building localhost/$IMAGE:$TAG ($PLATFORM)"
podman build --platform "$PLATFORM" -t "localhost/$IMAGE:$TAG" .

echo "local-build: picking up the cluster pull token"
podman login --tls-verify=false -u "$(oc whoami)" -p "$(oc whoami -t)" "$REGISTRY_ROUTE" >/dev/null

echo "local-build: pushing $REGISTRY_ROUTE/$NAMESPACE/$IMAGE:$TAG"
podman tag "localhost/$IMAGE:$TAG" "$REGISTRY_ROUTE/$NAMESPACE/$IMAGE:$TAG"
podman push --tls-verify=false "$REGISTRY_ROUTE/$NAMESPACE/$IMAGE:$TAG"

internal="image-registry.openshift-image-registry.svc:5000/$NAMESPACE/$IMAGE:$TAG"
echo "local-build: $internal"

if [ "$deploy" -eq 1 ]; then
  oc -n "$NAMESPACE" set image deploy/joczbox-operator-controller-manager manager="$internal"
  oc -n "$NAMESPACE" rollout status deploy/joczbox-operator-controller-manager --timeout=300s
fi
if [ "$relay" -eq 1 ]; then
  oc -n "$NAMESPACE" set image deploy/joczbox-ssh-relay relay="$internal"
  oc -n "$NAMESPACE" rollout status deploy/joczbox-ssh-relay --timeout=180s
fi
