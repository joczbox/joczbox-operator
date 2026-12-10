# Research: inject site configuration from a ConfigMap

**Spec**: [spec.md](./spec.md) — **Plan**: [plan.md](./plan.md)

## The failure we are fixing

`joczbox-image` bakes `HOSTED_LLM_BASE_URL_SITE`, `OPENCODE_LLM_BASE_URL_SITE`
and `DEWEY_EMBEDDING_ENDPOINT_SITE` as `ENV` at build time (public example
placeholders `llm.example.com`, `10.0.0.20`). The phase-1 in-cluster builder
rewrites those ARGs from the untracked `.opencode/site/site.env` overlay to
produce the only correct image for the site. Every other build path — plain
`podman build`, an out-of-cluster rebuild, or a forgotten overlay — ships the
public examples byte-identically to the previous site build (verified with
`podman image inspect localhost/joczbox-image:main-20261209`: full cache reuse,
identical image ID). The sandbox boots, reports healthy, and OpenCode returns
`ECONNREFUSED` for every prompt; recovery required two sandbox recreations.

## The designed resolution order already exists

`scripts/k8s-entrypoint.sh` resolves each site value as
`${X_SITE:-${X:-<example>}}` (`_SITE` first, plain second, example last). The
sandbox spec env map is honoured by the OpenShell Kubernetes driver — the
operator already injects the runtime password and the inference class this way.
Delivering the site values through that same env map requires **no image
change and no driver change**; the image's `_SITE` bake becomes a fallback.

## The ConfigMap is the smallest configuration surface

- Site identity is a few strings: two HTTP endpoints and two model names
  (plus the embedding model). A ConfigMap is the idiomatic carrier.
- Secrets stay in the provider path; the `ENMAAS_API_KEY` never enters the
  sandbox environment.
- A ConfigMap is GitOps-friendly (the untracked `config/site/` overlay can
  produce it), auditable, and already has RBAC coverage in the namespace
  (the operator reads `joczbox-sandbox-policy`).

## Design choices

- **Fail closed.** A missing ConfigMap must block the create with a named
  condition; the operator must never create a sandbox bound to example
  placeholders. This converts the silent, user-visible failure into an
  immediate actionable error.
- **Whitelist.** Exactly six keys, mirroring the entrypoint's `_SITE` names.
  The image only reads; it never invents keys, so the set is stable.
- **Per-namespace, not per-workspace-count.** One `joczbox-site` ConfigMap per
  namespace — matches `joczbox-sandbox-policy`. The optional override
  (`spec.siteConfigMap`) mirrors `spec.policyProfile` for installations with
  more than one site profile.
- **Status records name and resourceVersion only.** Values are never exposed; the
  resourceVersion lets an operator detect a ConfigMap change without entering the
  sandbox. In-place update is deliberately unsupported; a ConfigMap change
  takes effect on the next recreate (identical to image changes).

## Alternatives rejected

- **Keep site values in the image only (status quo)**: the failure mode is
  silent and cost two sandbox recreations to diagnose from a browser error.
- **Move site values into `spec` on every Workspace**: leaks installation
  topology into every instance of the API; not composable; every workspace
  would carry the same site block.
- **Drive env from the gateway or driver config**: the gateway is shared and
  site-agnostic by design; driver config lives outside the cluster's
  configuration surface.
- **Operator fetches site values from a Secret**: site values are not secret;
  a ConfigMap is the honest object for configuration, a Secret for
  credentials.
