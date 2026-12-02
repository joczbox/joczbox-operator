# Contracts: environments and inference classes

Two seams change: the workspace API (additive) and the operator → image channel.
The release manifest is a third, checked-in document rather than an interface.

## 1. Workspace API

```go
// InferenceClass selects the provider and the model a sandbox may use.
// +kubebuilder:validation:Enum=local;remote
type InferenceClass string

const (
    InferenceLocal  InferenceClass = "local"
    InferenceRemote InferenceClass = "remote"
)

type WorkspaceSpec struct {
    // ... existing fields ...

    // Inference declares which provider and model this workspace may use.
    // Optional: absent means local (the privacy-preserving default). The
    // effective class is immutable while a sandbox exists.
    // +optional
    Inference InferenceClass `json:"inference,omitempty"`
}
```

Status addition:

```go
// Inference is the effective class the sandbox carries. A workspace that
// declares nothing reports "local".
// +optional
Inference string `json:"inference,omitempty"`

// Providers is the sorted set of providers the sandbox actually carries.
// +optional
Providers []string `json:"providers,omitempty"`
```

### Validation

| Situation | Result |
|---|---|
| class absent | valid; effective class `local`; `InferenceImplicit` warning |
| effective class allowed by `--require-inference` (or empty flag) | valid |
| effective class forbidden by `--require-inference` | `Valid=False`, reason `InferenceForbidden` |
| inference provider outside `--allowed-inference-providers` | `Valid=False`, reason `ProviderNotAllowed` |
| resolved sandbox name longer than 19 characters | `Valid=False`, reason `SandboxNameTooLong` |
| provider attached but its egress is not granted | attach succeeds, the first model call fails; the installation checklist covers it |
| class changed on a workspace with a sandbox | `Valid=False`, reason `InferenceImmutable`, sandbox untouched |

## 2. Operator → image

The operator sets one variable in `CreateSpec.Environment`:

| Variable | Values | Meaning |
|---|---|---|
| `JOCZBOX_INFERENCE` | `local` \| `remote` | The class, as declared. Absent means the image default (lab). |

The image maps it:

| Class | Default model | Notes |
|---|---|---|
| `local` | `lab/$OPENCODE_LLM_MODEL` | the pre-existing default |
| `remote` | `hosted/rits/deepseek-ai/DeepSeek-V4.1-Flash-1017` | overridable with `TASK_MODEL` for a task run |

The task runner MUST derive its `--model` from `JOCZBOX_INFERENCE` and MUST NOT
emit a `hosted/…` model when the class is `local`. A contract test asserts both.

## 3. Provider bootstrap (per OpenShell workspace scope)

A provider is created from a profile by name; there is no rename. Each scope the
operator uses (`gateway.Workspace`, currently `default`) needs both instances
before a workspace declares a class.

| Class | Instance | Profile | Credential | Verification |
|---|---|---|---|---|
| local | `local-llm` | `joczbox-local-llm` | none | `openshell provider get local-llm` |
| remote | `remote-rh-enmaas` | `joczbox-remote-rh-enmaas` | `ENMAAS_API_KEY` from `joczbox-bootstrap/joczbox-enmaas` (stable placeholder) | `openshell provider get remote-rh-enmaas` |

| Rule | Meaning |
|---|---|
| create, never rename | `remote-rh-enmaas` is created new; `enmaas` is retired after the switch |
| profile owns the endpoint | the address lives in the site profile, never in the repository |
| credential from a Secret | `hack/bootstrap-providers.sh` reads `joczbox-bootstrap/joczbox-enmaas` as the admin; the operator has no access path to that namespace |
| no silent fallback | the script uses the Secret by default and `--from-env` only when asked; it never prints the value |
| operator is read-only | `Providers().Get` reports `ProviderMissing`; creating one needs the credential, which the operator does not hold |
| egress is provider-supplied | the base policy grants no lab access; the local profile grants the model, image-model and embedding ports, the remote profile the hosted endpoint and the embedding port |
| a created provider without egress | fails at the first model call, which the installation checklist covers |

## 4. Release manifest

```yaml
version: 0.1.0-rc.0
crd: v1alpha1
operator: sha256:…
sandbox: sha256:…
publish: sha256:…
sdk: github.com/ai-openshell/sdk-go v0.1.7
contracts: { task: joczbox.task/v1, taskResult: joczbox.task-result/v1,
             publish: joczbox.publish/v1, seed: joczbox.seed/v1 }
```

| Rule | Meaning |
|---|---|
| `operator`, `sandbox`, `publish` | full image references including digest |
| `crd` | API version the operator expects; a newer installed version is fine if additive |
| `sdk` | the pinned SDK; a mismatch with `go.mod` fails the release check |
| re-apply | must be a no-op |
