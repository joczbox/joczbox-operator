# Upstream asks (hypershell / OpenShell)

Two requests would remove the only non-declarative parts of the joczbox operator
bootstrap. Both are recorded with the evidence gathered from the live cluster on
2026-11-25.

## 1. Declared extra clients and bindings in the hypershell chart

**Now.** The realm is owned by hypershell: Keycloak is a plain Deployment whose
realm is rendered from ConfigMap `keycloak-realm` (`managed-by:
hypershell-lifecycle`) and imported at startup. Adding a client for another
component means calling the Keycloak Admin API from a script; a realm rebuild
drops it. A `KeycloakRealmImport` is not a workaround: it imports a realm as a
whole and would replace hypershell's.

**Ask.** A supported extension point, either:

- chart values such as `extraClients[]` / `extraRoleBindings[]` rendered into the
  realm ConfigMap, or
- documented merge semantics for additional imports into an existing realm.

**Done looks like.** `hack/bootstrap-platform.sh client` becomes a values entry;
no Keycloak Admin API call remains, and a realm rebuild reproduces the client.

## 2. Service-account identities in the gateway access API

**Now.** `POST /gateways/{id}/access` resolves the target through the identity
directory and returns `404 user "service-account-…" was not found in the identity
directory`. A service account can therefore never be granted `gateway:viewer`
through the API, and the operator's platform identity has to be inserted into
`role_bindings` directly — the only database write in the whole bootstrap.

**Evidence.**

```text
POST /api/hypershell/v1/gateways/example-client-id…/access
{"username":"service-account-hs-sa-…","role":"user"}
404 {"code":"not-found","reason":"user \"service-account-…\" was not found in the identity directory …"}
```

**Ask.** Let the directory resolution accept service-account users (they exist in
Keycloak with `preferred_username = service-account-<clientId>`, and the API
already accepts them as callers). Alternatively expose a machine-principal grant
endpoint guarded by `platform:admin`.

**Done looks like.** `hack/bootstrap-platform.sh binding` calls the API and no
longer touches `role_bindings`; `PLATFORM_ADMIN=yes` still gates it, but the
write is audited by hypershell rather than performed behind its back.

## 3. Optional: membership visibility

**Now.** Gateway workspace membership is only observable by asking the gateway as
an admin (`openshell workspace member list`). The `verify` subcommand detects a
missing membership indirectly — the sandbox read fails with
`not a member of workspace 'default'` — which is sufficient but not precise.

**Ask.** Surface memberships in the gateway or service-account read model so a
drift check can report "membership missing" instead of "gateway read denied".

**Done looks like.** `manager verify` names the missing grant directly.
