#!/usr/bin/env bash
# Build the operator image in-cluster and optionally deploy the resulting digest.
#
#   hack/live-build.sh            # build only; print the image reference
#   hack/live-build.sh --deploy   # build, set the deployment image, wait
#
# Environment:
#   NAMESPACE          namespace of the build and deployment (default joczbox)
#   BUILD_NAME         BuildConfig name (default joczbox-operator)
#   DEPLOYMENT         Deployment name (default joczbox-operator-controller-manager)
#   IMAGE_REPOSITORY   image repository (default the internal registry for NAMESPACE/BUILD_NAME)
#
# Builds from the working tree, so commit before deploying if you need a
# traceable digest.
set -euo pipefail

root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
cd "$root"

namespace=${NAMESPACE:-joczbox}
build=${BUILD_NAME:-joczbox-operator}
deployment=${DEPLOYMENT:-joczbox-operator-controller-manager}
repository=${IMAGE_REPOSITORY:-registry.example.com/$namespace/$build}

deploy=0
case "${1:-}" in
  "") ;;
  --deploy) deploy=1 ;;
  -h|--help) sed -n '2,14p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'; exit 0 ;;
  *) echo "live-build: unknown argument $1" >&2; exit 2 ;;
esac

command -v oc >/dev/null || { echo "live-build: oc is not on PATH" >&2; exit 1; }
command -v kubectl >/dev/null || { echo "live-build: kubectl is not on PATH" >&2; exit 1; }
oc whoami >/dev/null || { echo "live-build: not logged in to the cluster" >&2; exit 1; }

mkdir -p .opencode/tmp
archive=$(mktemp .opencode/tmp/ctx.XXXXXX.tgz)
trap 'rm -f "$archive"' EXIT
tar -czf "$archive" \
  --exclude=.git --exclude=bin --exclude=.opencode --exclude=cover.out --exclude=testbin \
  -C "$root" .

oc start-build "$build" --from-archive="$archive" -n "$namespace" --follow
digest=$(kubectl -n "$namespace" get istag "$build:latest" -o jsonpath='{.image.metadata.name}')
image="$repository@$digest"
echo "live-build: image $image"

if [ "$deploy" -eq 1 ]; then
  kubectl -n "$namespace" set image "deploy/$deployment" manager="$image"
  kubectl -n "$namespace" rollout status "deploy/$deployment" --timeout=240s
  echo "live-build: deployed $deployment"
  # The drift check runs the same binary; keep it on the same digest.
  if kubectl -n "$namespace" get cronjob verify >/dev/null 2>&1; then
    kubectl -n "$namespace" set image cronjob/verify verify="$image"
    echo "live-build: pinned CronJob verify to the same image"
  fi
fi
