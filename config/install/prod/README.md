# Production-ish installation

The same software as development, pinned. It moves only when a fix or a required
feature justifies it — never as a side effect of a development release.

| Item | Value |
|---|---|
| Namespace | `joczbox-prod` |
| Software | exactly the digests in `releases/<version>.yaml` |
| Operator flags | as development, plus `--require-inference` if the installation is locked to one class |
| Inference | both classes unless locked; production publishes too (interactive and task) |
| Secrets | its own `joczbox-runtime`, `joczbox-operator-oidc`, forge secrets; the provider credential stays in `joczbox-bootstrap` |
| Sandbox names | `p-` prefix, ≤19 characters |

Apply a release:

```sh
hack/apply-release.sh --manifest releases/0.1.0-rc.0.yaml --namespace joczbox-prod
```

The script applies the CRD (additive), the operator image and the publish image,
then verifies. Re-running it is a no-op, so it is safe during a maintenance
window.

## What a rollout does and does not touch

| Change | Running sandboxes |
|---|---|
| Operator image or flags | untouched — reconciliation resumes in-flight task and publish work |
| Publish image | untouched — new publish sandboxes only |
| Sandbox image (`joczbox-image:latest`) | untouched; **new** workspaces get it, existing ones keep theirs |
| CRD (additive) | untouched |

A new sandbox image therefore reaches an existing workspace only by recreating
it, which destroys its storage: that is the maintenance-window case.

## Before upgrading the CRD

`hack/crd-compat.sh` compares the CRD with the previous release tag and fails a
removed property, a type change, a new required property, or a new nested
default — the four ways a development schema change can break a pinned operator.
