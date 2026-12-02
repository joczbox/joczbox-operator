#!/usr/bin/env bash
# Fill one installation's site-specific operator arguments and images.
#
# The kustomize overlay is generic on purpose — it must not carry cluster URLs —
# and kustomize rewrites resource *namespaces*, not the `--namespace` **argument**.
# Apply the overlay, then run this. Without it a new installation is configured to
# watch the wrong namespace with placeholder endpoints.
#
# Usage:
#   hack/apply-site-args.sh --namespace joczbox-prod --scope prod \
#     --hypershell-url http://hypershell-api-server.hypershell.svc.cluster.local:8000 \
#     --gateway-name dev-gateway --base-domain gw.example.com --listener grpc \
#     [--operator-image <ref>] [--job-image <ref>] [--dry-run]
set -uo pipefail

namespace=""
scope=""
hypershell=""
gateway=""
base_domain=""
listener=""
operator_image=""
job_image=""
deployment=${JOCZBOX_DEPLOYMENT:-joczbox-operator-controller-manager}
dry_run=0

while [[ $# -gt 0 ]]; do
  case $1 in
    --namespace) namespace=${2:?}; shift 2 ;;
    --scope) scope=${2:?}; shift 2 ;;
    --hypershell-url) hypershell=${2:?}; shift 2 ;;
    --gateway-name) gateway=${2:?}; shift 2 ;;
    --base-domain) base_domain=${2:?}; shift 2 ;;
    --listener) listener=${2:?}; shift 2 ;;
    --operator-image) operator_image=${2:?}; shift 2 ;;
    --job-image) job_image=${2:?}; shift 2 ;;
    --deployment) deployment=${2:?}; shift 2 ;;
    --dry-run) dry_run=1; shift ;;
    -h|--help) sed -n '2,16p' "$0"; exit 0 ;;
    *) echo "apply-site-args: unknown option: $1" >&2; exit 2 ;;
  esac
done

fail() { echo "apply-site-args: $*" >&2; exit 1; }

for pair in "namespace:$namespace" "scope:$scope" "hypershell-url:$hypershell" \
            "gateway-name:$gateway" "base-domain:$base_domain" "listener:$listener"; do
  [[ -n ${pair#*:} ]] || fail "--${pair%%:*} is required"
done

# The repository's example values are placeholders. Accepting one would produce
# an installation that looks configured and reaches nothing.
case "$hypershell$gateway$base_domain" in
  *example.com*|*example-gateway*)
    fail "a placeholder site value was passed (example.com / example-gateway)" ;;
esac

command -v oc >/dev/null || fail "oc is not on PATH"

current=$(oc get deploy -n "$namespace" "$deployment" -o jsonpath='{.spec.template.spec.containers[0].image}' 2>/dev/null || true)
[[ -n $current ]] || fail "deployment $namespace/$deployment not found; apply the install overlay first"

args=$(oc get deploy -n "$namespace" "$deployment" -o json | jq -c \
  --arg ns "$namespace" --arg hs "$hypershell" --arg gw "$gateway" \
  --arg dom "$base_domain" --arg lis "$listener" --arg scope "$scope" --arg job "$job_image" '
  .spec.template.spec.containers[0].args
  | map(select(test("^--(namespace|credential-secret|hypershell-url|gateway-name|gateway-base-domain|gateway-listener|openshell-workspace|job-image)=") | not))
  + ["--namespace=" + $ns,
     "--credential-secret=" + $ns + "/joczbox-operator-oidc",
     "--hypershell-url=" + $hs,
     "--gateway-name=" + $gw,
     "--gateway-base-domain=" + $dom,
     "--gateway-listener=" + $lis,
     "--openshell-workspace=" + $scope]
  + (if $job == "" then [] else ["--job-image=" + $job] end)
  | unique')

if [[ $dry_run -eq 1 ]]; then
  printf '%s\n' "$args" | jq -r '.[] | select(test("namespace=|credential-secret=|hypershell|gateway-name|base-domain|listener|workspace=|job-image"))'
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
  (.spec.template.spec.containers[0].args[] | select(test("namespace=|credential-secret=|hypershell|gateway-name|base-domain|listener|workspace=|job-image")))'
