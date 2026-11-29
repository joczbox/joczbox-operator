# Credentials and image-pull contract

## Secret keys

| Secret (namespace `joczbox`) | Key | Required | Meaning |
|---|---|---|---|
| `spec.secrets.runtime` (default `joczbox-runtime`) | `OPENCODE_SERVER_PASSWORD` | generated if absent | OpenCode server password; stable across recreates |
| `spec.secrets.github` (default `joczbox-gh`) | `GH_TOKEN` | optional | GitHub token for the sandbox |
| `joczbox-pairing-<name>` | `url` | minted on request | one-time pairing link; single use, five-minute TTL |

Values are read at create time and passed as `SandboxSpec.Environment`
(`OPENCODE_SERVER_PASSWORD`, `GH_TOKEN`), never as a Secret reference (the
gateway takes literal environment values).

## Generation

- If the runtime Secret or the key is absent, generate a 32-byte random
  password, base64url-encode it, write the Secret, and use it.
- Generation happens once. Reconciles and recreates reuse the stored value.
- Rotation is an explicit operation (delete the key or change it); the operator
  does not rotate on its own.

## Environment built at create

| Variable | Source |
|---|---|
| `OPENCODE_SERVER_PASSWORD` | runtime Secret (generated once) |
| `GH_TOKEN` | GitHub Secret, when referenced and present |
| `OPENCODE_PAIR_URL` | `https://example-workspace--sandbox-1--svc.<baseDomain>/` |
| `OPENCODE_WEB_ORIGIN` | `https://example-workspace--sandbox-1--web.<baseDomain>` (CORS only; the web client is not exposed) |
| `OPENCODE_PROJECT_DIR` | optional; from spec if added later |

## Image pull

The sandbox service account lives in the workspace namespace
(`<gateway-ns>-example-workspace`). The operator ensures:

```yaml
kind: RoleBinding
metadata:
  name: example-workspace-image-puller
  namespace: <image namespace>       # joczbox
roleRef:
  kind: ClusterRole
  name: system:image-puller
subjects:
  - kind: ServiceAccount
    name: openshell-gateway-sandbox
    namespace: <gateway-ns>-example-workspace
```

The workspace namespace is derived from the gateway record and the OpenShell
workspace (`default`), then verified to exist; failure is a condition naming both
the service account and the namespace, not a hot retry.

## Redaction

- No value is logged, placed in an event, or written to status or fixtures.
- Errors name a key or a Secret, never a value.
- The pairing URL is treated as a credential: Secret only.
- The automated scan (`hack/no-secrets.sh`) covers status, events, logs and
  fixtures.

## Failure modes

| Situation | Behaviour |
|---|---|
| runtime Secret missing | create it with a generated password |
| GitHub Secret missing while referenced | create the sandbox without `GH_TOKEN`, report `CredentialsIncomplete` on `Valid` (non-blocking) |
| Secret read forbidden | transient condition naming the Secret; no create |
| image pull denied | `Deployed=False`, reason `ImagePullDenied`, naming the SA and namespace |
| pairing exec fails | `Exposed` stays as is; the stored link is left untouched; the next request (`joczbox.kieley.io/pair`) retries |

## Pairing link

The service mints links that **work once and expire in five minutes**. The
operator therefore mints on demand rather than on a timer:

- once when the sandbox becomes ready and no link exists;
- again whenever the `Workspace` carries a new
  `joczbox.kieley.io/pair: <nonce>` value.

The Secret records `joczbox.kieley.io/refreshed-at` and
`joczbox.kieley.io/expires-at` (five minutes later) so the validity window is
visible without reading the value. The link is treated as a credential: Secret
only, never status, an event or a log. Inside the sandbox use
`/usr/local/bin/k8s-pair`; a bare `opencode pair` prints the internal
`127.0.0.1:15000` URL and can spawn an ephemeral service.
