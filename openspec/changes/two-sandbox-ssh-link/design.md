## Context

The agent sandbox and the jumpstarter devcontainer are both OpenShell sandboxes.
There is no direct pod-to-pod path: the gateway is the only way in, and a
sandbox runs no sshd. The agent image already has `ssh`, `scp` and `sftp`; it
has no `openshell` CLI, no `socat`/`nc`, and no gateway credential. The agent
sandbox policy denies all egress except explicitly listed hosts.

Verified on `v0.1.11-rhaiv.0`:

- `openshell sandbox exec` streams reset at about 15 seconds (`h2 … INTERNAL_ERROR`)
  even with one-second output; SSH survives a 45-second `sleep` and a 30-second
  streamed command. Long work must use SSH.
- `openshell sandbox ssh-config` uses `ProxyCommand openshell ssh-proxy`; the
  gateway spawns the shell in the sandbox (no sshd in the image).
- The SDK exposes `SSH().CreateSession` (`GatewayHost`, `GatewayPort`,
  `GatewayScheme`, `Token`, `HostKeyFingerprint`, `ExpiresAtMs`) and
  `SSH().Tunnel`, which forwards a TCP stream with the token handled in-process
  and auto-revoked on close.
- The gateway applies one `workspace_default_storage_size` per gateway; the
  proto's per-sandbox `volume_claim_templates` is reserved/removed.
- The operator always passes `Command: ["/usr/local/bin/k8s-entrypoint.sh"]`
  for sandboxes it creates as `Workspace` children. A devcontainer created
  directly with the OpenShell CLI avoids that path entirely.

## Goals / Non-Goals

### Goals

- Let an agent sandbox run `ssh devcontainer` and work in the jumpstarter
  devcontainer, including builds longer than the `exec` limit.
- Keep the gateway session token and OIDC client secret out of the agent.
- Make the link declarative, observable, and fail closed.
- Keep the first increment to one `Workspace` (the agent) plus one
  CLI-created devcontainer sandbox.

### Non-Goals

- A second `Workspace` CR for the devcontainer.
- A `spec.storage` CRD field or per-sandbox storage sizes.
- Per-workspace authentication of the relay, or a dedicated linking identity.
- Operator-managed relay lifecycle or dynamic multi-target mapping.
- On-demand pairing/rotation UI.
- Changing the OpenShell gateway or CLI.

## Decisions

### D1 — Pre-deployed relay, not an injected session

A single relay Deployment + Service in `joczbox` runs the SDK `SSH().Tunnel`
to the named devcontainer sandbox and exposes a TCP port. The agent uses plain
`ssh` to the relay. The relay holds the OIDC client secret
(`joczbox-operator-oidc`) and never writes the session token anywhere.

Why: the operator has no Deployment/Service RBAC, the agent has no `openshell`
binary or gateway egress, and a relay avoids a token-refresh loop inside the
sandbox. The alternative (inject a session + `openshell` binary + gateway
egress) needs an image rebuild and a credential in the agent.

Limit: one relay for one target, manually deployed, unauthenticated ClusterIP.
Follow-up: operator-managed per-target relays with a per-workspace grant.

### D2 — No gateway credential in the agent

The relay is the only holder of the OIDC secret and the only creator of session
tokens. The agent receives only the relay endpoint, the user, and the pinned
host key.

Limit: the relay is shared and unauthenticated for now; any pod that can reach
the ClusterIP can use it. Follow-up: a per-workspace token in the relay and a
NetworkPolicy.

### D3 — Automatic link from `spec.devcontainer.name`

The agent workspace declares the target **sandbox name**; the operator links
when that sandbox is Ready. No annotation dance, no second CR.

Limit: the link is always on once declared; no consent/rotation. Follow-up:
reuse the single-use pairing pattern.

### D4 — Shared operator identity

The relay uses `joczbox-operator-oidc`, the same client the operator uses. No
new Keycloak client or RBAC.

Limit: all links look like the operator at the gateway; no per-user attribution.
Follow-up: a dedicated least-privilege client per installation/workspace.

### D5 — CLI-created devcontainer sandbox, not a second Workspace

The devcontainer is created once by a script using
`openshell sandbox create --from <local-image> --policy ... --upload ...`.
The script names the sandbox (default `jumpstarter-dev`) and the agent declares
that name in `spec.devcontainer.name`.

Why: it avoids a second `Workspace` CR, the operator's hardcoded
`/usr/local/bin/k8s-entrypoint.sh`, and the CRD field work. The CLI also
supports the devcontainer's CPU/memory requests and the `--upload` of the work
tree, which the operator's `CreateSpec` does not expose today.

Limit: the devcontainer is not declaratively managed by the operator; a script
must recreate it. Follow-up: a dedicated devcontainer `Workspace`/CRD or an
operator create path that accepts a command and resources.

