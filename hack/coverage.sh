#!/usr/bin/env bash
# Coverage ratchet: fail when a package drops below its recorded floor.
#
# The floors are a ratchet, not a target: raise a number when coverage improves
# and never lower it. `make test` writes the profile this reads.
#
# Usage: hack/coverage.sh [coverage-profile]
set -euo pipefail

root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
cd "$root"

profile=${1:-cover.out}
baseline=hack/coverage-baseline.txt

if [ ! -f "$profile" ]; then
  echo "coverage: $profile not found; run make test first" >&2
  exit 1
fi
if [ ! -f "$baseline" ]; then
  echo "coverage: $baseline not found" >&2
  exit 1
fi

module=$(go list -m)

awk -v baseline="$baseline" -v module="$module" '
BEGIN {
  while ((getline line < baseline) > 0) {
    if (line ~ /^[[:space:]]*#/ || line ~ /^[[:space:]]*$/) continue
    split(line, fields, /[[:space:]]+/)
    floor[fields[1]] = fields[2] + 0
  }
}
/^mode:/ { next }
{
  # path/file.go:startLine.startCol,endLine.endCol numStmt count
  file = $1
  sub(/:[0-9]+\.[0-9]+,[0-9]+\.[0-9]+$/, "", file)
  pkg = file
  sub(/\/[^\/]+$/, "", pkg)
  sub("^" module "/", "", pkg)
  statements = $2 + 0
  hits = $3 + 0

  total[pkg] += statements
  if (hits > 0) covered[pkg] += statements
  if (!(pkg in seen)) { seen[pkg] = 1; order[++count] = pkg }
}
END {
  status = 0
  for (i = 1; i <= count; i++) {
    pkg = order[i]
    pct = total[pkg] > 0 ? 100 * covered[pkg] / total[pkg] : 100
    floor_pct = (pkg in floor) ? floor[pkg] : 0
    marker = pct + 0.05 < floor_pct ? "FAIL" : "ok"
    printf "%-58s %6.1f%%  floor %3.0f%%  %s\n", pkg, pct, floor_pct, marker
    if (marker == "FAIL") status = 1
  }
  if (status != 0) {
    printf "coverage: a package dropped below its floor; raise the floor only when coverage improves\n" > "/dev/stderr"
  }
  exit status
}' "$profile"
