#!/usr/bin/env bash
# Refuse a CRD change that would break a pinned operator.
#
# Every installation in a cluster shares one CRD: a development release upgrades
# it under production. An additive change is safe; four things are not:
#
#   1. a removed property            (a pinned operator may read it)
#   2. a changed type                (the same field, a different shape)
#   3. a newly required property     (existing objects stop validating)
#   4. a new default below the root  (a default materialises a block; one on
#                                     task.timeoutSeconds once failed 53 envtests)
#
# The baseline is the previous release tag, so the gate compares what shipped with
# what is about to ship.
#
# Usage: hack/crd-compat.sh [baseline-ref] [new-file]
set -uo pipefail

crd="config/crd/bases/joczbox.kieley.io_workspaces.yaml"
baseline=${1:-}
new_crd=${2:-$crd}
label=$baseline

# A path is a schema to compare against (the test suite uses one); anything else
# is a git ref whose CRD is read from history.
baseline_is_file=0
if [[ -n $baseline && -f $baseline ]]; then
  baseline_is_file=1
fi

if [[ -z $baseline ]]; then
  # The newest release tag reachable from HEAD, excluding HEAD itself when HEAD is
  # the tagged commit.
  baseline=$(git tag --sort=-v:refname --merged HEAD | head -n 1 || true)
  if [[ -n $baseline && $(git rev-parse "$baseline^{commit}" 2>/dev/null) == $(git rev-parse HEAD) ]]; then
    baseline=$(git tag --sort=-v:refname --merged HEAD~1 | head -n 1 || true)
  fi
fi

if [[ -z $baseline ]]; then
  echo "crd-compat: no release tag to compare against; nothing to check (first release)"
  exit 0
fi

[[ -f $new_crd ]] || { echo "crd-compat: $new_crd not found (run from the repository root)" >&2; exit 2; }
command -v python3 >/dev/null || { echo "crd-compat: python3 is required" >&2; exit 2; }
python3 -c 'import yaml' >/dev/null 2>&1 || { echo "crd-compat: python3-yaml is required" >&2; exit 2; }

base_file=$(mktemp)
trap 'rm -f "$base_file"' EXIT
if [[ $baseline_is_file -eq 1 ]]; then
  cp "$baseline" "$base_file"
else
  if ! git show "$baseline:$crd" >"$base_file" 2>/dev/null; then
    echo "crd-compat: $baseline has no CRD at $crd; nothing to compare"
    exit 0
  fi
fi

echo "crd-compat: comparing $new_crd against $label"
python3 - "$base_file" "$new_crd" <<'PY'
import sys
import yaml

base_path, new_path = sys.argv[1], sys.argv[2]
base = yaml.safe_load(open(base_path))
new = yaml.safe_load(open(new_path))
problems = []


def walk(schema, path, out):
    """Collect every object schema by path, with its type, required set and default."""
    if not isinstance(schema, dict):
        return
    out[path] = schema
    for key, child in (schema.get("properties") or {}).items():
        walk(child, f"{path}.{key}", out)
    items = schema.get("items")
    if isinstance(items, dict):
        walk(items, f"{path}[]", out)


def root(doc):
    versions = (doc.get("spec") or {}).get("versions") or []
    if not versions:
        raise SystemExit("crd-compat: no versions in the CRD")
    return versions[0]["schema"]["openAPIV3Schema"]


base_nodes, new_nodes = {}, {}
walk(root(base), "", base_nodes)
walk(root(new), "", new_nodes)

for path, before in base_nodes.items():
    if path == "":
        continue
    after = new_nodes.get(path)
    if after is None:
        problems.append(f"removed property {path or '<root>'}")
        continue
    if before.get("type") != after.get("type") and (before.get("type") or after.get("type")):
        problems.append(f"type changed at {path}: {before.get('type')} -> {after.get('type')}")
    added_required = set(after.get("required") or []) - set(before.get("required") or [])
    if added_required:
        problems.append(f"new required property at {path}: {sorted(added_required)}")
    if "default" in after and "default" not in before:
        problems.append(f"new default at {path} (a nested default materialises a block)")

if problems:
    print("crd-compat: the schema is not additive:", file=sys.stderr)
    for problem in problems:
        print(f"  - {problem}", file=sys.stderr)
    print("crd-compat: a breaking change needs a new API version, not an edit", file=sys.stderr)
    sys.exit(1)

print("crd-compat: schema is additive")
PY
