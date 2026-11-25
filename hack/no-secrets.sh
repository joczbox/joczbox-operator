#!/usr/bin/env bash
# Fail when credential-shaped material appears in source, manifests, specs or
# captured fixtures. S0 forbids secrets in status, events, logs and fixtures;
# this is the mechanical half of that promise.
#
# Usage: hack/no-secrets.sh
set -euo pipefail

root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
cd "$root"

status=0

report() {
  echo "no-secrets: $1" >&2
  status=1
}

# Literal credential assignments (a name followed by a value, not a reference).
if grep -rnE \
  -e '(^|[^A-Za-z_])(GH_TOKEN|GITHUB_TOKEN|OPENCODE_SERVER_PASSWORD|CLIENT_SECRET|client-secret|password)[[:space:]]*[:=][[:space:]]*[^ "$<{(]' \
  --include='*.go' --include='*.yaml' --include='*.yml' --include='*.json' --include='*.md' \
  api config internal specs docs hack 2>/dev/null |
  grep -vE '(KeyClientSecret|KeyClientID|client-secret"|secretKeyRef|_test\.go|no-secrets\.sh)' >&2; then
  report "possible credential literal"
fi

# Private keys and bearer tokens must never be committed.
if grep -rnE \
  -e '-----BEGIN [A-Z ]*PRIVATE KEY-----' \
  -e 'Bearer [A-Za-z0-9._-]{20,}' \
  --include='*.go' --include='*.yaml' --include='*.yml' --include='*.json' --include='*.md' \
  api config internal specs docs hack 2>/dev/null |
  grep -vE '(_test\.go|no-secrets\.sh|Bearer \+|"Bearer )' >&2; then
  report "private key or bearer token"
fi

# Captured fixtures must not contain the live workspace credentials.
if [ -d test/fixtures ]; then
  if grep -rnE '(client_secret|access_token|refresh_token)"?[[:space:]]*:[[:space:]]*"[^"]{8,}"' test/fixtures >&2; then
    report "credential value in a fixture"
  fi
fi

if [ "$status" -eq 0 ]; then
  echo "no-secrets: clean"
fi
exit "$status"