### D6 — No entrypoint shim

Because the devcontainer is created by the CLI and not by the operator's
`Workspace` create path, the operator's hardcoded entrypoint does not apply.
The image does not need a `k8s-entrypoint.sh` shim for this increment. If the
devcontainer is later moved under a `Workspace`, add the shim or a
`spec.image.command` field at that time.

### D7 — Local image build and push

Build the devcontainer image on the workstation with Podman and push it to the
internal registry route
(`default-route-openshift-image-registry.apps.okd.kieley.io/joczbox/jumpstarter-devcontainer`).
This is faster than an in-cluster build on the single-node cluster.

Limit: the build needs local Podman and the route's TLS is skipped for the
push. Follow-up: a reproducible in-cluster BuildConfig if the image must be
rebuilt by CI.

### D8 — Gateway-wide 8 Gi; temporary space for caches

Set `server.workspaceDefaultStorageSize: 8Gi` on the gateway Helm release. The
devcontainer uses `/tmp` for toolchain caches (ephemeral), so it does not depend
on a large per-workspace PVC. No `spec.storage` CRD field is added in this
increment.

Why: the platform has no per-sandbox storage field; the gateway-wide setting is
the only lever. The devcontainer's `/tmp` caches make the exact PVC size less
critical, and the CRD field can be added when it is actually required.

Limit: every workspace gets 8 Gi; the Helm value is not yet exposed by the
HyperShell control plane, so a controller-driven gateway upgrade can reset it.
Follow-up: a `GATEWAY_WORKSPACE_STORAGE_SIZE` env in the control plane and a
per-sandbox/CRD field when OpenShell supports it.

### D9 — SSH, not exec

The link is TCP/SSH through the relay. The operator must not implement the link
with `exec`, and task/seed/publish paths that can exceed 15 seconds must use SSH
or detached execution.

### D10 — Host-key pinning via the relay

The operator writes `known_hosts` with the target's host public key. It obtains
the key with `ssh-keyscan` from the agent through the relay (the agent has
`ssh-keyscan`), and cross-checks the result against the SDK's
`HostKeyFingerprint` when available. `StrictHostKeyChecking yes` is set.

Limit: `ssh-keyscan` runs through the relay before the link is reported Ready;
a mismatch fails closed. Follow-up: the gateway may publish the public key
directly in a future SDK.

### D11 — Operator writes the SSH config through the gateway

After the agent sandbox is Ready, the operator writes `/sandbox/.ssh/config` and
`/sandbox/.ssh/known_hosts` with the gateway writer's `Exec`/`Upload`. No new
Kubernetes RBAC and no volume mounts (the sandbox create API has none).

Limit: the config is written after readiness, so a very early `ssh` fails until
`Linked=True`. The condition is the readiness signal.

### D12 — Relay flags and target validation

The operator exposes `--devcontainer-relay-endpoint` and
`--devcontainer-relay-target` (the target sandbox name). It links only when
`spec.devcontainer.name` equals the configured target; otherwise `Linked=False`
with "relay target not configured". This prevents pointing an agent at the
wrong sandbox with a fixed relay.

Limit: one target per installation. Follow-up: operator-managed relays or a
target query parameter with authentication.

## Risks / Trade-offs

- **Shared relay**: unauthenticated ClusterIP, one target. Accepted for the
  first increment; the relay is in the project namespace and only forwards to
  the configured devcontainer.
- **Shared identity**: no per-user audit. Accepted; a dedicated client is a
  follow-up.
- **Manual devcontainer lifecycle**: the CLI-created sandbox is not managed by
  the operator. Accepted; a script recreates it. Follow-up: a devcontainer CRD
  or Workspace create path with command/resources.
- **Gateway-wide storage**: all sandboxes get 8 Gi. Accepted; the single-node
  cluster can absorb it, and `/tmp` carries the devcontainer caches.
- **`ssh-keyscan` trust**: the first scan is trust-on-first-use; the SDK
  fingerprint cross-check narrows it.
- **15 s exec limit**: the link is SSH, but the operator's seed/publish paths
  still use `exec` for short commands; any long task must use SSH/detached
  execution. This is a platform bug to report.
- **Helm value durability**: the 8 Gi setting can be dropped by a
  controller-driven gateway upgrade until the control plane exposes it.

## Test Strategy

- Unit: `spec.devcontainer.name` validation, link target mismatch, SSH
  config/known_hosts rendering, re-link and cleanup decisions,
  condition/reason stability. Use fakes for the gateway and relay.
- Integration (envtest): CRD field, status/conditions, finalizer cleanup.
- Live: relay tunnel, `ssh devcontainer`, `make` over SSH, `scp` to `/sandbox`,
  a 45 s command, target recreation and re-link, clearing the declaration.
- Coverage: ≥80% on new packages, 100% of error-classification branches.
