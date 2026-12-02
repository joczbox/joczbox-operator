#!/usr/bin/env bash
# Mint a fresh one-time pairing link and print it.
#
#   hack/pairing-link.sh <workspace> [namespace]
#
# Pairing links work once and expire in five minutes, so this asks the operator
# for a new one (the joczbox.kieley.io/pair annotation), waits for the Secret to
# be refreshed, and prints the URL. The URL is written to stdout only; the expiry
# goes to stderr.
set -euo pipefail

name=${1:-}
namespace=${2:-${WORKSPACE_NAMESPACE:-joczbox}}
if [ -z "$name" ]; then
  sed -n '2,9p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//' >&2
  exit 2
fi

secret="joczbox-pairing-$name"
annotation() {
  kubectl -n "$namespace" get secret "$secret" \
    -o jsonpath="{.metadata.annotations.joczbox\\.kieley\\.io/$1}" 2>/dev/null || true
}

kubectl -n "$namespace" get jbws "$name" >/dev/null

before=$(annotation refreshed-at)
kubectl -n "$namespace" annotate "jbws/$name" \
  "joczbox.kieley.io/pair=$(date +%s)" --overwrite >/dev/null

# The operator mints on reconcile; an annotation-only change may wait for the
# 60-second resync, so the old 20-second window missed valid links.
now=""
for _ in $(seq 1 90); do
  now=$(annotation refreshed-at)
  if [ -n "$now" ] && [ "$now" != "$before" ]; then
    break
  fi
  sleep 1
done
if [ -z "$now" ] || [ "$now" = "$before" ]; then
  echo "pairing-link: no fresh link after 90s" >&2
  echo "pairing-link: check that the operator runs with --enable-writes and the sandbox is Ready" >&2
  exit 1
fi

kubectl -n "$namespace" get secret "$secret" -o jsonpath='{.data.url}' | base64 -d
echo
echo "pairing-link: single use; expires $(annotation expires-at)" >&2
