#!/usr/bin/env bash
# Test the provider bootstrap without a gateway: argument handling, the
# placeholder guard, and a hermetic dry run.
set -euo pipefail

here=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

fail() { echo "FAIL: $*" >&2; exit 1; }
script="$here/hack/bootstrap-providers.sh"

# 1. A missing profile directory is refused with the remedy.
if bash "$script" --profiles "$work/none" --dry-run >"$work/missing.out" 2>&1; then
  fail "a missing profile directory was accepted"
fi
grep -q 'copy config/bootstrap' "$work/missing.out" || fail "the missing-profile message does not name the remedy"

# 2. The repository placeholders are refused: a provider pointing at
#    lab.example.com would look configured and never work.
mkdir -p "$work/placeholders"
cp "$here"/config/bootstrap/*-profile.yaml "$work/placeholders/"
if bash "$script" --profiles "$work/placeholders" --dry-run >"$work/placeholder.out" 2>&1; then
  fail "the placeholder endpoints were accepted"
fi
grep -q 'placeholder endpoint' "$work/placeholder.out" || fail "the placeholder refusal is not explained"

# 3. A site copy (real-looking endpoints) dry-runs end to end without a gateway,
#    a Secret or kubectl.
mkdir -p "$work/site"
for profile in "$here"/config/bootstrap/*-profile.yaml; do
  sed -e 's/lab\.example\.com/lab.site.invalid/' \
      -e 's/remote\.example\.com/remote.site.invalid/' "$profile" >"$work/site/$(basename "$profile")"
done
if ! bash "$script" --profiles "$work/site" --gateway test-gateway --dry-run >"$work/dry.out" 2>&1; then
  cat "$work/dry.out" >&2
  fail "the dry run exited non-zero"
fi
grep -q 'provider create --name local-llm --type joczbox-local-llm' "$work/dry.out" ||
  fail "the dry run does not plan the local provider"
grep -q 'provider create --name remote-rh-enmaas' "$work/dry.out" ||
  fail "the dry run does not plan the remote provider"
grep -q 'dry run: nothing was changed' "$work/dry.out" || fail "no dry-run marker"
grep -qi 'ENMAAS_API_KEY=[^<]' "$work/dry.out" && fail "the dry run printed a credential value"

# 4. --from-env without the variable fails rather than falling back to the Secret.
if bash "$script" --profiles "$work/site" --from-env >"$work/env.out" 2>&1; then
  fail "--from-env without the variable was accepted"
fi
grep -q 'ENMAAS_API_KEY' "$work/env.out" || fail "the --from-env refusal does not name the variable"

# 5. An identical existing profile is left alone: deleting it would break the
#    provider that already uses it.
mkdir -p "$work/stub" "$work/state"
cat >"$work/stub/openshell" <<'STUB'
#!/usr/bin/env bash
printf '%s\n' "$*" >>"$STUB_LOG"
case "$*" in
  *"profile import"*) exit 1 ;;             # already exists
  *"profile export"*) cat "$STUB_EXPORT" ;; # the gateway's copy, identical
  *"provider get local-llm"*) printf 'Name: local-llm\nType: joczbox-local-llm\n' ;;
  *"provider get remote-rh-enmaas"*) printf 'Name: remote-rh-enmaas\nType: joczbox-remote-rh-enmaas\n' ;;
  *"provider update"*) : ;;
  *"provider create"*) : ;;
  *"provider delete"*) : ;;
  *) : ;;
esac
STUB
chmod +x "$work/stub/openshell"
log="$work/identical.log"; : >"$log"
if ! PATH="$work/stub:$PATH" STUB_LOG="$log" STUB_EXPORT="$work/site/joczbox-local-llm-profile.yaml" \
     ENMAAS_API_KEY=dummy-key \
     bash "$script" --profiles "$work/site" --gateway test --workspace test --from-env >"$work/identical.out" 2>&1; then
  cat "$work/identical.out" >&2
  fail "the identical-profile run exited non-zero"
fi
grep -q 'content identical' "$work/identical.out" || fail "an identical profile was not recognised"
grep -q 'profile delete' "$log" && fail "an identical profile must not be deleted"
grep -q 'provider update remote-rh-enmaas' "$log" || fail "the remote credential was not refreshed"
# Every gateway call must name the scope: a missing --workspace would inspect or
# modify the gateway default.
if grep -E ' (provider|profile) ' "$log" | grep -v -- '--workspace test' >/dev/null; then
  grep -E ' (provider|profile) ' "$log" | grep -v -- '--workspace test' >&2
  fail "a gateway call omitted --workspace"
fi

echo 'bootstrap-providers test: PASS (missing, placeholders, dry run, from-env, identical)'
