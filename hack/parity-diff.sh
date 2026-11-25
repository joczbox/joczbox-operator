#!/usr/bin/env bash
# Compare the current workspace status with a recorded golden fixture.
#
#   hack/parity-diff.sh [--golden FILE] [--actual FILE]
#
# Both sides are normalised by capture-golden.sh, so a difference means a real
# change in reported state — not a timestamp or a list order.
#
# Exit status: 0 identical, 1 different, 2 usage/setup problem.
set -euo pipefail

root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
cd "$root"

golden=${GOLDEN:-test/fixtures/workspace-joczbox.golden.json}
actual_file=""

usage() {
  sed -n '2,10p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'
}

while [ $# -gt 0 ]; do
  case "$1" in
    --golden)
      [ $# -ge 2 ] || { echo "parity-diff: --golden needs a path" >&2; exit 2; }
      golden=$2; shift 2 ;;
    --actual)
      [ $# -ge 2 ] || { echo "parity-diff: --actual needs a path" >&2; exit 2; }
      actual_file=$2; shift 2 ;;
    -h|--help) usage; exit 0 ;;
    *) echo "parity-diff: unknown argument $1" >&2; usage >&2; exit 2 ;;
  esac
done

[ -r "$golden" ] || { echo "parity-diff: golden file $golden is missing; capture it with hack/capture-golden.sh --redact-hosts" >&2; exit 2; }

tmpdir="$root/.opencode/tmp"
mkdir -p "$tmpdir"
work=$(mktemp -d "$tmpdir/parity.XXXXXX")
trap 'rm -rf "$work"' EXIT

if [ -n "$actual_file" ]; then
  [ -r "$actual_file" ] || { echo "parity-diff: cannot read $actual_file" >&2; exit 2; }
  "$root/hack/capture-golden.sh" --from-file "$actual_file" --redact-hosts > "$work/actual.json"
else
  "$root/hack/capture-golden.sh" --redact-hosts > "$work/actual.json"
fi

if diff -u "$golden" "$work/actual.json" > "$work/diff.txt"; then
  echo "parity-diff: identical to $golden"
  exit 0
fi

echo "parity-diff: reported state differs from $golden" >&2
cat "$work/diff.txt" >&2
exit 1
