# Test baseline — OKD single-node + OpenShell (jumpstarter devcontainer)

Date: 2026-12-08. Baseline v1.

This is the expected result of running the jumpstarter suites inside the
OpenShell devcontainer on this OKD single-node cluster. It is a **comparison
baseline**, not a claim that every failure is acceptable: the categories say
whether a failure is an upstream runtime gap, a host-only test, sandbox test
infrastructure, or an open product/test issue.

## Snapshot

| Item | Value |
| --- | --- |
| Cluster | OKD 4.22 (`oc` client `4.22.0-202609030033.p2.g96ed0f4.assembly.stream.scos9-96ed0f4`), single node |
| Kubernetes API | server `v1.35.6` (`gitCommit 68c342b9f2bd49663e239cc047b71df715bede1a`, `go1.25.14`) |
| Node | Intel Xeon D-1541, 16 CPUs, 125 GiB RAM, kernel `6.12.0-254.el10.x86_64` |
| Sandbox | `jumpstarter-dev` in workspace `dev`; cgroup 2 CPU / 8 GiB (the node view shows 16/125 GiB) |
| Devcontainer image | `jumpstarter-devcontainer:warm-2328`, digest `sha256:55baaa12542c8523a20dab84fe7857ee10771a4accce93c25982fdec8f73d632` |
| Devcontainer base | Debian GNU/Linux 12 (bookworm) |
| Toolchain | Python 3.14.8, Go 1.26.3, Rust 1.100.1, uv 0.13.10, GNU Make 4.3 (`/usr/local/bin/make` shim) |
| Source | `jumpstarter-dev/jumpstarter` `devcontainer-openshell` @ `87c7ff4d` (`fcefa534`, `e4cbac9a`, `87c7ff4d`); the image was built at `fcefa534`, the live checkout adds the CDN policy endpoint |
| OpenShell gateway | chart `openshell-0.1.11-rhaiv.0+hs`, app `v0.1.11-rhaiv.0` |
| Sandbox runtime | `quay.io/opendatahub/odh-openshell-sandbox:v0.1.11-rhaiv.0`; supervisor `…-supervisor:v0.1.11-rhaiv.0` |
| Policy | devcontainer policy @ `87c7ff4d`, version 3, hash `af3718833b2c2385df68e8b25944d8ebd91a4fb000ae5cb412f8562d231ebacd` |
| Egress | **dev-only** `test_fetches` block active: quay.io + CDN, Fedora koji, GitHub release assets |
| Agent | `agent-dev` linked to the devcontainer; the tests themselves run directly over SSH, not via the agent |

The dev-only egress block is part of the baseline. Without it, `cli-admin`,
`flashers` and the U-Boot download fail on egress. Do not copy that block into a
shared or production policy.

## How the baseline was produced

Serial, one pytest process per workspace package, no coverage, with failed
names and one-line reasons:

```sh
# Controller (envtest)
cd controller
KUBEBUILDER_ASSETS=/tmp/jumpstarter/bin/k8s/1.37.0-linux-amd64 \
  go test $(go list ./... | grep -v /e2e) -count=1

# Rust
cd rust
cargo test --test integration

# Python (73 packages)
cd python
for d in packages/*/; do
  timeout 900 uv run --frozen pytest "$d" \
    -p no:cacheprovider --no-header --no-cov -rf --tb=line
done
```

`--no-cov` is deliberate for the baseline: it gives a stable pass/fail signal.
Coverage is a separate job; the coverage configuration is fixed in `fcefa534`
(`jumpstarter-kubernetes` and `jumpstarter-mcp` pass with `--cov`, and the core
no longer raises `DataError`).

## Expected clean

| Suite | Expected |
| --- | --- |
| Controller `go test` | `rc=0`, all packages `ok` |
| Rust `jumpstarter-exec` integration | 24 passed |
| `make build` (controller and repository root) | `rc=0` (image `make` shim) |
| Python | **60 of 73 packages clean** |
| No `Failed to bind to address …` | |
| No coverage `DataError` / `INTERNALERROR` | |
| No `make: … Operation not permitted` | |

Notable packages that are clean in this baseline (previously failing):
`jumpstarter-cli-admin` (85 passed), `jumpstarter-driver-flashers` (78),
`jumpstarter-kubernetes` (328), `jumpstarter-mcp` (52), and
`jumpstarter-driver-androidemulator` (29).

## Expected failures

13 packages fail. These are the current expected set; changes within a package
beyond the listed tests/reasons are drift.

