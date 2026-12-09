## Why

The two-sandbox development shape needs a joczbox agent sandbox (OpenCode/Zellij)
to do software development work inside a jumpstarter OpenShell devcontainer
sandbox. The agent already has an `ssh` client; OpenShell exposes a sandbox only
through its gateway, and `openshell sandbox exec` streams reset at about 15
seconds on `v0.1.11-rhaiv.0`, so `exec` is unsuitable for builds and tests. A
gateway-mediated SSH link is the transport that works.

The devcontainer is an OpenShell sandbox, not a second `Workspace` in this
increment. It is created once with the OpenShell CLI (from a locally built
image) and named by the agent's `spec.devcontainer.name`. The operator resolves
that sandbox and links to it. This avoids a second CR, the operator's hardcoded
entrypoint, and a per-sandbox storage declaration.

## What Changes

- Add `spec.devcontainer.name` to `Workspace`: the name of the target
  devcontainer **sandbox** in the same gateway scope.
- Add a pre-deployed SSH relay (a small TCP forwarder built from the operator
  image) that holds the operator's gateway identity and forwards to the named
  devcontainer sandbox through the OpenShell SDK `SSH().Tunnel`.
- When `spec.devcontainer.name` is set, the operator writes a plain SSH config
  and a pinned `known_hosts` entry into the agent sandbox and reports a
  `Linked` condition; the agent runs `ssh devcontainer` with the `ssh` client it
  already has.
- Add the relay endpoint and `/usr/bin/ssh` to the agent sandbox policy.
- Build the jumpstarter devcontainer image locally, push it to the single-node
  OKD internal registry, and provide a script that creates the devcontainer
  sandbox with the OpenShell CLI.
- Set the gateway workspace storage default to `8Gi`; the devcontainer uses
  `/tmp` for toolchain caches. No `spec.storage` CRD field in this increment.

## Capabilities

### New Capabilities

- `sandbox-link`: declare a devcontainer sandbox, establish a gateway-mediated
  SSH link from the agent sandbox, pin the target host key, report link status,
  and clean up on deletion or target recreation.

### Modified Capabilities

- `workspace-lifecycle`: the `Workspace` spec gains `devcontainer.name`; the
  create path is otherwise unchanged.

### Removed Capabilities

- None.

## Impact

- `api/v1alpha1/workspace_types.go`, generated CRDs, and `Workspace` spec
  validation.
- `internal/controller` link reconcile/status paths and the operator flags
  (`--devcontainer-relay-endpoint`, `--devcontainer-relay-target`).
- `cmd/` gains a `relay` subcommand; the operator image is rebuilt.
- `config/` gains the pre-deployed relay Deployment/Service and the agent
  policy rule.
- The jumpstarter `.devcontainer/openshell/` image is built/pushed locally;
  a script creates the devcontainer sandbox.
- The HyperShell gateway Helm values gain
  `server.workspaceDefaultStorageSize: 8Gi`.
- No new operator RBAC and no second `Workspace` CR.

## Constitution Alignment

Assessed against the Unbound Force org constitution
(`.specify/memory/constitution.md`).

### I. Autonomous Collaboration

**Assessment**: PASS

The link is declared desired state (`spec.devcontainer.name`) and observed
conditions/status, not a synchronous request between workspaces. The agent
consumes a self-describing SSH config and known_hosts artifact; the relay is
replaceable without changing the agent.

### II. Composability First

**Assessment**: PASS

A `Workspace` without `spec.devcontainer` behaves exactly as today. The relay
and the devcontainer are separate, independently usable components; the agent
image is unchanged.

### III. Observable Quality

**Assessment**: PASS

The link reports `Linked` with a reason/message and `status.link` (target
sandbox, relay endpoint, host-key fingerprint). Failures are conditions, not
silent partial configurations. Live verification is scripted and repeatable.

### IV. Testability

**Assessment**: PASS

Unit tests cover spec validation, link decisions, config rendering, re-link and
cleanup with fakes. A live end-to-end test covers the relay, SSH, `make`,
`scp`, and a long-running command. Coverage target is the repository's ≥80% on
new code.

### V. Security by Default

**Assessment**: PASS with a documented first-increment limitation

The gateway session token stays in the pre-deployed relay and is never written
to the agent, status, events, logs, or fixtures. The agent gets one egress rule
(relay endpoint + `/usr/bin/ssh`) and no gateway egress. Host keys are pinned.
The known limitation is that the relay is a shared, unauthenticated ClusterIP
for the first increment; per-workspace authentication and a dedicated
least-privilege identity are follow-ups.
