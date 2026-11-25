#!/usr/bin/env bash
# Tests for the golden capture/parity scripts. They are the fixture's only
# guard against silent shape changes, so they get their own offline test:
#
#   hack/check-golden-scripts.sh
#
# No cluster is needed; every case feeds capture-golden.sh --from-file.
set -euo pipefail

root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
cd "$root"

work=$(mktemp -d .opencode/tmp/golden-check.XXXXXX)
trap 'rm -rf "$work"' EXIT

failures=0
pass() { echo "ok   - $1"; }
fail() { echo "FAIL - $1" >&2; failures=$((failures + 1)); }

fixture() {
  local name=$1 url=$2 endpoint=$3 address=$4
  python3 - "$name" "$url" "$endpoint" "$address" <<'PY' > "$work/$name"
import json, sys
name, url, endpoint, address = sys.argv[1:5]
print(json.dumps({
    "metadata": {"name": "joczbox", "namespace": "joczbox", "resourceVersion": "1"},
    "status": {
        "phase": "Ready",
        "sandboxName": "sandbox-1",
        "gateway": {"name": "example-gateway", "namespace": "openshell-x",
                    "endpoint": endpoint, "address": address,
                    "version": "0.1.10", "reachable": True},
        "exposedServices": [{"name": "svc", "port": 15000, "url": url}],
        "policyVersion": 1,
        "conditions": [
            {"type": "Ready", "status": "True", "reason": "Reconciled",
             "message": "sandbox is ready", "lastTransitionTime": "2026-01-01T00:00:00Z"}
        ],
    },
}))
PY
}

fixture base "https://default--sandbox-1--svc.gw.example.com:8080/" \
  "grpcs://gw-openshell-x.gw.example.com:443" "gw-openshell-x.gw.example.com:443"
fixture host-drift "https://other-host.example:8080/" \
  "grpcs://gw-elsewhere.example:443" "gw-elsewhere.example:443"
fixture port-drift "https://default--sandbox-1--svc.gw.example.com:80/" \
  "grpcs://gw-openshell-x.gw.example.com:8443" "gw-openshell-x.gw.example.com:8443"

normalized=$("$root/hack/capture-golden.sh" --from-file "$work/base" --redact-hosts)
if grep -q 'example.test:8080' <<<"$normalized"; then
  pass "service URL keeps the port after redaction"
else
  fail "service URL lost its port: $(grep -o '"url": *"[^"]*"' <<<"$normalized" | head -1)"
fi
if grep -q 'grpcs://gateway.example:443' <<<"$normalized"; then
  pass "gateway endpoint keeps scheme and port"
else
  fail "gateway endpoint shape changed: $(grep -o '"endpoint": *"[^"]*"' <<<"$normalized" | head -1)"
fi
if grep -q 'gateway.example:443' <<<"$normalized"; then
  pass "gateway address keeps its port"
else
  fail "gateway address missing from the fixture"
fi

"$root/hack/capture-golden.sh" --from-file "$work/base" --redact-hosts > "$work/base.json"
"$root/hack/capture-golden.sh" --from-file "$work/host-drift" --redact-hosts > "$work/host.json"
"$root/hack/capture-golden.sh" --from-file "$work/port-drift" --redact-hosts > "$work/port.json"

if diff -q "$work/base.json" "$work/host.json" >/dev/null; then
  pass "a host change is redacted away"
else
  fail "a host change still differs after redaction"
fi

if "$root/hack/parity-diff.sh" --golden "$work/base.json" --actual "$work/port.json" >/dev/null 2>&1; then
  fail "a port change passed parity"
else
  pass "a port change fails parity"
fi

if "$root/hack/parity-diff.sh" --golden "$work/base.json" --actual "$work/host-drift" >/dev/null 2>&1; then
  pass "host-only drift passes parity"
else
  fail "host-only drift failed parity"
fi

if [ "$failures" -ne 0 ]; then
  echo "check-golden-scripts: $failures failure(s)" >&2
  exit 1
fi
echo "check-golden-scripts: clean"
