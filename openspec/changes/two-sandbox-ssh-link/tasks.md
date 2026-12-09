<!--
  [P] marks tasks eligible for parallel execution.
  Add [P] when a task: (a) touches different files from
  other [P] tasks in the group, (b) has no dependency
  on prior tasks in the group, (c) can safely execute
  without ordering constraints.
  Do NOT add [P] when tasks modify the same file —
  parallel workers will cause merge conflicts.
  Tasks without [P] run sequentially first, then [P]
  tasks run in parallel.
-->

## 1. Platform prep

- [ ] 1.1 Set the gateway Helm value `server.workspaceDefaultStorageSize=8Gi` and verify the rendered gateway TOML; record that the devcontainer uses `/tmp` for caches and that a `spec.storage` CRD field is deferred.
- [ ] 1.2 Build the jumpstarter devcontainer image locally with Podman (`--platform linux/amd64`, `PREWARM=0`) and push it to the internal registry for `joczbox/jumpstarter-devcontainer:latest`.
- [ ] 1.3 Verify the gateway can pull the internal image (the existing `openshell-gateway-sandbox` puller grant in `joczbox`).
- [ ] 1.4 Write `hack/devcontainer-up.sh` that builds/pushes the image and creates the sandbox with `openshell sandbox create --name jumpstarter-dev --from <internal-image> --cpu 4 --memory 8Gi --policy .devcontainer/openshell/sandbox-policy.yaml --detach --restart-policy always -- sleep infinity`.
- [ ] 1.5 Create the `jumpstarter-dev` sandbox from the script; verify `Ready`, `ssh`/exec, and that `make -C controller build` (longer than 15 s) works over SSH.

## 2. Relay

- [ ] 2.1 Add `cmd/relay` using the SDK `SSH().Tunnel`: read gateway endpoint/issuer/client id/secret, workspace scope, target sandbox, and listen address from env; copy bytes per connection; revoke on close.
- [ ] 2.2 Add unit tests for relay config parsing and assert the token/secret never appears in logs or errors.
- [ ] 2.3 Build the operator image locally with `hack/local-build.sh` (manager + relay), push it to the internal registry, and record the reference; `hack/live-build.sh` is only the in-cluster exception.
- [ ] 2.4 [P] Add the relay Deployment and Service under `config/relay/`, referencing `joczbox-operator-oidc` env and the fixed target; deploy to `joczbox`.
- [ ] 2.5 Verify the relay forwards `ssh-keyscan`/`ssh` to the devcontainer and that a closed connection revokes the session.

## 3. Agent link

- [ ] 3.1 Add `Spec.Devcontainer.Name` (the target sandbox name) to the CRD types; run `make generate manifests`.
- [ ] 3.2 Add `--devcontainer-relay-endpoint` and `--devcontainer-relay-target` flags; link only when `spec.devcontainer.name` equals the configured target.
- [ ] 3.3 Add unit tests for link decisions (absent target, missing sandbox, target not Ready, relay unset, target mismatch, cross-scope) and for SSH config/known_hosts rendering.
- [ ] 3.4 Implement the link reconcile: resolve the target sandbox by name in the scope, gate on both Ready, obtain the host key with an `ssh` accept-new session through the relay (the runtime refuses `ssh-keyscan`), verify the SDK fingerprint, and write the config to both `$HOME/.ssh` and the passwd home (`/sandbox/home/.ssh`) plus `known_hosts` via `Exec`.
- [ ] 3.5 Add the relay endpoint and `/usr/bin/ssh` to the base `joczbox-sandbox-policy` (or a dedicated profile) and verify DNS resolves the relay host from the agent.
- [ ] 3.6 Implement re-link when the target sandbox identity changes, cleanup when `spec.devcontainer.name` is cleared, and session revocation on delete.
- [ ] 3.7 Add the `Linked` condition and `status.link` (target sandbox, relay endpoint, host-key fingerprint).

## 4. Validation

- [ ] 4.1 Create an agent workspace with `spec.devcontainer.name: jumpstarter-dev` and verify `Linked=True` after both sandboxes are Ready.
- [ ] 4.2 [P] Run `ssh devcontainer` interactively, a build longer than 15 s, `scp` to `/sandbox`, and `sftp`.
- [ ] 4.3 [P] Grep the agent filesystem, status, events, and logs for the relay token/client secret; assert none are present.
- [ ] 4.4 Recreate the target sandbox and verify re-link with the new host key; clear `spec.devcontainer.name` and verify cleanup; delete the agent and verify cleanup/revocation.
- [ ] 4.5 Verify the gateway workspace default is 8 Gi and the devcontainer caches under `/tmp`; record the deferred CRD field.
- [ ] 4.6 Verify Dewey embeddings remain available in both the agent and the devcontainer (local agent, remote/path-scoped devcontainer).

