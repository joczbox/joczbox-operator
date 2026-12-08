# OpenShell issue drafts — sandbox runtime and gateway

Local drafts for manual filing. Nothing here has been submitted.

Environment for every repro:

- Gateway: `openshell-gateway` chart `openshell-0.1.11-rhaiv.0+hs`,
  app `v0.1.11-rhaiv.0`, on OKD (`gw-openshell-d9137def5cbe1181.gw.okd.kieley.io`).
- Sandbox runtime: `quay.io/opendatahub/odh-openshell-sandbox:v0.1.11-rhaiv.0`.
- Supervisor: `quay.io/opendatahub/odh-openshell-supervisor:v0.1.11-rhaiv.0`.
- Gateway image: `quay.io/opendatahub/odh-openshell-gateway:v0.1.11-rhaiv.0`.
- Sandbox: Debian bookworm devcontainer, uid/gid `1001080000`, Kubernetes
  driver, `workspace_mode=managed`, policy v3 applied.
- Date: 2026-12-07.

Filing targets:

- `ai-openshell/openshell` — sandbox runtime, supervisor, gateway.
- `opendatahub-io/openshell` — cross-link the midstream `v0.1.11-rhaiv.0`
  build if the fix lands there first.

| # | Area | Severity | Title |
| --- | --- | --- | --- |
| 1 | sandbox runtime | high | No-op `setuid`/`setgid` denied, breaking `posix_spawn` with `POSIX_SPAWN_RESETIDS` (GNU make) |
| 2 | sandbox runtime | high | `setsid`/`killpg` denied for the sandbox's own process group |
| 3 | sandbox runtime | high | UDP `sendto`/`sendmsg` with a destination returns `EDESTADDRREQ` |
| 4 | sandbox runtime | high | IPv4-mapped loopback bind **and connect** (`::ffff:127.0.0.1`) denied |
| 5 | gateway | medium | `h2 protocol error … INTERNAL_ERROR` resets create/exec streams |
| 6 | sandbox runtime | medium (known) | `/dev/zero`/`/dev/random` denied by the device allowlist |
| 7 | sandbox runtime | medium (known) | `/dev/pts` is empty; `pty.openpty()` fails with `ENXIO` |

---

## 1. No-op `setuid`/`setgid` denied, breaking `posix_spawn(POSIX_SPAWN_RESETIDS)` and GNU make

**Summary.** Inside the sandbox, `setuid(getuid())` and `setgid(getgid())`
return `EPERM` even though the ids do not change. Every `posix_spawn` call with
`POSIX_SPAWN_RESETIDS` therefore fails, which breaks GNU make: every recipe
dies with `make: <program>: Operation not permitted`.

**Observed.**

```sh
$ python3 - <<'PY'
import os
print("uid", os.getuid(), "euid", os.geteuid(), "gid", os.getgid(), "egid", os.getegid())
for name, fn in (("setuid", lambda: os.setuid(os.getuid())),
                 ("setgid", lambda: os.setgid(os.getgid()))):
    try:
        fn(); print(name, "ok")
    except OSError as e:
        print(name, e)
PY
uid 1001080000 euid 1001080000 gid 1001080000 egid 1001080000
setuid [Errno 1] Operation not permitted
setgid [Errno 1] Operation not permitted
```

```sh
$ printf 'all:\n\techo hi\n' > Makefile
$ make
echo hi
make: echo: Operation not permitted
make: *** [Makefile:2: all] Error 127
```

Instrumenting `posix_spawn` shows the attributes GNU make sets:

```
flags=0x49  # POSIX_SPAWN_RESETIDS | POSIX_SPAWN_SETSIGMASK | POSIX_SPAWN_USEVFORK
make: /bin/sh: Operation not permitted
```

`posix_spawn` from a plain C program without `RESETIDS`, and plain
`fork`/`vfork` + `exec`, work. An `LD_PRELOAD` shim that clears only
`POSIX_SPAWN_RESETIDS` makes every recipe succeed.

**Expected.** A no-op id reset (to the current uid/gid) succeeds, or the
runtime ignores `POSIX_SPAWN_RESETIDS` when `uid == euid && gid == egid`.
POSIX/Linux return success for `setuid(getuid())` in this case.