| Package | Result | Category | Why |
| --- | --- | --- | --- |
| `jumpstarter` (core) | 40 failed, 1 error / 1381 passed, 7 skipped | runtime + open | gRPC IPv4-mapped loopback client, `killpg`, gRPC leak checks; 3 pydantic metadata failures |
| `jumpstarter-driver-adb` | 1 failed / 160 passed | runtime | `os.killpg` → `EPERM` |
| `jumpstarter-driver-appium` | 5 failed / 50 passed | runtime | `os.killpg` → `EPERM` (local + driver teardown); 1 regex assertion |
| `jumpstarter-driver-dut-network` | 1 collection error | host-only (design) | `sudo` absent in the sandbox |
| `jumpstarter-driver-iosdevice` | 5 failed, 2 errors / 474 passed | host-only + runtime | iOS/Device Hub/Appium hardware; 2 `killpg` `EPERM` |
| `jumpstarter-driver-iossimulator` | 1 failed / 87 passed | host-only + runtime | simulator lease; `killpg` `EPERM` on `off` |
| `jumpstarter-driver-mitmproxy` | 23 errors / 126 passed | host-only | demo tests need `JUMPSTARTER_HOST` (live lease) |
| `jumpstarter-driver-qemu` | 3 failed / 96 passed | host-only + open | QEMU/KVM; 2 `AttributeError: ssh` test/product, 1 presigned HTTP flash |
| `jumpstarter-driver-shell` | 4 failed / 26 passed | runtime | `killpg`/process-group `EPERM` |
| `jumpstarter-driver-snmp` | 10 failed / 9 passed | runtime | UDP `sendto` → `EDESTADDRREQ`; SNMP timeouts |
| `jumpstarter-driver-tftp` | 32 failed, 1 error / 28 passed | runtime | UDP `sendto`/`sendmsg` → `EDESTADDRREQ`; timeouts |
| `jumpstarter-driver-uboot` | 2 failed / 13 passed, 2 skipped | host-only | `qemu-system-aarch64` absent |
| `jumpstarter-driver-zephyr` | 4 failed / 63 passed | runtime | `killpg`/process-group `EPERM` |

All other 60 packages are expected to pass under the snapshot above.

### Core package (`jumpstarter`) breakdown

40 failures across 8 files:

| File | Count | Category |
| --- | --- | --- |
| `exporter/session_test.py` | 14 | mapped loopback (server/client) + 3 pydantic `ResourceMetadata` |
| `client/lease_test.py` | 6 | mapped loopback / dial timeouts |
| `grpc_environment_test.py` | 5 | mapped loopback in the fresh-process children |
| `streams/common_test.py` | 4 | mapped loopback |
| `client/status_monitor_test.py` | 4 | mapped loopback / unsupported-RPC consistency |
| `common/process_test.py` | 3 | `killpg`/process groups |
| `grpc_operations_test.py` | 2 | gRPC operation leak checks |
| `client/core_test.py` | 2 | mapped loopback / stream teardown |

Plus 1 teardown error from the gRPC leak-check tests. The core's 16 bind
failures were removed by binding test servers to `0.0.0.0`; the remaining
failures are the **client** half of the mapped-address gap
(`connect(::ffff:127.0.0.1)` → `EACCES`), not a bind failure.

<details>
<summary>Exact core failure names</summary>

