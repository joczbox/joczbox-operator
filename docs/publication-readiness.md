# Publication readiness: binding scrub

`joczbox-operator` carries no credentials, tokens or private keys in any
tracked file or in git history (audited 2026-12-09 over all refs: zero secret
patterns in diffs, no `/home/<user>` paths from personal machines, RFC1918
references limited to the documented example lab hosts and an example doc that
is gone at HEAD).

Tracked documentation previously carried **binding values** for the private
OKD installation: the OpenShell gateway base domain, the gateway namespace's
generated name, the wildcard app router domain, a cluster-derived
leader-election ID in `cmd/main.go`, and the live `proof-ws` workspace name
used for two-installation exposure testing. These are not credentials — no DNS
control, no secrets — but they enumeration the private exposure layout.

As of `dev/go-public-sanitization` (plan 0008):

- Example domains are RFC2606 (`*.gw.example.com`, `*.apps.example.com`);
  the internal registry route is required configuration
  (`REGISTRY_ROUTE`, fail-fast) rather than a tracked default.
- `cmd/main.go`'s leader-election ID is `joczbox.kieley.io` (the public
  project domain), not a cluster-derived value.
- The live two-installation transcript (quickstart results, verification
  logs) lives in the private annex at the org root
  (`.opencode/private-specs/007-exposure-web-access/`, never committed); the
  public spec/quickstart/research carry placeholders instead.
- `docs/cross-namespace-access.md`, `config/install/README.md`, the release
  manifests, hack scripts, and SpecKit/OpenSpec findings were sanitized to the
  same placeholder set.

Remaining known identifiers by decision: the project domain `joczbox.kieley.io`
(public API group), `/home/dev` and `/home/me` example paths, and the
`joczbox-*` namespace names. `joczbox-image` contains no cluster bindings at
HEAD.