**Actual.** `EPERM`; `posix_spawn` propagates it; GNU make cannot run recipes.
This blocks `make build`, `make test`, and any tool that spawns with
`RESETIDS`.

**Impact.** The jumpstarter devcontainer is unusable for `make`-driven builds
without a shim. Other tools that use `posix_spawn` with `RESETIDS` will fail
the same way.

**Suggested fix.** Permit `setuid`/`setgid` to the current uid/gid (and the
corresponding `setresuid`/`setresgid` forms) in the sandbox seccomp/syscall
filter. Keep denying a real privilege change. Add a regression test that runs a
trivial `make` recipe and a `posix_spawn(RESETIDS)` C probe.

**Workaround.** The jumpstarter OpenShell image carries
`/usr/local/lib/openshell-noresetids.so` and a `/usr/local/bin/make` wrapper; see
`.devcontainer/openshell/Containerfile` and `openshell-noresetids.c` in
jumpstarter-dev/jumpstarter.

**Evidence.** Sandbox name `jumpstarter-dev`; policy v3; image digest
`jumpstarter-devcontainer:warm-1504`; reproduced 2026-12-07 19:56Z.

---

## 2. `setsid`/`killpg` denied for the sandbox's own process group

**Summary.** The sandbox denies session creation and signals to the process's
own process group with `EPERM`.

**Observed.**

```sh
$ python3 - <<'PY'
import os
try:
    print("setsid", os.setsid())
except OSError as e:
    print("setsid", e)
try:
    os.killpg(os.getpgrp(), 0)
    print("killpg ok")
except OSError as e:
    print("killpg", e)
PY
setsid [Errno 1] Operation not permitted
killpg [Errno 1] Operation not permitted
```

`setpgid(0, 0)` succeeds.

**Expected.** A process in the sandbox can create its own session, and can send
signal 0 / `SIGTERM` to its own process group.

**Actual.** `setsid()` and `killpg()` return `EPERM`. Drivers that start a
child and tear it down with `os.killpg(child.pid, SIGTERM)` cannot clean up
process groups; the jumpstarter `shell`, `zephyr`, `adb` and `appium` suites
fail, and real exporter cleanup is degraded.

**Suggested fix.** Allow `setsid` for the sandbox uid and `kill`/`tgkill` with a
negative pid when the target process group belongs to the same uid; do not
allow signals to other uids/groups. Add a runtime test for `os.killpg` and
session creation.

**Workaround.** None safe. Tests that depend on process-group cleanup are
filtered in the sandbox; the product cannot use process groups there.

**Evidence.** Sandbox `jumpstarter-dev`, 2026-12-07; 13 Python test failures
across adb/appium/shell/zephyr plus 3 in the core `common/process_test.py`.

---

## 3. UDP `sendto`/`sendmsg` with a destination returns `EDESTADDRREQ`

**Summary.** Unconnected UDP sends fail inside the sandbox with
`OSError: [Errno 89] Destination address required`, as if the destination
sockaddr were dropped and the call became `send()` on an unconnected socket.
`connect()` + `send()` works.

**Observed.**

```sh
$ python3 - <<'PY'
import socket
s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
s.bind(("127.0.0.1", 0))
port = s.getsockname()[1]
for how in ("sendto", "sendmsg"):
    try:
        if how == "sendto":
            s.sendto(b"x", ("127.0.0.1", port))
        else:
            s.sendmsg([b"x"], [], 0, ("127.0.0.1", port))
        print(how, "ok")
    except OSError as e:
        print(how, e)
s.connect(("127.0.0.1", port)); s.send(b"x"); print("connect+send ok")
PY
sendto [Errno 89] Destination address required
sendmsg [Errno 89] Destination address required
connect+send ok
```

- Reproduced for `127.0.0.1`, `127.0.0.2`, and IPv6 `::1`.
- `recvfrom` on the bound socket works; replying with `sendto` from the server
  fails with `EACCES`.
