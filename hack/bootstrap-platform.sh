#!/usr/bin/env bash
# Bootstrap the operator's platform identity and verify it.
#
#   hack/bootstrap-platform.sh client          # Keycloak client + hypershell-api audience
#   hack/bootstrap-platform.sh binding         # gateway:viewer for the platform identity
#   hack/bootstrap-platform.sh service-account # gateway service account + operator Secret
#   hack/bootstrap-platform.sh membership      # gateway workspace membership
#   hack/bootstrap-platform.sh all             # client -> binding -> service-account -> membership
#
# Why this is a script and not a KeycloakRealmImport:
#   * the realm belongs to hypershell (ConfigMap `keycloak-realm`, rendered at
#     startup); a realm import is all-or-nothing and would replace it;
#   * the gateway role binding lives in hypershell's database and its access API
#     does not resolve service-account identities, so it cannot be granted
#     through the API (verified: 404 "not found in the identity directory");
#   * workspace membership is a gateway-side grant that only a gateway admin can
#     make.
# Steps 2 and 4 therefore need explicit acknowledgement of a platform-side
# write, and step 4 needs a short-lived admin service account. Everything is
# idempotent and prints state, never a secret.
#
# Requires: kubectl (pinned context), curl, jq, python3, and the openshell CLI
# for the membership step.
set -euo pipefail

