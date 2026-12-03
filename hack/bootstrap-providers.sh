#!/usr/bin/env bash
# Create or refresh the two inference providers in every scope the operator uses.
#
# The operator cannot do this: creating a provider needs the workspace `admin`
# role, and a credential the operator must not hold. This script is the admin
# step. It reads the remote credential from a Secret that lives outside the
# operator's namespace, so the operator can never read it.
#
# Defaults:
#   secret     joczbox-bootstrap/joczbox-enmaas  (key ENMAAS_API_KEY)
#   profiles   config/site                        (real endpoints, untracked)
#   gateway    $OPENSHELL_GATEWAY or dev-gateway
#
# Usage:
#   hack/bootstrap-providers.sh                 # Secret-backed (default)
#   hack/bootstrap-providers.sh --from-env      # explicit opt-in, key in env
#   hack/bootstrap-providers.sh --providers local-llm   # a local-only scope
#   hack/bootstrap-providers.sh --replace       # delete and re-import a profile,
#                                               # and recreate a provider whose
#                                               # type changed
#   hack/bootstrap-providers.sh --dry-run       # print what would run
set -uo pipefail

secret="joczbox-bootstrap/joczbox-enmaas"
secret_key="ENMAAS_API_KEY"
profile_dir="config/site"
gateway=${OPENSHELL_GATEWAY:-dev-gateway}
scope=${OPENSHELL_WORKSPACE:-default}
# Which inference providers this scope carries. A production scope may name only
# the local one, which is how the gateway enforces "no remote inference here".
providers=${JOCZBOX_INFERENCE_PROVIDERS:-local-llm,remote-rh-enmaas}
from_env=0
dry_run=0
replace=0

while [[ $# -gt 0 ]]; do
  case $1 in
    --secret) secret=${2:?--secret needs <namespace>/<name>}; shift 2 ;;
    --secret-key) secret_key=${2:?--secret-key needs a key name}; shift 2 ;;
    --profiles) profile_dir=${2:?--profiles needs a directory}; shift 2 ;;
    --gateway) gateway=${2:?--gateway needs a name}; shift 2 ;;
    --workspace) scope=${2:?--workspace needs a scope}; shift 2 ;;
    --providers) providers=${2:?--providers needs a list}; shift 2 ;;
    --from-env) from_env=1; shift ;;
    --replace) replace=1; shift ;;
    --dry-run) dry_run=1; shift ;;
    -h|--help) sed -n '2,25p' "$0"; exit 0 ;;
    *) echo "unknown option: $1" >&2; exit 2 ;;
  esac
done

# Every gateway command names the scope. The CLI defaults --workspace to
# "default", so a forgotten flag would inspect and modify the wrong environment.
gw() { openshell -g "$gateway" --workspace "$scope" "$@"; }

say() { printf '%s\n' "$*"; }
fail() { echo "bootstrap-providers: $*" >&2; exit 1; }
run() {
  if [[ $dry_run -eq 1 ]]; then
    say "  + $*"
    return 0
  fi
  "$@"
}

command -v openshell >/dev/null || fail "openshell is not on PATH"

case ",$providers," in
  *,local-llm,*|*,remote-rh-enmaas,*) ;;
  *) fail "--providers names neither local-llm nor remote-rh-enmaas" ;;
esac
want_local=0; want_remote=0
case ",$providers," in *,local-llm,*) want_local=1 ;; esac
case ",$providers," in *,remote-rh-enmaas,*) want_remote=1 ;; esac

local_profile="$profile_dir/joczbox-local-llm-profile.yaml"
remote_profile="$profile_dir/joczbox-remote-rh-enmaas-profile.yaml"
for profile in "$local_profile" "$remote_profile"; do
  [[ -f $profile ]] || fail "missing $profile; copy config/bootstrap/*-profile.yaml to $profile_dir and set the real endpoints (they are not committed)"
  # A copied-but-unedited profile would create a provider pointing at
  # lab.example.com: it would look configured and never work.
  if grep -q 'example\.com' "$profile"; then
    fail "$profile still carries the repository placeholder endpoint; edit the site copy before bootstrapping"
  fi
done

