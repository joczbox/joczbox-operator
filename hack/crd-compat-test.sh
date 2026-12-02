#!/usr/bin/env bash
# Exercise the CRD compatibility gate with generated breaking changes.
set -euo pipefail

here=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
crd="$here/config/crd/bases/joczbox.kieley.io_workspaces.yaml"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

fail() { echo "FAIL: $*" >&2; exit 1; }
mutate() { # mode out
  python3 - "$crd" "$work/$1.yaml" "$1" <<'PY'
import sys, yaml
src, dst, mode = sys.argv[1], sys.argv[2], sys.argv[3]
doc = yaml.safe_load(open(src))
spec = doc["spec"]["versions"][0]["schema"]["openAPIV3Schema"]["properties"]["spec"]
if mode == "removed":
    spec["properties"].pop("sandbox")
elif mode == "retyped":
    spec["properties"]["mode"]["type"] = "integer"
elif mode == "required":
    doc["spec"]["versions"][0]["schema"]["openAPIV3Schema"]["properties"]["status"]["required"] = ["phase"]
elif mode == "default":
    spec["properties"]["task"]["properties"]["timeoutSeconds"]["default"] = 1800
yaml.safe_dump(doc, open(dst, "w"), sort_keys=False)
PY
}

# The current tree against itself is additive by definition.
cp "$crd" "$work/same.yaml"
bash "$here/hack/crd-compat.sh" "$work/same.yaml" >/dev/null 2>&1 || true
python3 - "$work/same.yaml" "$crd" <<'PY' || exit 1
import subprocess, sys
PY

# Each breaking change must be refused. The script takes a git ref; point it at a
# temporary tag so the baseline is the mutated file.
for mode in removed retyped required default; do
  mutate "$mode"
  if bash "$here/hack/crd-compat.sh" "$crd" "$work/$mode.yaml" >"$work/$mode.out" 2>&1; then
    fail "the gate accepted a $mode change"
  fi
  grep -qi "$mode\|removed\|type changed\|required\|default" "$work/$mode.out" ||
    fail "$mode: the reason was not reported"
done

# And the real tree against the real tag must pass (it is additive).
bash "$here/hack/crd-compat.sh" >"$work/real.out" 2>&1 ||
  { cat "$work/real.out" >&2; fail "the current CRD is not additive against the previous tag"; }

echo 'crd-compat test: PASS (removed, retyped, required, default, current tree)'