```
client/core_test.py::test_stream_async_left_before_the_exporter_replies_ends_the_exporters_side[plain]
client/core_test.py::test_stream_async_left_before_the_exporter_replies_ends_the_exporters_side[intercepted]
client/lease_test.py::TestDialWithRetry::test_dial_deadline_allows_controller_readiness_wait
client/lease_test.py::TestDialWithRetry::test_hung_dial_is_retried_after_grpc_deadline
client/lease_test.py::TestDialWithRetry::test_hung_dial_is_bounded_by_remaining_budget
client/lease_test.py::TestDialWithRetry::test_caller_cancellation_is_not_retried
client/lease_test.py::TestReleaseOnExit::test_unresponsive_controller_times_out_the_release_not_the_caller
client/lease_test.py::TestReleaseOnExit::test_unresponsive_delete_times_out_the_release_not_the_caller
client/status_monitor_test.py::TestStatusMonitorWaiterConsistency::test_unsupported_rpc_agrees_for_pending_and_later_waiters[LEASE_READY-single]
client/status_monitor_test.py::TestStatusMonitorWaiterConsistency::test_unsupported_rpc_agrees_for_pending_and_later_waiters[LEASE_READY-multiple]
client/status_monitor_test.py::TestStatusMonitorWaiterConsistency::test_unsupported_rpc_agrees_for_pending_and_later_waiters[AVAILABLE-single]
client/status_monitor_test.py::TestStatusMonitorWaiterConsistency::test_unsupported_rpc_agrees_for_pending_and_later_waiters[AVAILABLE-multiple]
common/process_test.py::test_stopping_a_new_process_group_kills_grandchildren
common/process_test.py::test_stopping_a_new_process_group_kills_grandchildren_that_outlive_the_leader
common/process_test.py::test_stopping_a_group_left_with_only_an_unreaped_member
exporter/session_test.py::test_log_stream_delivers_records_logged_before_it_opened
exporter/session_test.py::test_serve_tcp_async_insecure
exporter/session_test.py::test_serve_tcp_passphrase_correct
exporter/session_test.py::test_serve_tcp_passphrase_rejected
exporter/session_test.py::test_serve_tcp_passphrase_missing
exporter/session_test.py::test_serve_tcp_passphrase_rejected_logs_warning
exporter/session_test.py::test_serve_tcp_passphrase_missing_logs_warning
exporter/session_test.py::test_serve_tcp_passphrase_correct_no_warning_log
exporter/session_test.py::test_log_stream_returns_enriched_fields
exporter/session_test.py::test_log_stream_without_enriched_fields
exporter/session_test.py::test_log_stream_gives_every_reader_every_record
exporter/session_test.py::test_resource_upload_clean_eof_ends_driver_read
exporter/session_test.py::test_resource_upload_transport_failure_fails_driver_read[router_transport_lost]
exporter/session_test.py::test_resource_upload_transport_failure_fails_driver_read[client_call_cancelled]
grpc_environment_test.py::test_grpc_uses_configured_default_or_explicit_override[None-None]
grpc_environment_test.py::test_grpc_uses_configured_default_or_explicit_override[0-0]
grpc_environment_test.py::test_grpc_uses_configured_default_or_explicit_override[1-1]
grpc_environment_test.py::test_grpc_works_in_fresh_exporter_children_and_after_restart[jumpstarter-first]
grpc_environment_test.py::test_grpc_works_in_fresh_exporter_children_and_after_restart[grpc-first]
grpc_operations_test.py::test_a_call_counts_as_unfinished_until_it_completes
grpc_operations_test.py::test_a_server_that_never_started_leaves_nothing_unfinished
streams/common_test.py::test_router_failure_closes_nested_socket_and_allows_new_stream[False-None]
streams/common_test.py::test_router_failure_closes_nested_socket_and_allows_new_stream[False-test]
streams/common_test.py::test_router_failure_closes_nested_socket_and_allows_new_stream[True-None]
streams/common_test.py::test_router_failure_closes_nested_socket_and_allows_new_stream[True-test]
```

</details>

### Exact failures for the smaller packages

<details>
<summary>adb, appium, shell, zephyr, uboot, qemu, iOS</summary>

```
adb: test_appium_stops_when_the_device_leaves
appium:
  test_stop_starts_a_fresh_server
  test_appium_stops_when_its_device_changes[another device]
  test_appium_stops_when_its_device_changes[device gone]
  test_local_appium_serves_on_loopback_and_stops
  test_readiness_probe_ignores_proxy_settings
shell:
  test_timeout_applies_after_the_script_closes_its_output[outlives-timeout]
  test_cli_returns_the_method_return_code_as_an_int
  test_abandoning_the_output_kills_the_process_group
  test_a_timeout_kills_the_process_group
zephyr:
  test_flash_timeout_stops_the_command[echo started; sleep 30]
  test_flash_timeout_stops_the_command[echo started; exec >/dev/null 2>&1; sleep 30]
  test_interrupted_flash_kills_the_flash_command
  test_interrupted_flash_kills_children_that_outlive_the_command
uboot:
  test_driver_uboot_console
  test_attach_console_finds_uboot_idle_at_its_prompt
qemu:
  test_shell_disables_agent_when_password_is_set
  test_shell_keeps_key_auth_when_password_is_empty
  test_driver_qemu
iosdevice:
  test_sessions_attach_to_running_wda_through_usbmux
  test_devicehub_appium_yields_a_local_appium_target
  test_devicehub_appium_sessions_install_uploads_like_the_exporter
  test_cli_devicehub_runs_a_command_with_the_target
  test_cli_devicehub_prints_the_appium_endpoint
iossimulator:
  test_client_sessions_reach_the_lease_simulator
```