# The credential stays in a variable and is passed as a command prefix, so it is
# never an argument in the process list and never printed.
credential() {
  if [[ $from_env -eq 1 ]]; then
    [[ -n ${ENMAAS_API_KEY:-} ]] || fail "--from-env needs ENMAAS_API_KEY in the environment"
    printf '%s' "$ENMAAS_API_KEY"
    return 0
  fi
  local namespace=${secret%%/*} name=${secret##*/}
  [[ $namespace != "$secret" ]] || fail "--secret must be <namespace>/<name>"
  command -v kubectl >/dev/null || fail "kubectl is not on PATH (needed to read $secret)"
  local value
  value=$(kubectl -n "$namespace" get secret "$name" -o "jsonpath={.data.$secret_key}" 2>/dev/null | base64 -d) ||
    fail "cannot read Secret $namespace/$name (is it created?); or pass --from-env with $secret_key in the environment"
  if [[ -z $value ]]; then
    # A Secret created with an unset variable looks healthy and is not.
    fail "Secret $namespace/$name has an EMPTY $secret_key; write the key into it, or pass --from-env with $secret_key set"
  fi
  printf '%s' "$value"
}

# Validate every input before touching the gateway: a missing variable or a
# placeholder profile should fail here, not after a half-finished import.
if [[ $from_env -eq 1 && -z ${ENMAAS_API_KEY:-} ]]; then
  fail "--from-env needs ENMAAS_API_KEY in the environment"
fi

provider_exists() { # name
  # A dry run must not need a reachable gateway.
  [[ $dry_run -eq 1 ]] && return 1
  gw provider get "$1" >/dev/null 2>&1
}

profile_id() { awk '/^id:/{print $2; exit}' "$1"; }

# profile_matches compares the site file with the profile the gateway stores,
# ignoring the fields the gateway owns (resource version, scope, source) and
# normalising case and list order. Refreshing a profile is destructive, so it
# only happens when the content actually differs.
profile_matches() { # desired exported
  python3 - "$1" "$2" <<'PROFILE_MATCH'
import sys
import yaml

# Compare only what changes behaviour. The CLI's export omits flags it treats as
# defaults (secret) and materialises others (query_param: ""), so a field-by-field
# comparison reports a difference that does not exist.
ENDPOINT_FIELDS = ("host", "port", "protocol", "access", "enforcement", "path")
CREDENTIAL_FIELDS = ("name", "required", "auth_style", "header_name")


def projection(doc):
    if not isinstance(doc, dict):
        return doc
    endpoints = []
    for endpoint in doc.get("endpoints") or []:
        item = {key: endpoint.get(key) for key in ENDPOINT_FIELDS}
        endpoints.append(item)
    credentials = []
    for credential in doc.get("credentials") or []:
        item = {key: credential.get(key) for key in CREDENTIAL_FIELDS}
        item["env_vars"] = sorted(credential.get("env_vars") or [])
        credentials.append(item)
    return {
        "category": str(doc.get("category") or "").lower(),
        "endpoints": sorted(endpoints, key=str),
        "binaries": sorted(doc.get("binaries") or []),
        "credentials": sorted(credentials, key=str),
    }


desired = projection(yaml.safe_load(open(sys.argv[1])))
stored = projection(yaml.safe_load(open(sys.argv[2])))
sys.exit(0 if desired == stored else 1)
PROFILE_MATCH
}

import_profile() { # file
  local id exported
  id=$(profile_id "$1")
  [[ -n $id ]] || fail "$(basename "$1") has no id"
  say "profile: $(basename "$1") ($id)"
  if run gw profile import --file "$1"; then
    return 0
  fi

  # The profile already exists. It may be identical — the common case on a
  # second run — and deleting it would then be wrong, because a provider may
  # already use it.
  exported=$(mktemp)
  if gw profile export "$id" -o yaml >"$exported" 2>/dev/null; then
    if profile_matches "$1" "$exported"; then
      say "  exists, content identical"
      rm -f "$exported"
      return 0
    fi
  fi
  rm -f "$exported"

  if [[ $replace -eq 0 ]]; then
    say "  exists with different content; pass --replace to delete and re-import it (a provider using it must be retired first)"
    return 0
  fi
  say "  exists with different content; replacing the profile (--replace)"
  # A profile in use cannot be deleted. Retire the providers built from it first;
  # ensure_provider recreates them from the new profile afterwards.
  local provider
  while IFS= read -r provider; do
    [[ -n $provider ]] || continue
    say "  retiring provider $provider (uses this profile)"
    run gw provider delete "$provider" ||
      fail "cannot delete provider $provider"
  done < <(providers_using_profile "$id")
  run gw profile delete "$id" ||
    fail "cannot delete profile $id: a provider still uses it"
  run gw profile import --file "$1" ||
    fail "cannot import $(basename "$1") after deleting it"
}

