# Data model: environments and inference classes

Everything here is additive to `api/v1alpha1`. Nothing is removed or retyped, so
a pinned operator keeps reconciling after development upgrades the schema (R6).

## Workspace spec

| Field | Type | Where | Meaning |
|---|---|---|---|
| `spec.inference` | enum `local` \| `remote` | Workspace | Which provider and model this sandbox may use. Optional: **absent means `local`** (R10). The effective class is immutable once a sandbox exists (R5). |
| `spec.providers` | []string | Workspace | Extra providers beyond the inference one. The inference providers are declared by `spec.inference`, not here. |

`spec.mode` (`interactive` \| `task`) is unchanged and independent.

## Workspace status

| Field | Type | Meaning |
|---|---|---|
| `status.inference` | string | The **effective** class the sandbox carries — `local` for a workspace that declares nothing. |
| `status.providers` | []string | Sorted list of providers the sandbox actually carries (bounded by 16). Attach converges asynchronously, so it can lag the spec. |
| `status.conditions[Valid]` | condition | `InferenceForbidden`, `InferenceImmutable`, `ProviderNotAllowed`, `SandboxNameTooLong` are added to the vocabulary. |
| `status.conditions[Ready]` | condition | `InferenceImplicit` warns that the class was inferred as local. |

## Installation configuration (operator flags)

| Flag | Default | Meaning |
|---|---|---|
| `--allowed-inference-providers` | `local-llm,remote-rh-enmaas` | Inference providers a workspace may end up with. Non-inference providers are not constrained. |
| `--require-inference` | empty | `local` or `remote` locks the installation to one class, compared against the **effective** class (so `local` accepts unclassified, `remote` does not). |
| `--provider` | empty | Still supported as a forced extra provider; no longer used to select the inference provider. |

## Sandbox environment (operator → image contract)

| Variable | Value | Consumer |
|---|---|---|
| `JOCZBOX_INFERENCE` | `local` \| `remote` | Image entrypoint (default model) and task runner (task model) |
| `TASK_MODEL` | provider/model | Escape hatch; overrides the class-derived task model |
| `OPENCODE_SERVER_PASSWORD`, `OPENCODE_PAIR_URL`, `OPENCODE_WEB_ORIGIN` | unchanged | Supervisor |

## Provider mapping

| Class | Provider instance | Profile it is created from | Egress the sandbox has | Model |
|---|---|---|---|---|
| `local` | `local-llm` | `joczbox-local-llm` | the installation's lab host on the model API, image-model and embeddings ports (`8080`, `8090`, `11434` in the example profile) | `lab/$OPENCODE_LLM_MODEL` |
| `remote` | `remote-rh-enmaas` | `joczbox-remote-rh-enmaas` | HTTPS to the provider's endpoint plus the lab embedding port (dewey is local in every class) | `hosted/rits/deepseek-ai/DeepSeek-V4.1-Flash-1017` (default) |
| unclassified | deployment default or none | — | whatever is attached | image default (`lab/…`) |

Providers and their profiles are both **workspace-scoped** in OpenShell, and a
provider is created from a profile by name: there is no rename. Each scope the
operator uses therefore needs both instances created once, before a workspace
declares a class (R14).

| Bootstrap fact | Value |
|---|---|
| existing `local-llm` | instance of `fullsend-local-llm` (`inference=false`, lab port, no credential) — replaced by the joczbox profile |
| existing `enmaas` | instance of `enmaas` (`inference=true`, `ENMAAS_API_KEY`, port 443) — retired after `remote-rh-enmaas` is in use |
| rename | not supported: create the new instance, switch, retire the old |
| verification | `openshell provider get <name>` in the scope, or `Providers().Get` from the operator |
| remote credential | `joczbox-bootstrap/joczbox-enmaas`, key `ENMAAS_API_KEY` — outside the operator's namespace-scoped Role |

The base sandbox policy grants no lab egress: each class's profile does (R17), so
a remote sandbox genuinely cannot reach the lab model. The addresses themselves
live in the site profiles and the provider definition, never in this repository
(R12). A provider that is attached without
its egress granted fails at the first model call, which is why the profile is
part of the installation checklist.

## Naming (superseded by spec 006)

Spec 006 gives each installation its own OpenShell workspace scope, so sandbox
names are independent across environments and the `d-`/`p-` prefix convention is
retired. The 19-character limit still applies (scope and sandbox names share it).

## Release manifest

`releases/<version>.yaml`, checked in:

```yaml
version: 0.1.0-rc.0
crd: v1alpha1
operator: sha256:…
sandbox: sha256:…
publish: sha256:…
sdk: github.com/ai-openshell/sdk-go v0.1.7
contracts:
  task: joczbox.task/v1
  taskResult: joczbox.task-result/v1
  publish: joczbox.publish/v1
  seed: joczbox.seed/v1
```

Applying a manifest sets three images and asserts the CRD API version. It does
not tag, build or mutate anything else.

## State transitions (validation)

| From | Trigger | To |
|---|---|---|
| no sandbox | `spec.inference` absent | valid, effective class `local`, `InferenceImplicit` warning |
| no sandbox | class allowed | valid, provider selected at create |
| no sandbox | effective class forbidden by `--require-inference` | `Valid=False` (`InferenceForbidden`) |
| no sandbox | `spec.providers` names an unlisted provider | `Valid=False` (`ProviderNotAllowed`) |
| live sandbox | `spec.inference` changed | `Valid=False` (`InferenceImmutable`), sandbox untouched |
| any | resolved sandbox name longer than 19 characters | `Valid=False` (`SandboxNameTooLong`) |