## 5. Two-sandbox Zellij/OpenCode bootstrap (findings/zellij-session.md)

- [x] 5.1 Add a two-sandbox marker (for example `JOCZBOX_DEVCONTAINER`) so `k8s-session-init` and `k8s-shell` skip the 15-minute seed wait and the 30-second pane wait when no seed is present.
- [x] 5.2 Write `oczjflow-session` and rename the web-created Zellij session for a linked devcontainer; create the `jumpstarter` tab with `ssh devcontainer` and `cd /sandbox/jumpstarter`.
- [x] 5.3 Decide the OpenCode org-session behavior for an unseeded agent (skip cleanly or create a session at `/sandbox`).
- [x] 5.4 Warm the devcontainer (`PREWARM=1` or `jumpstarter-warm`) so the first build does not pay the full network download cost. Done: image `jumpstarter-devcontainer:warm-1504` (`cb87cba8…`) carries Go/uv/cargo caches; `jumpstarter-warm` seeds `/tmp/jumpstarter` (bin 374M, cargo 65M, go 710M, uv 854M) in the new sandbox.
- [x] 5.5 Fix the public exposure Host rewrite (`URLRewrite`/Host) or the gateway service-routing base domain so the pairing URL is public without a port-forward.
- [ ] 5.6 Decide Dewey's scope for the devcontainer source (run Dewey in the devcontainer, mirror the tree, or document agent-vault-only).
- [ ] 5.7 Resolve the sandbox device allowlist gap for `/dev/zero`; track [jumpstarter-dev/jumpstarter#1503](https://github.com/jumpstarter-dev/jumpstarter/issues/1503) for the portable test generator and file the OpenShell device-allowlist issue upstream.
- [x] 5.8 Move the devcontainer checkout to `/sandbox/src/<git-host>/<org>/<repo>`; make the work tab discover it under `/sandbox/src` and update the jumpstarter `devcontainer.json`/README.

## 6. Sandbox test-environment gaps (findings/zellij-session.md)

- [x] 6.1 Add `/dev/pts`, `/dev/ptmx`, `/dev/tty`, and `/dev/shm` to the devcontainer policy `read_write` (policy v4). Result: `pty.openpty()` still fails; `/dev/pts` is empty, so this needs a runtime devpts fix. Skip pty tests or run them on the host until then.
- [x] 6.2 Decide on egress for `quay.io` and `kojipkgs.fedoraproject.org` (flashers/uboot), or filter those tests in the sandbox. Done: a dev-only `test_fetches` policy block covers `quay.io`, the Quay CDN, Fedora koji, and GitHub release assets for the Python interpreter. `jumpstarter-cli-admin` is 85 passed (was 10 failed); the U-Boot RPM downloads; the two remaining U-Boot failures are missing `qemu-system-aarch64` (host-only). Keep the block out of shared/production policies.
- [x] 6.3 Run the supported subset (controller, Rust, portable Python packages), filter host-only tests (iOS/Appium/QEMU/USB/sudo), use a fresh sandbox, and run serially to avoid pty/port pressure. Done: serial 73-package sweep in `jumpstarter-dev` (`warm-1504`); 55 packages clean; 18 classified in `findings/zellij-session.md` (mapped bind, `killpg`, UDP `sendto`, egress, host-only, coverage instrumentation).
- [ ] 6.4 Change the jumpstarter test gRPC servers to bind `0.0.0.0:0`/`[::]:0` (the sandbox denies the `::ffff:127.0.0.1` mapped bind) and investigate the `killpg` `EPERM`; report the mapped-bind restriction upstream. Binds done: all explicit test binds use `0.0.0.0`, `bind_failures=0` (was 16). Remaining: gRPC **clients** still connect via `::ffff:127.0.0.1` and get `EACCES`; `[::1]` pairs work. A tracer confirmed `connect(::ffff:127.0.0.1) → EACCES` even with `ipv4:`. `killpg`/`setsid` are confirmed runtime denials. Upstream issue 4 in `findings/openshell-issues.md` now covers bind and connect.
- [ ] 6.5 Make `k8s-jumpstarter-shell` tolerate a relay restart (reconnect), and avoid rolling the relay during an active session.
- [x] 6.6 Warm the devcontainer (`PREWARM=1`/`jumpstarter-warm`) and export the cache dirs (`UV_CACHE_DIR`, `GOCACHE`, `CARGO_HOME`) for the next run. Done in `warm-1504`; the profile exports all four.
- [x] 6.7 **`make` fails with `Operation not permitted` (net-new, diagnosed).** The sandbox denies even no-op `setuid(getuid())`/`setgid(getgid())` with `EPERM`. GNU make (Fedora 4.3) spawns recipe programs with `posix_spawn` and `POSIX_SPAWN_RESETIDS` (flags `0x49`), so every recipe dies with `make: <program>: Operation not permitted` while direct `go test`/`cargo test` work. Fixed in the image: `warm-2328` compiles `/usr/local/lib/openshell-noresetids.so` and installs a `/usr/local/bin/make` wrapper; `make build` completes with no manual setup. The runtime fix (allow no-op id resets) remains upstream issue 1.
- [ ] 6.8 Report the gateway `h2 protocol error … INTERNAL_ERROR` observed on `openshell sandbox create` and on long `sandbox exec` streams; retry succeeded, but the stream drop also truncated two verification scripts.
- [ ] 6.9 **UDP `sendto`/`sendmsg` with a destination fails (net-new).** `sendto(b"x", ("127.0.0.1", port))` and the equivalent `sendmsg` return `EDESTADDRREQ`; `connect()` + `send()` works, and `recvfrom` works. This breaks every unconnected UDP path (tftp, snmp: 42 failures) and is a sandbox egress/socket-interception defect. Report upstream; filter those suites until fixed.
- [x] 6.10 Fix the coverage instrumentation: `python/pyproject.toml` has an unrecognised `[tool.coverage.run] skip_empty` option, and `pytest-cov.pth` instruments nested pytest children. Fixed in `fcefa534`: `skip_empty` removed and a root `conftest.py` fixture strips `COV_CORE_*`/`COVERAGE_PROCESS_START` from child processes. Verified: `jumpstarter-kubernetes` and `jumpstarter-mcp` pass with `--cov`; core and `exporter/session_test.py` report `internal_errors=0`.
- [ ] 6.11 Test robustness in the sandbox: mock the `quay.io` controller-version fetch in `cli-admin` `create_test`; make `has_passwordless_sudo()` catch `FileNotFoundError`; enlarge/relax the 5 s child-spawn budget in the androidemulator reap test; skip (not error) the `mitmproxy` demo tests when `JUMPSTARTER_HOST` is unset.
- [ ] 6.12 Manually file the drafts in `findings/openshell-issues.md` upstream (`ai-openshell/openshell`, cross-link `opendatahub-io/openshell`): RESETIDS/setuid, setsid/killpg, UDP sendto, mapped bind+connect, gateway h2 resets, device allowlist, devpts.

## 7. Docs and closeout

- [ ] 7.1 Update the operator README/AGENTS with the link, the CLI-created devcontainer, and the fixed-relay limitation.
- [ ] 7.2 Update the jumpstarter `.devcontainer/openshell/README.md` with the local build/push, the `--detach -- sleep infinity` create, and the 8 Gi/`tmp` cache guidance.
- [ ] 7.3 Record the 15 s `exec` limit, the Vault `pipefail` bug, the deferred per-sandbox storage field, and the relay hardening follow-ups.
- [x] 7.4 Run `make test`, `make lint`, and `openspec validate two-sandbox-ssh-link`; commit the increment on `opsx/two-sandbox-ssh-link`. Done 2026-12-09: `make test` passed (controller coverage 82.7%, envtest 1.37.0), `make lint` reported 0 issues, `openspec validate two-sandbox-ssh-link` returned "Change 'two-sandbox-ssh-link' is valid".
- [x] 7.5 Record the expected failure baseline for the OKD single-node cluster in `docs/test-baseline-okd-single-node.md`: environment snapshot, 60/73 clean Python packages, the 13 expected-failing packages with exact tests/reasons, the single-node note, and drift signals. Baseline v1, image `warm-2328`, source `87c7ff4d`.
