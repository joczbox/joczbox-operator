#!/usr/bin/env bash
# Fill one installation's site-specific operator arguments and images.
#
# The kustomize overlay is generic on purpose — it must not carry cluster URLs —
# and kustomize rewrites resource *namespaces*, not the `--namespace` **argument**.
# Apply the overlay, then run this. Without it a new installation is configured to
# watch the wrong namespace with placeholder endpoints.
#
# The Gateway is named by --route-gateway. It is the Gateway API **Gateway**, not
# its listener: the listener is --route-section.
#
# Usage:
#   hack/apply-site-args.sh --namespace joczbox-prod --scope prod \
#     --hypershell-url http://hypershell-api-server.hypershell.svc.cluster.local:8000 \
#     --gateway-name dev-gateway --base-domain gw.example.com \
#     --route-gateway openshell-grpc-gateway \
#     [--route-gateway-namespace openshift-ingress] [--route-section grpc] \
#     [--public-scheme https] [--public-port 443] \
#     [--operator-image <ref>] [--job-image <ref>] [--dry-run]
set -uo pipefail

namespace=""
scope=""
hypershell=""
gateway=""
base_domain=""
route_gateway=""
route_gateway_namespace="openshift-ingress"
route_section="grpc"
public_scheme="https"
public_port="443"
legacy_listener=""
operator_image=""
job_image=""
devcontainer_relay_endpoint=${JOCZBOX_DEVCONTAINER_RELAY_ENDPOINT:-}
devcontainer_relay_target=${JOCZBOX_DEVCONTAINER_RELAY_TARGET:-}
deployment=${JOCZBOX_DEPLOYMENT:-joczbox-operator-controller-manager}
dry_run=0

while [[ $# -gt 0 ]]; do
  case $1 in
    --namespace) namespace=${2:?}; shift 2 ;;
    --scope) scope=${2:?}; shift 2 ;;
    --hypershell-url) hypershell=${2:?}; shift 2 ;;
    --gateway-name) gateway=${2:?}; shift 2 ;;
    --base-domain) base_domain=${2:?}; shift 2 ;;
    --route-gateway) route_gateway=${2:?}; shift 2 ;;
    --route-gateway-namespace) route_gateway_namespace=${2:?}; shift 2 ;;
    --route-section) route_section=${2:?}; shift 2 ;;
    --public-scheme) public_scheme=${2:?}; shift 2 ;;
    --public-port) public_port=${2:?}; shift 2 ;;
    --listener) legacy_listener=${2:?}; shift 2 ;;
    --operator-image) operator_image=${2:?}; shift 2 ;;
    --job-image) job_image=${2:?}; shift 2 ;;
    --devcontainer-relay-endpoint) devcontainer_relay_endpoint=${2:?}; shift 2 ;;
    --devcontainer-relay-target) devcontainer_relay_target=${2:?}; shift 2 ;;
    --deployment) deployment=${2:?}; shift 2 ;;
    --dry-run) dry_run=1; shift ;;
    -h|--help) sed -n '2,20p' "$0"; exit 0 ;;
    *) echo "apply-site-args: unknown option: $1" >&2; exit 2 ;;
  esac
done

fail() { echo "apply-site-args: $*" >&2; exit 1; }

if [[ -n $legacy_listener ]]; then
  echo "apply-site-args: --listener is deprecated; using --route-section=$legacy_listener" >&2
  route_section=$legacy_listener
fi
case "$public_scheme" in
  http|https) ;;
  *) fail "--public-scheme must be http or https" ;;
esac
[[ $public_port =~ ^[0-9]+$ ]] && ((public_port >= 1 && public_port <= 65535)) ||
  fail "--public-port must be 1-65535"

