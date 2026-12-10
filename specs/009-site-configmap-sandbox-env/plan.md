# Implementation plan: inject site configuration from a ConfigMap

**Spec**: [spec.md](./spec.md) — **Research**: [research.md](./research.md) —
**Data model**: [data-model.md](./data-model.md) — **Contract**: [contracts/site-configmap.md](./contracts/site-configmap.md)

## Summary

One operator increment. At sandbox create the operator reads a namespaced
`ConfigMap` (`joczbox-site` by default, overridable via `spec.siteConfigMap`),
injects a fixed whitelist of keys into the sandbox environment, and fails the
create closed with a named condition when the ConfigMap is absent or invalid.
The generic `joczbox-image` is unchanged; the entrypoint already resolves
`_SITE` values before the baked ones.

## Approach

1. CRD: add `spec.siteConfigMap` (optional, `^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`,
   same pattern as `spec.policyProfile`) and `status.siteConfig`
   (`name` + `resourceVersion`).
2. New `internal/controller/site_config.go`:
   - `siteConfigName(ws)` — spec override or `joczbox-site`.
   - `loadSiteConfig(ctx, namespace, name)` — read, validate, build the
     whitelisted env map; reject CR/LF in any value; error surfaces
     `Valid=False` with a named reason.
   - Whitelist:
     `HOSTED_LLM_BASE_URL_SITE`, `HOSTED_MODEL`,
     `OPENCODE_LLM_BASE_URL_SITE`, `OPENCODE_LLM_MODEL`,
     `DEWEY_EMBEDDING_ENDPOINT_SITE`, `DEWEY_EMBEDDING_MODEL`.
   - Merge order: site values first, operator-computed values last (operator
     always wins on a name collision).
3. `create.go`: build the env map with site values merged in; record the
   ConfigMap name and observed resourceVersion in `status.siteConfig` after a
   successful create.
4. Missing/unreadable/malformed ConfigMap → `Valid=False` with
   `SiteConfigMissing`/`SiteConfigInvalid`; no sandbox created.
5. `config/samples/joczbox_siteconfigmap.yaml`: public example with
   placeholders; `config/site/` carries the real one, untracked.
6. Tests: merge order; whitelist enforcement; CR/LF rejection; missing map;
   override name; resourceVersion recorded; extra keys ignored.
7. Rollout: create the ConfigMap in `joczbox-prod` (git-ignored), recreate
   `agent-dev`, verify a hosted prompt roundtrip with no image rebuild;
   then verify a workspace in a scratch namespace with a different ConfigMap
   resolves different endpoints — same digest.

## File map

| File | Change |
|---|---|
| `api/v1alpha1/workspace_types.go` | `Spec.SiteConfigMap`, `Status.SiteConfig` |
| `internal/controller/site_config.go` | load/validate/inject site configuration |
| `internal/controller/workspace_controller.go` / `create.go` | create-time merge and status recording |
| `internal/controller/site_config_test.go` | unit tests |
| `internal/controller/suite_test.go` (envtest) | create path with site ConfigMap |
| `config/samples/joczbox_siteconfigmap.yaml` | public example |
| `config/site/` | real `joczbox-site.yaml` (untracked) |
| `specs/009-site-configmap-sandbox-env/` | spec, research, plan, tasks, data model, contract |
| `CHANGELOG.md`, `releases/` | release at the version decision |

## Constitution check

| Principle | Result |
|---|---|
| I. Autonomous collaboration (artifacts, not runtime coupling) | Pass — the ConfigMap is a file artifact; no new coupling between heroes |
| II. Composability first | Pass — additive CRD field and status block; generic image for all installs |
| III. Observable quality | Pass — status records name + resourceVersion; injected keys surface as a fixed set, values never logged |
| IV. Testability | Pass — unit + envtest coverage of every failure mode |
| V. Security by default | Pass — credentials stay in the provider path; values never in logs; CR/LF rejected; fail closed |

## Risks

| Risk | Mitigation |
|---|---|
| Existing workspaces created before the change | Create-time only; running sandboxes are not mutated on reconcile; recreating picks up the ConfigMap |
| A site loses its ConfigMap after upgrade | Fail closed with named condition; documented rollback is the same ConfigMap, not an image |
| A ConfigMap leaks into status/logs | Status records name + resourceVersion + key names only; no value is logged or emitted |
| Whitelist drift between image and operator | Whitelist is a code constant with a unit test; the image only reads, never invents, the keys |
| CRLF in pasted values breaks the gateway env | Rejected with a condition naming the key |

## Verification

- Unit: whitelist enforcement; CR/LF rejection; missing ConfigMap; override
  name; merge order; resourceVersion recording; extra keys ignored.
- Envtest: a workspace created with the site ConfigMap reaches `Valid=True`
  and `Ready=True`; with it missing, no sandbox is created and
  `Valid=False/SiteConfigMissing` is reported.
- Live: recreate `agent-dev` in `joczbox-prod` without rebuilding any image;
  OpenCode completes a hosted prompt. Then a scratch-namespace workspace with a
  different ConfigMap resolves different endpoints under the same digest.
- Gates: `make generate manifests`, `make test`, `make test-race`,
  `make lint`, coverage ≥80 % on new package/files.

## Complexity tracking

None. No new project, no new service, no new dependency.
