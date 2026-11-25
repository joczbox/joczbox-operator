#!/usr/bin/env bash
# Capture a normalised, optionally redacted view of a Workspace's status.
#
#   hack/capture-golden.sh [--redact-hosts] [--from-file FILE] [--workspace NS/NAME]
#
# Output is stable across reconciles: volatile metadata (resourceVersion,
# generation) and timestamp fields are removed, lists are sorted, and with
# --redact-hosts every hostname becomes a fixed placeholder so a fixture can be
# committed without publishing the platform's addresses.
#
# Defaults: namespace joczbox, workspace joczbox (override with --workspace or
# WORKSPACE_NAMESPACE / WORKSPACE_NAME).
set -euo pipefail

root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
namespace=${WORKSPACE_NAMESPACE:-joczbox}
name=${WORKSPACE_NAME:-joczbox}
redact=0
source_file=""

usage() {
  sed -n '2,14p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'
}

while [ $# -gt 0 ]; do
  case "$1" in
    --redact-hosts) redact=1; shift ;;
    --from-file)
      [ $# -ge 2 ] || { echo "capture-golden: --from-file needs a path" >&2; exit 2; }
      source_file=$2
      shift 2
      ;;
    --workspace)
      [ $# -ge 2 ] || { echo "capture-golden: --workspace needs NS/NAME" >&2; exit 2; }
      namespace=${2%%/*}
      name=${2##*/}
      shift 2
      ;;
    -h|--help) usage; exit 0 ;;
    *) echo "capture-golden: unknown argument $1" >&2; usage >&2; exit 2 ;;
  esac
done

if ! command -v jq >/dev/null 2>&1; then
  echo "capture-golden: jq is required" >&2
  exit 1
fi

if [ -n "$source_file" ]; then
  [ -r "$source_file" ] || { echo "capture-golden: cannot read $source_file" >&2; exit 1; }
  document=$(cat "$source_file")
else
  if ! document=$(kubectl -n "$namespace" get jbws "$name" -o json 2>/dev/null); then
    echo "capture-golden: no workspace $namespace/$name; deploy first (docs/shadow-runbook.md) or pass --from-file" >&2
    exit 1
  fi
fi

jq -S --argjson redact "$redact" '
  # Redact only the host. Scheme, port and path are part of the contract, so a
  # port regression must still fail parity after redaction.
  def redact_host($placeholder):
    if test("://") then sub("//[^/:]+"; "//" + $placeholder)
    else sub("^[^:]+"; $placeholder)
    end;

  .status
  | del(.observedGeneration, .boundGeneration)
  | .conditions = ((.conditions // [])
      | map(del(.lastTransitionTime, .observedGeneration))
      | sort_by(.type))
  | .exposedServices = ((.exposedServices // [])
      | map(if $redact == 1 then .url |= redact_host("example.test") else . end)
      | sort_by(.name))
  | if $redact == 1 then
      (.gateway.endpoint // "") |= redact_host("gateway.example")
      | (if .gateway.address then .gateway.address |= redact_host("gateway.example") else . end)
    else . end
' <<<"$document"