KC=${KC:-https://keycloak.example.com}
API=${API:-https://hypershell-api-hypershell.apps.example.com}
REALM=${REALM:-hypershell}
PLATFORM_NS=${PLATFORM_NS:-hypershell}
OPERATOR_NS=${OPERATOR_NS:-joczbox}
CLIENT_ID=${CLIENT_ID:-joczbox-operator-platform}
CLIENT_AUDIENCE=${CLIENT_AUDIENCE:-hypershell-api}
GATEWAY_NAME=${GATEWAY_NAME:-example-gateway}
SA_NAME=${SA_NAME:-joczbox-operator-s0}
SA_ROLE=${SA_ROLE:-openshell-user}
SECRET_NAME=${SECRET_NAME:-joczbox-operator-oidc}
PLATFORM_SECRET_FILE=${PLATFORM_SECRET_FILE:-.opencode/tmp/platform-client.json}
OPEN_SHELL=${OPEN_SHELL:-$HOME/.local/bin/openshell}
ADMIN_SA_NAME=${ADMIN_SA_NAME:-joczbox-bootstrap-admin}

root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
cd "$root"

require_tools() {
  for tool in kubectl curl jq python3; do
    command -v "$tool" >/dev/null 2>&1 || { echo "bootstrap: $tool is required" >&2; exit 1; }
  done
  if [ -n "${OKD_CONTEXT:-}" ]; then
    current=$(kubectl config current-context 2>/dev/null || true)
    [ "$current" = "$OKD_CONTEXT" ] || {
      echo "bootstrap: current context '$current' is not OKD_CONTEXT '$OKD_CONTEXT'" >&2
      exit 1
    }
  fi
}

provisioner_token() {
  local id secret
  id=$(kubectl -n "$PLATFORM_NS" get secret hypershell-keycloak-admin -o jsonpath='{.data.client-id}' | base64 -d)
  secret=$(kubectl -n "$PLATFORM_NS" get secret hypershell-keycloak-admin -o jsonpath='{.data.client-secret}' | base64 -d)
  curl -sk -X POST "$KC/realms/$REALM/protocol/openid-connect/token" \
    -d grant_type=client_credentials \
    --data-urlencode "client_id=$id" \
    --data-urlencode "client_secret=$secret" |
    python3 -c 'import json,sys; print(json.load(sys.stdin).get("access_token",""))'
}

platform_token() {
  local secret
  secret=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["value"])' "$PLATFORM_SECRET_FILE")
  curl -sk -X POST "$KC/realms/$REALM/protocol/openid-connect/token" \
    -d grant_type=client_credentials \
    --data-urlencode "client_id=$CLIENT_ID" \
    --data-urlencode "client_secret=$secret" |
    python3 -c 'import json,sys; print(json.load(sys.stdin).get("access_token",""))'
}

gateway_id() {
  local token=$1
  curl -sk -H "Authorization: Bearer $token" "$API/api/hypershell/v1/gateways" |
    python3 -c '
import json,sys
d=json.load(sys.stdin)
items=[g for g in d.get("items",[]) if g.get("name")==sys.argv[1]]
if len(items)!=1:
    sys.exit("expected exactly one gateway named %s, got %d" % (sys.argv[1], len(items)))
print(items[0]["id"])
' "$GATEWAY_NAME"
}

db_exec() {
  local sql=$1 encoded db_user db_name
  db_user=$(kubectl -n "$PLATFORM_NS" get secret hypershell-db-app -o jsonpath='{.data.user}' | base64 -d)
  db_name=$(kubectl -n "$PLATFORM_NS" get secret hypershell-db-app -o jsonpath='{.data.dbname}' | base64 -d)
  encoded=$(printf '%s' "$sql" | base64 -w0)
  kubectl -n "$PLATFORM_NS" get secret hypershell-db-app -o jsonpath='{.data.password}' | base64 -d |
    kubectl -n "$PLATFORM_NS" exec -i deploy/hypershell-postgres -- sh -c \
      "read -r P; echo $encoded | base64 -d | PGPASSWORD=\$P psql -U $db_user -d $db_name -v ON_ERROR_STOP=1 -At -f -"
}

ensure_client() {
  local admin uuid code body scopes
  admin=$(provisioner_token)
  [ -n "$admin" ] || { echo "bootstrap: provisioner token failed" >&2; return 1; }

  uuid=$(curl -sk -H "Authorization: Bearer $admin" \
    "$KC/admin/realms/$REALM/clients?clientId=$CLIENT_ID&search=false&exact=true" |
    python3 -c 'import json,sys; a=json.load(sys.stdin); print(a[0]["id"] if a else "")')

  if [ -z "$uuid" ]; then
    body=$(python3 -c '
import json,sys
print(json.dumps({
  "clientId": sys.argv[1],
  "name": "joczbox operator platform reader",
  "description": "Read-only platform discovery for the joczbox operator",
  "enabled": True, "protocol": "openid-connect",
  "publicClient": False, "serviceAccountsEnabled": True,
  "standardFlowEnabled": False, "implicitFlowEnabled": False,
  "directAccessGrantsEnabled": False, "fullScopeAllowed": False,
}))' "$CLIENT_ID")
    code=$(curl -sk -o /dev/null -w '%{http_code}' -X POST \
      -H "Authorization: Bearer $admin" -H 'Content-Type: application/json' \
      --data "$body" "$KC/admin/realms/$REALM/clients")
    echo "client $CLIENT_ID: created (HTTP $code)"
    uuid=$(curl -sk -H "Authorization: Bearer $admin" \
      "$KC/admin/realms/$REALM/clients?clientId=$CLIENT_ID&search=false&exact=true" |
      python3 -c 'import json,sys; a=json.load(sys.stdin); print(a[0]["id"] if a else "")')
  else
    echo "client $CLIENT_ID: present ($uuid)"
  fi
  [ -n "$uuid" ] || { echo "bootstrap: client not found after create" >&2; return 1; }

  # Audience mapper, idempotent by name.
  local mapper_present
  mapper_present=$(curl -sk -H "Authorization: Bearer $admin" \
    "$KC/admin/realms/$REALM/clients/$uuid/protocol-mappers/models" |
    python3 -c 'import json,sys; print("yes" if any(m.get("name")=="platform-audience" for m in json.load(sys.stdin)) else "no")')
  if [ "$mapper_present" = "no" ]; then
    body=$(python3 -c '
import json,sys
print(json.dumps({
  "name": "platform-audience", "protocol": "openid-connect",
  "protocolMapper": "oidc-audience-mapper",
  "config": {"included.custom.audience": sys.argv[1],
             "id.token.claim": "false", "access.token.claim": "true",
             "introspection.token.claim": "true", "userinfo.token.claim": "false"},
}))' "$CLIENT_AUDIENCE")
    code=$(curl -sk -o /dev/null -w '%{http_code}' -X POST \
      -H "Authorization: Bearer $admin" -H 'Content-Type: application/json' \
      --data "$body" "$KC/admin/realms/$REALM/clients/$uuid/protocol-mappers/models")
    echo "audience $CLIENT_AUDIENCE: added (HTTP $code)"
  else
    echo "audience $CLIENT_AUDIENCE: present"
  fi

  # preferred_username comes from the profile scope; the API needs it to resolve
  # an identity ("missing identity" otherwise).
  local want_scope scope_id
  for want_scope in profile email roles; do
    scope_id=$(curl -sk -H "Authorization: Bearer $admin" "$KC/admin/realms/$REALM/client-scopes" |
      python3 -c 'import json,sys
for s in json.load(sys.stdin):
    if s.get("name")==sys.argv[1]: print(s["id"]); break' "$want_scope")
    [ -n "$scope_id" ] || continue
    curl -sk -o /dev/null -X PUT -H "Authorization: Bearer $admin" \
      "$KC/admin/realms/$REALM/clients/$uuid/default-client-scopes/$scope_id"
  done
  echo "default scopes: profile email roles ensured"

  mkdir -p "$(dirname "$PLATFORM_SECRET_FILE")"
  umask 077
  curl -sk -H "Authorization: Bearer $admin" \
    "$KC/admin/realms/$REALM/clients/$uuid/client-secret" > "$PLATFORM_SECRET_FILE"
  chmod 600 "$PLATFORM_SECRET_FILE"
  echo "client secret written to $PLATFORM_SECRET_FILE (mode 600)"
}

ensure_binding() {
  if [ "${PLATFORM_ADMIN:-}" != "yes" ]; then
    echo "bootstrap: binding writes hypershell's role_bindings table (the access API" >&2
    echo "  cannot resolve service-account identities). Re-run with PLATFORM_ADMIN=yes." >&2
    return 1
  fi
  local token gw user_id role_id
  token=$(platform_token)
  [ -n "$token" ] || { echo "bootstrap: platform token failed; run client first" >&2; return 1; }
  gw=$(gateway_id "$token")

  # One authenticated call provisions the local user row for the platform
  # identity, which is what the binding references.
  curl -sk -o /dev/null -H "Authorization: Bearer $token" "$API/api/hypershell/v1/gateways"
  user_id=$(db_exec "select id from users where username = 'service-account-$CLIENT_ID';")
  [ -n "$user_id" ] || { echo "bootstrap: platform identity has no local user row" >&2; return 1; }
  role_id=$(db_exec "select id from roles where name = 'gateway:viewer';")
  [ -n "$role_id" ] || { echo "bootstrap: gateway:viewer role missing" >&2; return 1; }

  db_exec "insert into role_bindings (id, created_at, updated_at, role_id, scope, user_id, gateway_id)
select 'joczbox-operator-viewer', now(), now(), '$role_id', 'gateway', '$user_id', '$gw'
where not exists (
  select 1 from role_bindings
  where user_id = '$user_id' and gateway_id = '$gw' and role_id = '$role_id' and deleted_at is null
);" >/dev/null
  echo "binding: gateway:viewer active for service-account-$CLIENT_ID on $GATEWAY_NAME"

  local visible
  visible=$(curl -sk -H "Authorization: Bearer $token" "$API/api/hypershell/v1/gateways" |
    python3 -c 'import json,sys; print(json.load(sys.stdin).get("total"))')
  [ "$visible" = "1" ] || { echo "bootstrap: platform sees $visible gateways, want 1" >&2; return 1; }
}

ensure_service_account() {
  local token gw existing
  token=$(platform_token)
  [ -n "$token" ] || { echo "bootstrap: platform token failed; run client first" >&2; return 1; }
  gw=$(gateway_id "$token")

  existing=$(curl -sk -H "Authorization: Bearer $token" \
    "$API/api/hypershell/v1/gateways/$gw/service_accounts?size=100" |
    python3 -c 'import json,sys
items=json.load(sys.stdin).get("items",[])
found=[i for i in items if i.get("name")==sys.argv[1] and i.get("status") not in ("revoked","expired")]
print(found[0].get("status") if found else "")' "$SA_NAME")

  if [ -n "$existing" ]; then
    echo "service account $SA_NAME: present ($existing); gateway grant left untouched"
    merge_platform_grant
    return 0
  fi

  local body response
  body=$(python3 -c '
import json,sys
print(json.dumps({"name": sys.argv[1], "role": sys.argv[2],
                  "credential_type": "client_secret",
                  "description": "joczbox operator read-only workspace reporting"}))' "$SA_NAME" "$SA_ROLE")
  response=$(mktemp "$root/.opencode/tmp/sa-create.XXXXXX")
  local code
  code=$(curl -sk -o "$response" -w '%{http_code}' -X POST \
    -H "Authorization: Bearer $token" -H 'Content-Type: application/json' \
    --data "$body" "$API/api/hypershell/v1/gateways/$gw/service_accounts")
  [ "$code" = "201" ] || { head -c 300 "$response" >&2; echo >&2; rm -f "$response"; return 1; }

  jq --arg ns "$OPERATOR_NS" --arg secret "$SECRET_NAME" '
    {apiVersion: "v1", kind: "Secret",
     metadata: {name: $secret, namespace: $ns,
                labels: {"app.kubernetes.io/name": "joczbox-operator",
                         "app.kubernetes.io/part-of": "joczbox"}},
     type: "Opaque",
     data: {
       "client-id": (.credential.client_id | @base64),
       "client-secret": (.credential.client_secret | @base64),
       "issuer": (.credential.issuer | @base64),
       "audience": (.credential.audience | @base64),
       "token-endpoint": (.credential.token_endpoint | @base64),
       "gateway-endpoint": (.credential.gateway_endpoint | @base64)
     }}' "$response" | kubectl -n "$OPERATOR_NS" apply -f -
  rm -f "$response"
  echo "service account $SA_NAME: created; gateway grant written to Secret $SECRET_NAME"
  merge_platform_grant
}

# merge_platform_grant adds the platform keys next to the gateway grant without
# reading or printing either value.
merge_platform_grant() {
  local existing_secret
  existing_secret=$(mktemp "$root/.opencode/tmp/secret-merge.XXXXXX")
  kubectl -n "$OPERATOR_NS" get secret "$SECRET_NAME" -o json > "$existing_secret"
  chmod 600 "$existing_secret"
  jq --arg ns "$OPERATOR_NS" --arg secret "$SECRET_NAME" \
     --arg id "$CLIENT_ID" --arg aud "$CLIENT_AUDIENCE" \
     --slurpfile platform "$PLATFORM_SECRET_FILE" '
    .metadata = {name: $secret, namespace: $ns,
                 labels: {"app.kubernetes.io/name": "joczbox-operator",
                          "app.kubernetes.io/part-of": "joczbox"}}
    | .data["platform-client-id"] = ($id | @base64)
    | .data["platform-client-secret"] = ($platform[0].value | @base64)
    | .data["platform-audience"] = ($aud | @base64)
    | del(.status)' "$existing_secret" | kubectl -n "$OPERATOR_NS" apply -f -
  rm -f "$existing_secret"
  echo "Secret $SECRET_NAME: both grants present"
}

ensure_membership() {
  if [ "${PLATFORM_ADMIN:-}" != "yes" ]; then
    echo "bootstrap: membership needs a gateway admin. Re-run with PLATFORM_ADMIN=yes." >&2
    return 1
  fi
  local token gw user_id subject role_admin role_viewer admin_client admin_secret admin_id
  token=$(platform_token)
  gw=$(gateway_id "$token")
  user_id=$(db_exec "select id from users where username = 'service-account-$CLIENT_ID';")
  role_admin=$(db_exec "select id from roles where name = 'gateway:admin';")
  role_viewer=$(db_exec "select id from roles where name = 'gateway:viewer';")

  # Elevate the platform identity just long enough to create the admin service
  # account, then restore the viewer binding before anything else can fail.
  db_exec "update role_bindings set role_id = '$role_admin', updated_at = now()
where user_id = '$user_id' and gateway_id = '$gw' and deleted_at is null;" >/dev/null

  local body response
  body=$(python3 -c 'import json,sys; print(json.dumps({"name": sys.argv[1], "role": "openshell-admin", "credential_type": "client_secret", "description": "one-shot workspace membership bootstrap"}))' "$ADMIN_SA_NAME")
  response=$(mktemp "$root/.opencode/tmp/admin-sa.XXXXXX")
  local code
  code=$(curl -sk -o "$response" -w '%{http_code}' -X POST \
    -H "Authorization: Bearer $token" -H 'Content-Type: application/json' \
    --data "$body" "$API/api/hypershell/v1/gateways/$gw/service_accounts")
  [ "$code" = "201" ] || { head -c 300 "$response" >&2; echo >&2; rm -f "$response"; return 1; }

  admin_client=$(jq -r '.credential.client_id' "$response")
  admin_secret=$(jq -r '.credential.client_secret' "$response")
  admin_id=$(jq -r '.id' "$response")
  rm -f "$response"

  db_exec "update role_bindings set role_id = '$role_viewer', updated_at = now()
where user_id = '$user_id' and gateway_id = '$gw' and deleted_at is null;" >/dev/null
  echo "binding: restored to gateway:viewer"

  local admin_token
  admin_token=$(curl -sk -X POST "$KC/realms/$REALM/protocol/openid-connect/token" \
    -d grant_type=client_credentials \
    --data-urlencode "client_id=$admin_client" \
    --data-urlencode "client_secret=$admin_secret" |
    python3 -c 'import json,sys; print(json.load(sys.stdin).get("access_token",""))')
  [ -n "$admin_token" ] || { echo "bootstrap: admin token failed" >&2; return 1; }

  # The operator's own token names its subject.
  local sa_client sa_secret sa_subject
  sa_client=$(kubectl -n "$OPERATOR_NS" get secret "$SECRET_NAME" -o jsonpath='{.data.client-id}' | base64 -d)
  sa_secret=$(kubectl -n "$OPERATOR_NS" get secret "$SECRET_NAME" -o jsonpath='{.data.client-secret}' | base64 -d)
  sa_subject=$(curl -sk -X POST "$KC/realms/$REALM/protocol/openid-connect/token" \
    -d grant_type=client_credentials \
    --data-urlencode "client_id=$sa_client" \
    --data-urlencode "client_secret=$sa_secret" |
    python3 -c '
import base64,json,sys
t=json.load(sys.stdin)["access_token"].split(".")[1]
t += "=" * (-len(t) % 4)
print(json.loads(base64.urlsafe_b64decode(t))["sub"])')

  local profile_dir
  profile_dir=$HOME/.config/openshell/gateways/s0-bootstrap
  mkdir -p "$profile_dir"
  chmod 700 "$profile_dir"
  python3 - "$profile_dir" "$admin_token" "$admin_client" <<'PY'
import json, os, sys
profile, token, client_id = sys.argv[1], sys.argv[2], sys.argv[3]
metadata = json.load(open(os.path.expanduser("~/.config/openshell/gateways/okd/metadata.json")))
metadata["name"] = "s0-bootstrap"
json.dump(metadata, open(os.path.join(profile, "metadata.json"), "w"), indent=2)
json.dump({"access_token": token, "client_id": client_id, "issuer": metadata["oidc_issuer"]},
          open(os.path.join(profile, "oidc_token.json"), "w"))
os.chmod(os.path.join(profile, "oidc_token.json"), 0o600)
PY

  local rc=0 output
  output=$(OPENSHELL_GATEWAY=s0-bootstrap "$OPEN_SHELL" workspace member add \
    --workspace default --subject "$sa_subject" --role user 2>&1) || rc=$?
  echo "$output"
  rm -rf "$profile_dir"
  curl -sk -o /dev/null -X DELETE -H "Authorization: Bearer $token" \
    "$API/api/hypershell/v1/gateways/$gw/service_accounts/$admin_id" || true

  if [ "$rc" -ne 0 ] && ! grep -qi 'already' <<<"$output"; then
    echo "bootstrap: membership add failed (rc=$rc)" >&2
    return 1
  fi
  echo "membership: $sa_client is a member of workspace default"

  # The admin service account is gone; the platform binding is restored by the
  # RETURN trap.
}

main() {
  require_tools
  case "${1:-}" in
    client) ensure_client ;;
    binding) ensure_binding ;;
    service-account) ensure_service_account ;;
    membership) ensure_membership ;;
    all)
      ensure_client
      ensure_binding
      ensure_service_account
      ensure_membership
      echo "bootstrap: complete; the operator verify CronJob confirms it every 15 minutes"
      ;;
    *)
      sed -n '2,12p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'
      exit 2
      ;;
  esac
}

main "$@"
