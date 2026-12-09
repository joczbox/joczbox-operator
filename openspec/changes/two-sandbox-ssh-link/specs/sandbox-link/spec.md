## ADDED Requirements

### Requirement: Declared devcontainer target

A `Workspace` MAY declare `spec.devcontainer.name`, naming an OpenShell
devcontainer **sandbox** in the same gateway workspace scope. The operator MUST
treat an absent or empty value as "no link" and MUST NOT create a relay, write
SSH configuration, or report a `Linked` condition.

#### Scenario: No devcontainer declared

- **GIVEN** a `Workspace` with no `spec.devcontainer.name`
- **WHEN** the operator reconciles it
- **THEN** it reports no `Linked` condition and writes no SSH configuration into
  the sandbox

#### Scenario: Target declared but missing

- **GIVEN** a `Workspace` with `spec.devcontainer.name` set to a sandbox that
  does not exist in the scope
- **WHEN** the operator reconciles it
- **THEN** the `Linked` condition is `False` with a reason naming the missing
  sandbox, and no partial SSH configuration is written

### Requirement: Link readiness

The operator MUST report `Linked=True` only when the agent sandbox and the
target devcontainer sandbox are both Ready. It MUST NOT write the agent SSH
configuration for a target that is not Ready.

#### Scenario: Target still provisioning

- **GIVEN** an agent workspace whose target devcontainer sandbox is not Ready
- **WHEN** the operator reconciles the agent
- **THEN** the `Linked` condition is `False` with a reason that the target is
  not Ready, and the agent keeps any previously valid configuration

### Requirement: Gateway-mediated transport

The link MUST use the OpenShell gateway's SSH session. The operator MUST NOT
require a direct pod-to-pod path, a NetworkPolicy opening between sandboxes, or
an SSH daemon inside the target image.

#### Scenario: Target image has no sshd

- **GIVEN** a devcontainer sandbox that runs no SSH daemon
- **WHEN** the agent connects through the relay
- **THEN** the connection succeeds because the gateway terminates the SSH
  session and spawns the shell in the sandbox

### Requirement: No gateway credential in the agent

The gateway session token and the operator OIDC client secret MUST NOT be
written to the agent sandbox filesystem, its status, events, logs, or captured
fixtures. The relay MUST hold the credential and MUST redact it from any error
or log output.

#### Scenario: Agent inspects its configuration

- **GIVEN** a linked agent sandbox
- **WHEN** a process in the agent reads `/sandbox/.ssh/config` and
  `known_hosts`
- **THEN** it finds only the relay endpoint, the user, and the pinned host key;
  no token or client secret is present

### Requirement: Agent SSH interface

The operator MUST provide a plain OpenSSH configuration that makes
`ssh devcontainer` work with the `ssh` client already present in the agent
image. The configuration MUST name the relay endpoint, the target user, the
pinned known_hosts file, and a stable host alias.

#### Scenario: Interactive shell

- **GIVEN** a linked agent sandbox
- **WHEN** the agent runs `ssh devcontainer`
- **THEN** it gets an interactive shell in the target sandbox's workspace
  (`/sandbox`) as the target's sandbox user

### Requirement: Host-key pinning

The operator MUST pin the target sandbox's SSH host key in the agent's
`known_hosts` and MUST use strict host-key checking. It MUST refresh the pin
when the target sandbox is recreated and its host key changes.

#### Scenario: Host key changes

- **GIVEN** a linked agent whose target sandbox is recreated with a new host key
- **WHEN** the operator reconciles the link
- **THEN** it replaces the stale known_hosts entry and reports the new
  fingerprint in `status.link.hostKeyFingerprint`

#### Scenario: Unexpected host key

- **GIVEN** a relay that presents a host key different from the pinned one
- **WHEN** the agent connects
- **THEN** `ssh` refuses the connection

### Requirement: Re-link after target recreation

The operator MUST re-establish the link when the target sandbox identity
changes (a recreate, a stop/start that changes the host key, or a new sandbox
name). It MUST NOT leave the agent pointing at a dead relay target.

#### Scenario: Target recreated

- **GIVEN** a linked agent and a target sandbox that was deleted and recreated
- **WHEN** the operator observes the new target sandbox
- **THEN** it updates the relay target and the agent configuration, and
  `Linked=True` again only after the new target is Ready

### Requirement: Link cleanup

Deleting the agent `Workspace`, or clearing `spec.devcontainer.name`, MUST
remove the agent SSH configuration, revoke any relay session, and stop
reporting the `Linked` condition. The target devcontainer sandbox MUST NOT be
deleted or modified by the link.

#### Scenario: Clearing the declaration

- **GIVEN** a linked agent workspace
- **WHEN** the user clears `spec.devcontainer.name`
- **THEN** the operator removes `/sandbox/.ssh/config` and the link entries,
  revokes the relay session, and reports no `Linked` condition

### Requirement: Minimum agent egress

The operator MUST add exactly the relay endpoint and the `/usr/bin/ssh` binary
to the agent sandbox's network policy for the link. It MUST NOT grant the agent
egress to the gateway or to arbitrary cluster services.

#### Scenario: Policy inspection

- **GIVEN** a linked agent sandbox
- **WHEN** its policy is read
- **THEN** the only link-related rule is the relay host and port, scoped to
  `/usr/bin/ssh`

### Requirement: Link observability

The link MUST be observable through a `Linked` condition with `reason` and
`message`, and through `status.link` containing the target sandbox, the relay
endpoint, and the pinned host-key fingerprint. A failure MUST be a condition
with a stable reason, not a silent partial configuration.

#### Scenario: Relay unavailable

- **GIVEN** a linked agent whose relay is not running
- **WHEN** the operator reconciles the link
- **THEN** the `Linked` condition is `False` with a reason naming the relay, and
  the previous configuration is left untouched

### Requirement: Fail closed

Zero or multiple relay endpoints, a missing target sandbox, or an unparseable
host key MUST yield a `Linked=False` condition. The operator MUST NOT write a
partial SSH configuration or point the agent at an unverified endpoint.

#### Scenario: Ambiguous relay configuration

- **GIVEN** an operator configured with no relay endpoint or more than one
- **WHEN** a workspace declares a devcontainer
- **THEN** the `Linked` condition is `False` and no SSH configuration is written

### Requirement: Long-running work uses SSH

The link MUST support interactive and long-running commands, including `make`
and test suites, without depending on the gateway's `exec` stream. The operator
MUST NOT implement the link by wrapping `exec`.

#### Scenario: Build longer than the exec limit

- **GIVEN** a linked agent sandbox
- **WHEN** the agent runs a build that takes longer than 15 seconds over SSH
- **THEN** the command completes and its output is delivered in full

### Requirement: Same-scope target

For this increment both the agent and the devcontainer sandbox MUST be in the
same OpenShell gateway workspace scope. The operator MUST reject a
`spec.devcontainer.name` that resolves to a different scope.

#### Scenario: Cross-scope target

- **GIVEN** an agent workspace in scope `dev` and a target in scope `prod`
- **WHEN** the agent declares the target
- **THEN** the `Linked` condition is `False` with a reason that cross-scope
  links are not supported

### Requirement: File transfer

The link MUST support `scp` and `sftp` through the relay. The filesystem policy
MUST allow writes under `/sandbox` and `/tmp`; `rsync` is not required.

#### Scenario: Copy a file into the target

- **GIVEN** a linked agent sandbox
- **WHEN** the agent runs `scp file devcontainer:/sandbox/file`
- **THEN** the file is written under the target's `/sandbox`
