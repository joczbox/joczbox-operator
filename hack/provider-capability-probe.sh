#!/usr/bin/env bash
# Probe whether two inference-capable provider profiles may coexist in one
# OpenShell workspace scope.
#
# The operator identity cannot run this: importing a profile or creating a
# provider needs the workspace `admin` role. Run it as an admin with a logged-in
# CLI (`openshell gateway login <name>`). It creates two throwaway profiles and
# two provider instances, prints what the gateway stored, then deletes all four.
#
# The probe endpoints point at 127.0.0.1, so no site address is ever involved.
#
# Usage: hack/provider-capability-probe.sh
#   GATEWAY_NAME  CLI gateway name (default: dev-gateway)
#   WORKSPACE     OpenShell workspace scope (default: default)
set -uo pipefail

gateway=${GATEWAY_NAME:-dev-gateway}
scope=${WORKSPACE:-default}
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

step() { printf 'STEP %-28s %s\n' "$1" "$2"; }
run() { # label command...
  local label=$1
  shift
  if "$@" >"$work/$label.out" 2>&1; then
    step "$label" ok
  else
    step "$label" "FAILED: $(tail -n 3 "$work/$label.out" 2>/dev/null | tr '\n' ' ')"
    return 1
  fi
}

gw() { openshell -g "$gateway" "$@"; }

write_profile() { # id capability-key
  local id=$1 key=$2
  {
    printf 'id: %s\n' "$id"
    printf 'display_name: Probe %s\n' "$id"
    printf 'description: Throwaway profile for a coexistence probe; safe to delete\n'
    printf 'category: Inference\n'
    printf '%s: true\n' "$key"
    printf 'endpoints:\n'
    printf '  - host: 127.0.0.1\n'
    printf '    port: 8080\n'
    printf '    protocol: rest\n'
    printf '    access: read-only\n'
    printf '    enforcement: enforce\n'
    printf 'binaries:\n'
    printf '  - "**/opencode"\n'
  } >"$work/$id.yaml"
}

if ! gw profile list >"$work/baseline.out" 2>&1; then
  step auth "cannot list profiles: $(tail -n 2 "$work/baseline.out" | tr '\n' ' ')"
  exit 1
fi
step baseline-profiles "$(grep -c '^- id=' "$work/baseline.out" 2>/dev/null || echo 0)"

# The proto field is `inference_capable`; the CLI shows it as `inference`.
write_profile zz-probe-inf-a inference_capable
write_profile zz-probe-inf-b inference_capable
if ! run import-a gw profile import --file "$work/zz-probe-inf-a.yaml"; then
  step retry "key=inference"
  write_profile zz-probe-inf-a inference
  write_profile zz-probe-inf-b inference
  run import-a gw profile import --file "$work/zz-probe-inf-a.yaml" || true
fi
run import-b gw profile import --file "$work/zz-probe-inf-b.yaml" || true

run listed gw profile list || true
step registered "$(grep -c 'zz-probe-inf-' "$work/listed.out" 2>/dev/null || echo 0)"
for id in a b; do
  run "describe-$id" gw profile describe "zz-probe-inf-$id" || true
  printf 'DETAIL describe-%s: %s\n' "$id" \
    "$(grep -iE 'inference|category' "$work/describe-$id.out" 2>/dev/null | tr '\n' ' ')"
done

run create-a gw provider create --name zz-probe-a --type zz-probe-inf-a || true
run create-b gw provider create --name zz-probe-b --type zz-probe-inf-b || true
run provider-list gw provider list || true
step providers "$(grep -c 'name=zz-probe' "$work/provider-list.out" 2>/dev/null || echo 0)"
printf 'DETAIL providers: %s\n' "$(grep 'zz-probe' "$work/provider-list.out" 2>/dev/null | tr '\n' ' ')"

run delete-providers gw provider delete zz-probe-a zz-probe-b || true
run delete-profiles gw profile delete zz-probe-inf-a zz-probe-inf-b || true
run leftovers gw profile list || true
step leftover-profiles "$(grep -c 'zz-probe' "$work/leftovers.out" 2>/dev/null || echo 0)"

echo
echo 'Reading: two profiles listed with inference capability and two providers'
echo 'created means the flag is not exclusive in a scope.'
