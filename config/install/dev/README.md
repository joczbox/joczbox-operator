# Development installation

One namespace, one operator, one gateway. Development moves daily; it is not
pinned to a release manifest.

| Item | Value |
|---|---|
| Namespace | `joczbox-dev` |
| Operator flags | `--enable-writes`, `--route-gateway=openshell-grpc-gateway`, `--route-section=grpc`, `--provider=<extras>`, `--publish-provider=...`, `--publish-policy-profile=...`, `--job-image=<publish>`, `--allowed-inference-providers=local-llm,remote-rh-enmaas` |
| Inference lock | none — both classes available |
| Secrets | `joczbox-runtime`, `joczbox-operator-oidc`, `joczbox-forgejo-ro`, `joczbox-forgejo` (write, publish path only) |
| Provider credential | `joczbox-bootstrap/joczbox-enmaas` (outside the operator's namespace) |
| OpenShell scope | `dev` (created at bootstrap; the name is permanent) |
| Sandbox names | the workspace name, ≤19 characters; independent of the other environment |

Workspaces declare their class: `spec.inference: local|remote`; absent means
local. Both `interactive` and `task` work on either class, and tasks publish.

Egress is provider-supplied: the base policy grants no lab access, the local
profile the model/image-model/embedding ports, the remote profile the hosted
endpoint and the embedding port. A sandbox created before a profile change keeps
its policy until it is recreated.

Bootstrap once per cluster and gateway:

```sh
hack/bootstrap-providers.sh --gateway <name> --workspace default
```

Deploy the latest operator build directly (no manifest):

```sh
make deploy-write-mode IMG=<image>
```
