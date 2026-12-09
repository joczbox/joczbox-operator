#!/usr/bin/env bash
# Create the jumpstarter devcontainer sandbox used by the two-sandbox SSH link.
#
# Builds the image locally (faster on the single-node OKD cluster), pushes it to
# the internal registry, and creates the sandbox with the OpenShell CLI. The
# sandbox is detached and runs `sleep infinity`; the gateway SSH service execs
# commands into it, so the image needs no sshd and no operator entrypoint shim.
#
# The source checkout follows the oczjflow convention at
# /sandbox/src/<git-host>/<org>/<repo> (for this project,
# /sandbox/src/github.com/jumpstarter-dev/jumpstarter). This script creates the
# sandbox; copy or clone the repo into that path afterwards.
#
# Usage:
#   hack/devcontainer-up.sh                 # create if missing
#   FORCE=1 hack/devcontainer-up.sh         # rebuild and recreate
#
# Environment:
#   JUMPSTARTER_DIR  jumpstarter checkout (default /wip/src/github.com/jumpstarter-dev/jumpstarter)
#   NAMESPACE        image namespace (default joczbox)
#   IMAGE            image repository name (default jumpstarter-devcontainer)
#   SANDBOX          sandbox name (default jumpstarter-dev)
#   GATEWAY          OpenShell gateway name (default okd)
#   WORKSPACE        OpenShell workspace scope (default dev)
#   CPU / MEMORY     sandbox limits (default 2 / 8Gi; the single node has a
#                    small free CPU budget, so 4 does not schedule)
#   PREWARM          image build arg (default 0: smaller, caches in /tmp at run time)
set -euo pipefail

JUMPSTARTER_DIR=${JUMPSTARTER_DIR:-/wip/src/github.com/jumpstarter-dev/jumpstarter}
NAMESPACE=${NAMESPACE:-joczbox}
IMAGE=${IMAGE:-jumpstarter-devcontainer}
TAG=${TAG:-latest}
SANDBOX=${SANDBOX:-jumpstarter-dev}
GATEWAY=${GATEWAY:-okd}
WORKSPACE=${WORKSPACE:-dev}
CPU=${CPU:-2}
MEMORY=${MEMORY:-8Gi}
PREWARM=${PREWARM:-0}
REGISTRY_ROUTE=${REGISTRY_ROUTE:?REGISTRY_ROUTE must point at your internal registry route (e.g. registry.example.com)}
FORCE=${FORCE:-0}

command -v oc >/dev/null || { echo "devcontainer-up: oc is not on PATH" >&2; exit 1; }
command -v podman >/dev/null || { echo "devcontainer-up: podman is not on PATH" >&2; exit 1; }
command -v openshell >/dev/null || { echo "devcontainer-up: openshell is not on PATH" >&2; exit 1; }
[ -f "$JUMPSTARTER_DIR/.devcontainer/openshell/Containerfile" ] ||
  { echo "devcontainer-up: no Containerfile under $JUMPSTARTER_DIR" >&2; exit 1; }
[ -f "$JUMPSTARTER_DIR/.devcontainer/openshell/sandbox-policy.yaml" ] ||
  { echo "devcontainer-up: no sandbox policy under $JUMPSTARTER_DIR" >&2; exit 1; }

exists=0
if openshell -g "$GATEWAY" --workspace "$WORKSPACE" sandbox list 2>/dev/null |
  awk '{print $1}' | grep -qx "$SANDBOX"; then
  exists=1
fi
if [ "$exists" -eq 1 ]; then
  if [ "$FORCE" != 1 ]; then
    echo "devcontainer-up: sandbox $SANDBOX already exists (FORCE=1 to recreate)"
    exit 0
  fi
  echo "devcontainer-up: deleting $SANDBOX"
  openshell -g "$GATEWAY" --workspace "$WORKSPACE" sandbox delete "$SANDBOX"
fi

echo "devcontainer-up: building localhost/$IMAGE:$TAG"
podman build --platform linux/amd64 \
  --build-arg TARGETARCH=amd64 --build-arg PREWARM="$PREWARM" \
  -f "$JUMPSTARTER_DIR/.devcontainer/openshell/Containerfile" \
  -t "localhost/$IMAGE:$TAG" "$JUMPSTARTER_DIR"

echo "devcontainer-up: pushing to $REGISTRY_ROUTE/$NAMESPACE/$IMAGE:$TAG"
podman login --tls-verify=false -u "$(oc whoami)" -p "$(oc whoami -t)" "$REGISTRY_ROUTE" >/dev/null
podman tag "localhost/$IMAGE:$TAG" "$REGISTRY_ROUTE/$NAMESPACE/$IMAGE:$TAG"
podman push --tls-verify=false "$REGISTRY_ROUTE/$NAMESPACE/$IMAGE:$TAG"

INTERNAL="image-registry.openshift-image-registry.svc:5000/$NAMESPACE/$IMAGE:$TAG"
echo "devcontainer-up: creating sandbox $SANDBOX from $INTERNAL"
# The CLI's provisioning progress is a gRPC stream that the gateway resets at
# about 15s on 0.1.11. The create itself has already been accepted by then, so a
# non-zero exit is tolerated when the sandbox exists.
set +e
openshell -g "$GATEWAY" --workspace "$WORKSPACE" sandbox create \
  --name "$SANDBOX" \
  --from "$INTERNAL" \
  --cpu "$CPU" --memory "$MEMORY" \
  --policy "$JUMPSTARTER_DIR/.devcontainer/openshell/sandbox-policy.yaml" \
  --detach --restart-policy always --no-auto-providers --no-tty -- sleep infinity
create_rc=$?
set -e
if [ "$create_rc" -ne 0 ]; then
  if ! openshell -g "$GATEWAY" --workspace "$WORKSPACE" sandbox list 2>/dev/null |
    awk '{print $1}' | grep -qx "$SANDBOX"; then
    echo "devcontainer-up: create failed and sandbox is absent (rc=$create_rc)" >&2
    exit "$create_rc"
  fi
  echo "devcontainer-up: create stream reset; sandbox exists, continuing"
fi

echo "devcontainer-up: waiting for $SANDBOX"
for i in $(seq 1 60); do
  phase=$(openshell -g "$GATEWAY" --workspace "$WORKSPACE" sandbox list 2>/dev/null |
    awk -v n="$SANDBOX" '$1 == n { print $NF }')
  echo "  t=$((i * 5))s phase=${phase:-unknown}"
  [ "$phase" = "Ready" ] && break
  sleep 5
done
openshell -g "$GATEWAY" --workspace "$WORKSPACE" sandbox list
