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

### D7 — Local image build and push (default)

Build images on the workstation with Podman and push them to the internal
registry route, for **both** the devcontainer and the operator image. The
cluster is shared and in-cluster builds are much slower, so local is the
default:

- `hack/devcontainer-up.sh` builds/pushes the jumpstarter image and creates the
  sandbox.
- `hack/local-build.sh` builds/pushes the operator image (manager + relay);
  `make local-deploy` also rolls the deployments. `hack/live-build.sh` remains
  only as an exception for environments without local Podman.

Limit: the build needs local Podman and the route's TLS is skipped for the
push. Follow-up: a reproducible CI build if required.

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

The operator writes `known_hosts` with the target's host public key. It opens a
short `ssh` session through the relay with `StrictHostKeyChecking=accept-new`
into a temporary known_hosts file, reads the key back, and verifies it against
the SDK's `HostKeyFingerprint` before pinning it. `StrictHostKeyChecking yes` is
used for the real link.

Why not `ssh-keyscan`: the sandbox runtime refuses `ssh-keyscan` (exits 1 with
no output) even when it is in the policy binary list, while `/usr/bin/ssh` is
allowed and works. The accept-new session is immediately verified against the
gateway fingerprint, so the pin is not weakened.

Limit: the first-use key is trusted only long enough to check the fingerprint;
a mismatch fails closed. Follow-up: the gateway may publish the public key
directly in a future SDK.

### D11 — Operator writes the SSH config through the gateway

After the agent sandbox is Ready, the operator writes the SSH config and
`known_hosts` with the gateway writer's `Exec`. OpenSSH expands `~` from the
**passwd entry**, not `$HOME`, and the OpenShift arbitrary UID has
`/sandbox/home` while `$HOME=/sandbox`. The operator therefore writes the
config to both `/sandbox/.ssh/config` and the passwd home's `.ssh/config`; the
known_hosts path in the config is absolute (`/sandbox/.ssh/known_hosts`).

No new Kubernetes RBAC and no volume mounts (the sandbox create API has none).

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
- **First-use host key**: the accept-new session trusts the key long enough to
  verify the SDK fingerprint; a mismatch fails closed. The runtime refuses
  `ssh-keyscan`, so the `ssh` session is the discovery mechanism.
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
