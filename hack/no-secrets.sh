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
  -e '(^|[^A-Za-z_])(GH_TOKEN|GITHUB_TOKEN|FORGEJO_TOKEN|PUSH_TOKEN|OPENCODE_SERVER_PASSWORD|CLIENT_SECRET|client-secret|password)[[:space:]]*[:=][[:space:]]*[^ "$<{(%]' \
  --include='*.go' --include='*.yaml' --include='*.yml' --include='*.json' --include='*.md' \
  api config internal specs docs hack 2>/dev/null |
  grep -vE '(KeyClientSecret|KeyClientID|client-secret"|secretKeyRef|_test\.go|no-secrets\.sh|openshell:resolve:env:)' >&2; then
  report "possible credential literal"
fi

# Token-shaped literals must never be committed. Test fixtures build these at
# runtime; a literal here would trip secret scanning.
if grep -rnE \
  -e 'ghp_[A-Za-z0-9]{36}' \
  -e 'github_pat_[A-Za-z0-9_]{20,}' \
  -e 'glpat-[A-Za-z0-9_-]{20,}' \
  -e 'AKIA[0-9A-Z]{16}' \
  --include='*.go' --include='*.yaml' --include='*.yml' --include='*.json' --include='*.md' \
  api config internal specs docs hack 2>/dev/null |
  grep -vE '(no-secrets\.sh|_test\.go|ghp_\$\(|ghp_%s|\[A-Za-z0-9\])' >&2; then
  report "token-shaped literal"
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
