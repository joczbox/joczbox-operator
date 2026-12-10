# Contract: site ConfigMap (`joczbox-site`)

**Spec**: [../spec.md](../spec.md) — **Plan**: [../plan.md](../plan.md)

## Producer

Installation administrator (GitOps or manual `oc apply`). One ConfigMap per
installation namespace. Not managed by the operator (like
`joczbox-sandbox-policy`).

## Consumer

`joczbox-operator`, at sandbox create, in the Workspace's namespace.

## Shape

| Key | Required | Meaning (placeholder) |
|---|---|---|
| `HOSTED_LLM_BASE_URL_SITE` | yes (remote workspaces) | Hosted OpenAI-compatible endpoint |
| `HOSTED_MODEL` | yes (remote workspaces) | Model identifier for the hosted provider |
| `OPENCODE_LLM_BASE_URL_SITE` | yes (local workspaces) | Lab OpenAI-compatible endpoint |
| `OPENCODE_LLM_MODEL` | yes (local workspaces) | Lab model identifier |
| `DEWEY_EMBEDDING_ENDPOINT_SITE` | yes | Ollama-compatible embeddings endpoint |
| `DEWEY_EMBEDDING_MODEL` | yes | Embedding model identifier |

Every value must be a single line. Unknown keys are ignored (with a warning)
and never forwarded. Whitelist is closed under this contract; additions require
a spec change.

## Behaviour on error

| Condition | Outcome |
|---|---|
| ConfigMap absent / unreadable | `Valid=False/SiteConfigMissing`; no sandbox created; retry on next reconcile |
| Value contains CR or LF | `Valid=False/SiteConfigInvalid`; no sandbox created |
| Missing required key for the declared inference class | `Valid=False/SiteConfigInvalid`; no sandbox created |

Editing the ConfigMap after a sandbox is running has no effect on the running
sandbox; recreate applies the new values.