for pair in "namespace:$namespace" "scope:$scope" "hypershell-url:$hypershell" \
  "gateway-name:$gateway" "base-domain:$base_domain" \
  "route-gateway:$route_gateway" "route-gateway-namespace:$route_gateway_namespace" \
  "route-section:$route_section"; do
  [[ -n ${pair#*:} ]] || fail "--${pair%%:*} is required"
done

# The repository's example values are placeholders. Accepting one would produce
# an installation that looks configured and reaches nothing.
case "$hypershell$gateway$base_domain$route_gateway" in
  *example.com*|*example-gateway*)
    fail "a placeholder site value was passed (example.com / example-gateway)" ;;
esac

command -v oc >/dev/null || fail "oc is not on PATH"

current=$(oc get deploy -n "$namespace" "$deployment" -o jsonpath='{.spec.template.spec.containers[0].image}' 2>/dev/null || true)
[[ -n $current ]] || fail "deployment $namespace/$deployment not found; apply the install overlay first"

args=$(oc get deploy -n "$namespace" "$deployment" -o json | jq -c \
  --arg ns "$namespace" --arg hs "$hypershell" --arg gw "$gateway" \
  --arg dom "$base_domain" --arg rg "$route_gateway" --arg rgn "$route_gateway_namespace" \
  --arg rs "$route_section" --arg ps "$public_scheme" --arg pp "$public_port" \
  --arg scope "$scope" --arg job "$job_image" \
  --arg dre "$devcontainer_relay_endpoint" --arg drt "$devcontainer_relay_target" '
  .spec.template.spec.containers[0].args
  | map(select(test("^--(namespace|credential-secret|hypershell-url|gateway-name|gateway-base-domain|route-gateway|route-gateway-namespace|route-section|gateway-public-scheme|gateway-public-port|gateway-listener|openshell-workspace|job-image|devcontainer-relay-endpoint|devcontainer-relay-target)=") | not))
  + ["--namespace=" + $ns,
     "--credential-secret=" + $ns + "/joczbox-operator-oidc",
     "--hypershell-url=" + $hs,
     "--gateway-name=" + $gw,
     "--gateway-base-domain=" + $dom,
     "--route-gateway=" + $rg,
     "--route-gateway-namespace=" + $rgn,
     "--route-section=" + $rs,
     "--gateway-public-scheme=" + $ps,
     "--gateway-public-port=" + $pp,
     "--openshell-workspace=" + $scope]
  + (if $job == "" then [] else ["--job-image=" + $job] end)
  + (if $dre == "" then [] else ["--devcontainer-relay-endpoint=" + $dre] end)
  + (if $drt == "" then [] else ["--devcontainer-relay-target=" + $drt] end)
  | unique')

if [[ $dry_run -eq 1 ]]; then
  printf '%s\n' "$args" | jq -r '.[] | select(test("namespace=|credential-secret=|hypershell|gateway-name|base-domain|route-gateway|route-section|public-|workspace=|job-image"))'
  [[ -n $operator_image ]] && echo "operator image would be $operator_image"
  echo "dry run: nothing was changed"
  exit 0
fi

oc patch deploy -n "$namespace" "$deployment" --type=json \
  -p "$(jq -cn --argjson a "$args" '[{"op":"replace","path":"/spec/template/spec/containers/0/args","value":$a}]')" >/dev/null ||
  fail "cannot patch the arguments"

if [[ -n $operator_image ]]; then
  oc set image -n "$namespace" "deploy/$deployment" "manager=$operator_image" >/dev/null ||
    fail "cannot set the operator image"
fi

oc rollout status -n "$namespace" "deploy/$deployment" --timeout=180s >/dev/null ||
  fail "rollout did not finish"

oc get deploy -n "$namespace" "$deployment" -o json | jq -r '
  "image=" + (.spec.template.spec.containers[0].image | split("@")[1]),
  (.spec.template.spec.containers[0].args[] | select(test("namespace=|credential-secret=|hypershell|gateway-name|base-domain|route-gateway|route-section|public-|workspace=|job-image")))'