# providers_using_profile prints the providers created from a profile id.
providers_using_profile() { # id
  [[ $dry_run -eq 1 ]] && return 0
  gw provider list 2>/dev/null |
    awk -v type="$1" '$2 == type {print $1}'
}

provider_type() { # name
  gw provider get "$1" 2>/dev/null |
    awk -F': *' '/^[[:space:]]*Type:/{print $2; exit}'
}

# ensure_provider creates the provider, or reports why it cannot.
# Returns 0 when the provider now exists with the requested type.
ensure_provider() { # name type
  local name=$1 type=$2 existing
  if ! provider_exists "$name"; then
    run gw provider create --name "$name" --type "$type" ||
      fail "cannot create $name"
    return 0
  fi
  existing=$(provider_type "$name")
  if [[ $existing == "$type" ]]; then
    say "  exists with type $type"
    return 0
  fi
  # A provider cannot be retyped: the type comes from the profile it was created
  # from. Retiring the old one is a deliberate act.
  if [[ $replace -eq 0 ]]; then
    fail "$name exists with type '$existing'; the profile is '$type'. A provider cannot be retyped — pass --replace to delete and recreate it"
  fi
  say "  replacing $name (type $existing -> $type)"
  run gw provider delete "$name" || fail "cannot delete $name"
  run gw provider create --name "$name" --type "$type" ||
    fail "cannot create $name"
}

say "gateway=$gateway scope=$scope profiles=$profile_dir"

if [[ $want_local -eq 1 ]]; then
  import_profile "$local_profile"
  say "provider: local-llm (type joczbox-local-llm, no credential)"
  ensure_provider local-llm joczbox-local-llm
else
  say "provider: local-llm not requested for this scope"
fi

if [[ $want_remote -eq 0 ]]; then
  say "provider: remote-rh-enmaas not requested for this scope"
  say "done: $providers in $gateway/$scope"
  exit 0
fi
import_profile "$remote_profile"
say "provider: remote-rh-enmaas (type joczbox-remote-rh-enmaas, credential from $secret)"
key=""
if [[ $dry_run -eq 1 ]]; then
  say "  credential would be read from $secret, key $secret_key"
else
  key=$(credential)
fi
# Same create/replace rule as the local provider, then the credential.
if provider_exists remote-rh-enmaas && [[ $(provider_type remote-rh-enmaas) == "joczbox-remote-rh-enmaas" ]]; then
  if [[ $dry_run -eq 1 ]]; then
    say "  + ENMAAS_API_KEY=<redacted> (openshell -g $gateway --workspace $scope provider update remote-rh-enmaas --credential $secret_key)"
  else
    ENMAAS_API_KEY="$key" gw provider update remote-rh-enmaas \
      --credential "$secret_key" || fail "cannot refresh remote-rh-enmaas"
    say "  refreshed"
  fi
else
  if provider_exists remote-rh-enmaas; then
    if [[ $replace -eq 0 ]]; then
      fail "remote-rh-enmaas exists with type '$(provider_type remote-rh-enmaas)'; pass --replace to delete and recreate it"
    fi
    say "  replacing remote-rh-enmaas"
    run gw provider delete remote-rh-enmaas ||
      fail "cannot delete remote-rh-enmaas"
  fi
  if [[ $dry_run -eq 1 ]]; then
    say "  + ENMAAS_API_KEY=<redacted> openshell -g $gateway provider create --name remote-rh-enmaas --type joczbox-remote-rh-enmaas --credential $secret_key"
  else
    ENMAAS_API_KEY="$key" gw provider create --name remote-rh-enmaas \
      --type joczbox-remote-rh-enmaas --credential "$secret_key" || fail "cannot create remote-rh-enmaas"
    say "  created"
  fi
fi
unset key

if [[ $dry_run -eq 1 ]]; then
  say "dry run: nothing was changed"
  exit 0
fi

for name in local-llm remote-rh-enmaas; do
  # `provider get` lists credential keys, never values; only the name is read.
  if gw provider get "$name" 2>/dev/null | grep -qE "^[[:space:]]*Name: $name$"; then
    say "verified: $name"
  else
    fail "$name is not readable after the bootstrap"
  fi
done

say "done: both providers exist in $gateway/$scope"
say "egress is provider-supplied: the local profile grants the lab model, image-model and embedding ports; the remote profile the hosted endpoint and the embedding port"