- The sandbox policy schema has no UDP (`unknown protocol 'udp'`; expected
  `tcp`, `rest`, `websocket`, `graphql`, `sql`, `json-rpc`, `mcp`), and this is
  loopback, so it should not need an egress rule at all.

**Expected.** `sendto`/`sendmsg` deliver to the supplied destination (loopback
included).

**Actual.** `EDESTADDRREQ` from the socket layer; the destination is lost.

**Impact.** Every unconnected UDP path is broken: TFTP (32 failures) and SNMP
(10 failures) in the jumpstarter suite, plus any exporter that replies to a UDP
peer. TCP, DNS (connected UDP), and TCP-loopback are fine.

**Suggested fix.** Preserve the destination sockaddr in the sendto/sendmsg
interception; if the network-policy layer rewrites sends, do not turn
`sendto(fd, buf, len, flags, addr)` into `send(fd, buf, len, flags)`. Exempt
loopback from the interception, or add UDP endpoints to the policy model.
Add a loopback UDP echo regression test.

**Workaround.** Run tftp/snmp tests on the host; connected UDP works.

**Evidence.** Sandbox `jumpstarter-dev`, 2026-12-07; minimal C/Python probe
above, no policy entries involved.

---

## 4. IPv4-mapped loopback bind and connect (`::ffff:127.0.0.1`) denied

**Summary.** gRPC opens dual-stack sockets, so both the server bind and the
client connect use the IPv4-mapped IPv6 address `::ffff:127.0.0.1`. The sandbox
denies both with `EACCES`. A plain `AF_INET` `connect()` to `127.0.0.1` and an
`[::1]` gRPC pair work, so the problem is specifically the mapped form.

**Observed.**

```sh
$ GRPC_VERBOSITY=debug python3 - <<'PY'
import grpc
s = grpc.server(grpc.ThreadPoolExecutor())
print(s.add_insecure_port("127.0.0.1:0"))
PY
D … Error in bind for address '[::ffff:127.0.0.1]:0': Permission denied
0
```

The Python test suite reports `RuntimeError: Failed to bind to address
127.0.0.1:0`; `0.0.0.0:0`, `[::1]:0`, and `[::]:0` bind successfully.
`GRPC_IPV6_INIT=0` does not change it.

A client connection to the bound server fails too. Instrumenting `connect()`
with an `LD_PRELOAD` tracer shows gRPC using the mapped address even with an
explicit `ipv4:` target:

```
[connect] fd=13 ::ffff:127.0.0.1:39907 -> -1 errno=13 Permission denied
DETAILS: failed to connect to all addresses; last error: FAILED_PRECONDITION:
  ipv4:127.0.0.1:38757: connect failed: addr: ipv4:127.0.0.1:38757
  error: Permission denied
```

The same probe with a plain `AF_INET` socket succeeds, and gRPC works when both
ends use `[::1]`:

| Server bind | Client target | Result |
| --- | --- | --- |
| `0.0.0.0:0` | `127.0.0.1:port` | `UNAVAILABLE … Permission denied` |
| `0.0.0.0:0` | `ipv4:127.0.0.1:port` | `UNAVAILABLE … Permission denied` |
| `[::]:0` | `[::1]:port` | ok |
| `[::1]:0` | `[::1]:port` | ok |

**Expected.** A loopback bind/connect succeeds, including the IPv4-mapped form,
or the runtime makes it fail closed with a clear policy error rather than
`EACCES` on an otherwise allowed loopback address.

**Actual.** `EACCES` on `bind`/`connect` to `::ffff:127.0.0.1`.

**Impact.** Any dual-stack application using IPv4 loopback fails. Changing test
gRPC server binds to `0.0.0.0` removes the 16 bind failures, but clients still
fail; the jumpstarter core suite then reports timeouts and `UNAVAILABLE`
because `MockController`/server endpoints use `127.0.0.1`. A test-wide switch
to `[::1]` works but is not desirable as a permanent workaround.

**Suggested fix.** Allow loopback binds **and connects** in the mapped IPv6
form (or make gRPC prefer a pure `AF_INET` socket for IPv4 literals).
Regression tests: bind `::ffff:127.0.0.1:0` and connect to it with a dual-stack
gRPC client.

