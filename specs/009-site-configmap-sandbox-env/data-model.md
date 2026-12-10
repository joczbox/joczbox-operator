# Data model: inject site configuration from a ConfigMap

**Spec**: [spec.md](./spec.md) — **Plan**: [plan.md](./plan.md)

## CRD — additive

```yaml
spec:
  siteConfigMap: joczbox-site   # optional; defaults to "joczbox-site"
status:
  siteConfig:
    name: joczbox-site
    resourceVersion: "207570255"
```

| Field | Meaning |
|---|---|
| `spec.siteConfigMap` | Optional ConfigMap name (same pattern as `spec.policyProfile`). Default `joczbox-site`. |
| `status.siteConfig.name` | The ConfigMap applied at sandbox create. |
| `status.siteConfig.resourceVersion` | `metadata.resourceVersion` observed at create. |

`status.siteConfig` is set only after a successful sandbox create. It is
informational: no reconcile decision depends on it, and it is not used for
drift detection outcomes — it exists so an operator can see, from the cluster,
which resourceVersion of the site configuration a running sandbox was created with.

## Condition

| Type | Status | Reason | Meaning |
|---|---|---|---|
| `Valid` | True | `ValidationSucceeded` | Site ConfigMap valid; sandbox created with site keys |
| `Valid` | False | `SiteConfigMissing` | ConfigMap absent or unreadable; no sandbox created |
| `Valid` | False | `SiteConfigInvalid` | A whitelisted key failed validation (e.g. CR/LF in value); no sandbox created |

## Site ConfigMap contract

```yaml
apiVersion: v1
kind: ConfigMap
metadata:
  name: joczbox-site
  namespace: <installation namespace>
data:
  HOSTED_LLM_BASE_URL_SITE: https://llm.example.com/v1   # placeholder in the example; real value untracked
  HOSTED_MODEL: rits/deepseek-ai/DeepSeek-V4.1-Flash-1017
  OPENCODE_LLM_BASE_URL_SITE: http://llm.example.com:8080/v1
  OPENCODE_LLM_MODEL: example/lab-model
  DEWEY_EMBEDDING_ENDPOINT_SITE: http://llm.example.com:11434
  DEWEY_EMBEDDING_MODEL: granite-embedding:30m
```

Whitelisted keys only; all others are ignored with a warning. Values must be
single-line (no CR/LF). The image's `_SITE` bake becomes a fallback; the
sandbox spec environment wins.

## Injection order

```
env = whitelistedConfigMapValues  ∪  operatorComputedValues   (operator wins on collision)
```

The operator's computed values (runtime password, `JOCZBOX_INFERENCE`,
`JOCZBOX_DEVCONTAINER`, the pairing URL, the web origin) cannot be shadowed
because the whitelist does not contain their names and the merge order pins
the operator values last.

## Change semantics

A change to the ConfigMap never mutates a running sandbox. The next sandbox
recreate (image recreate, workspace delete/recreate) resolves the new values.
`status.siteConfig.resourceVersion` records what the running sandbox was created
with. In-place update was rejected: env is a create-time contract of the
sandbox spec, mirroring the image.