</details>

<details>
<summary>snmp and tftp</summary>

```
snmp (all driver_protocol_test.py):
  test_on_sends_set_varbind_with_one
  test_off_sends_set_varbind_with_zero
  test_custom_oid_and_plug_sent_on_wire
  test_auth_no_priv[MD5-usm_auth0]
  test_auth_no_priv[SHA-usm_auth1]
  test_auth_priv[DES-usm_priv0]
  test_auth_priv[AES-usm_priv1]
  test_agent_error_status_propagates
  test_unresolvable_host_raises
  test_client_on_off_via_serve

tftp:
  driver_test.py: 4 lifecycle tests (start/serve/stop/failure restart)
  server_test.py: 28 transfer/option/retry/path-traversal/IPv6 tests
```

</details>

## Why these are expected here

### Runtime gaps (OpenShell sandbox; upstream)

- **IPv4-mapped loopback bind and connect** (`::ffff:127.0.0.1`): test servers
  now bind `0.0.0.0`, so there are no bind failures, but gRPC clients still
  connect via the mapped address and get `EACCES`. `[::1]` pairs work.
  Issue 4 in the
  [OpenShell issue drafts](../openspec/changes/two-sandbox-ssh-link/findings/openshell-issues.md).
- **`setsid` / `killpg`** for the sandbox's own process group → `EPERM`:
  adb, appium, shell, zephyr, the core process tests, and the iOS teardown.
  Upstream issue 2.
- **UDP `sendto`/`sendmsg` with a destination** → `EDESTADDRREQ`: tftp and snmp
  (42 failures). The policy schema has no UDP; loopback is also affected.
  Upstream issue 3.
- **Device/PTY allowlist**: `/dev/zero` and `/dev/random` are denied and
  `/dev/pts` is empty. The Rust tests use `/dev/urandom`; PTY tests are skipped.
  Issues 6 and 7. (`make` uses the image shim; issue 1.)

### Host-only (not defects in the sandbox)

- iOS device / Device Hub / Appium tests need Apple hardware or a Device Hub.
- QEMU/KVM tests need `/dev/kvm`, `qemu-system-*`, and the OVMF assets.
- mitmproxy demo tests need a live `JUMPSTARTER_HOST` lease.
- U-Boot console tests need `qemu-system-aarch64`.
- `dut-network` needs `sudo`/network configuration; the sandbox has no
  capabilities by design (the collection guard should also catch a missing
  `sudo`).

### Open product/test issues (not explained by the sandbox)

- 3 `pydantic ResourceMetadata` validations in `exporter/session_test.py`
  (they coincide with the mapped-connect failures but are a distinct
  validation error).
- 2 `AttributeError: ssh` in the QEMU shell tests.
- 1 regex assertion in the Appium driver tests and one `DID NOT RAISE` in the
  iOS Appium test.
- The gRPC operation-leak checks (2 failures + 1 teardown error) may be a
  consequence of the mapped-connect shutdown behaviour; treat as open until the
  runtime fix is available.

### OKD single-node

No failure is attributed to single-node scheduling. The controller runs
envtest locally; the sandbox and gateway tests are node-local; no suite
exercises multi-node drain, rescheduling or HA. The relay/gateway are
single-replica by configuration. Multi-node-only behaviour is out of scope for
this baseline.

## Drift signals

A run is **outside** the baseline if any of these happen:

- Controller `go test` or Rust integration fails.
- `make build` fails (especially `make: … Operation not permitted`).
- A package in the clean set fails.
- A failing package adds a failure that is not in the lists above, or a
  different reason appears for a listed test.
- `Failed to bind to address 127.0.0.1:0` reappears (the test bind workaround
  regressed).
- `coverage.exceptions.DataError` / pytest `INTERNALERROR` reappears.
- `cli-admin`, `flashers` or the U-Boot download fails on egress (the dev-only
  `test_fetches` policy is missing or the sandbox was recreated without it).
- The sandbox image, source commit, policy hash or OpenShell version differs
  from the snapshot; re-baseline before comparing.

## Change log

| Date | Change |
| --- | --- |
| 2026-12-08 | Baseline v1. Image `warm-2328` (`sha256:55baaa…`), source `87c7ff4d`, policy hash `af3718…`, dev egress active. 60/73 Python packages clean; 13 expected-failing. |