**Workaround.** Bind `0.0.0.0`/`[::]` in tests (committed in jumpstarter
`fcefa534`); IPv6 `[::1]` pairs work but are not applied test-wide. Prefer the
runtime fix.

**Evidence.** `grpc` Python 1.83.0; sandbox `jumpstarter-dev`; 2026-12-07/08;
tracer and bind matrix above.

---

## 5. Gateway `h2 protocol error … INTERNAL_ERROR` resets create/exec streams

**Summary.** The gateway intermittently resets HTTP/2 streams with
`INTERNAL_ERROR`, surfacing in the CLI as:

```
Error: × code: 'Internal error', message: "h2 protocol error: error reading a body
  │ from connection", source: hyper::Error(Body, Error { kind:
  │ Reset(StreamId(3), INTERNAL_ERROR, Remote) })
```

**Observed.**

- During `openshell sandbox create` for a large (PREWARM) image, after
  provisioning had started (`[0.0s] Requesting compute...`); a retry succeeded.
- During long `openshell sandbox exec` streams (shell scripts printing every
  2 s); two runs lost the stream after ~10–12 s and their remaining output.
- Gateway logs around the events show normal request rows plus
  `PushSandboxLogs` with grpc status 13/5/16; no panic was captured.

**Expected.** The gateway keeps the stream open for the duration of the
create/exec RPC, or returns a typed, retryable error.

**Actual.** The peer sends `RST_STREAM(INTERNAL_ERROR)`; the client loses the
response body and any streamed output.

**Impact.** Long provisioning and long exec sessions are unreliable; scripts
must be detached and polled, and client retries are required.

**Suggested fix.** Gateway should not reset the stream on internal errors;
include the request id and the underlying cause in the error. Add a regression
test for a create that takes >60 s and an exec that streams for >30 s.

**Workaround.** Retry the create; run long work detached (`setsid`) and poll;
prefer SSH for long-lived commands.

**Evidence.** Gateway `v0.1.11-rhaiv.0`, 2026-12-07 ~18:39Z and ~19:11–19:20Z;
sandbox `jumpstarter-dev`.

---

## 6. `/dev/zero` and `/dev/random` denied by the device allowlist (known)

**Summary.** The sandbox device allowlist denies `/dev/zero` and `/dev/random`
with `EACCES`; `/dev/urandom` and `/dev/null` work. Adding `/dev/zero` to the
policy `filesystem_policy.read_only` and hot-loading it does not change the
result, so the limit is in the runtime's device allowlist, not the policy file.

**Observed.**

```sh
head -c 16 /dev/zero        # Permission denied
head -c 16 /dev/random      # Permission denied
head -c 16 /dev/urandom     # ok
```

**Impact.** Tests and tools that use `/dev/zero` as a data source fail (the
jumpstarter Rust large-output tests were the original report; issue
jumpstarter-dev/jumpstarter#1503 tracks the portable generator).

**Suggested fix.** Allow the standard read-only devices (`/dev/zero`,
`/dev/random`, `/dev/urandom`, `/dev/null`) in the sandbox device policy, or
document the supported allowlist and how to extend it.

**Workaround.** Use `/dev/urandom` (jumpstarter `e4cbac9a`).

---

## 7. `/dev/pts` is empty; `pty.openpty()` fails with `ENXIO` (known)

**Summary.** The workload has no usable devpts mount. `/dev/ptmx ->
pts/ptmx`, `/dev/pts` is empty, and `pty.openpty()` fails with
`OSError: out of pty devices`; `/proc/sys/kernel/pty/nr=13`, `max=4096`.
Policy v4 adds `/dev/pts`, `/dev/ptmx`, `/dev/tty`, `/dev/shm` to
`read_write` but does not fix it.

**Impact.** Python PTY tests (pyserial/console, streaming, cli shells) fail;
the sandbox runtime's own Zellij/SSH path has ptys, but the workload does not.

**Suggested fix.** Mount a devpts instance in the workload namespace with
sufficient ptys (or bind-mount the host devpts), and add a regression test that
calls `pty.openpty()`.

**Workaround.** Skip PTY tests in the sandbox or run them on the host.
