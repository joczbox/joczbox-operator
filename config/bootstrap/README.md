# Provider bootstrap

The two inference providers a workspace may use are created by an administrator,
not by the operator: `openshell provider create` needs the workspace `admin`
role and, for the remote one, the credential value.

| File | Purpose |
|---|---|
| `joczbox-local-llm-profile.yaml` | Local inference profile (lab host, three ports, no credential) |
| `joczbox-remote-rh-enmaas-profile.yaml` | Remote inference profile (hosted endpoint, `ENMAAS_API_KEY`) |

**The committed copies carry placeholder endpoints** (`lab.example.com`,
`remote.example.com`). Provider endpoints must never enter this repository's
history: copy both files to `config/site/` (git-ignored), set the real endpoints
there, and import from that directory.

```sh
# 1. credential, outside the operator's namespace
kubectl create namespace joczbox-bootstrap --dry-run=client -o yaml | kubectl apply -f -
kubectl -n joczbox-bootstrap create secret generic joczbox-enmaas \
  --from-literal=ENMAAS_API_KEY="$ENMAAS_API_KEY" --dry-run=client -o yaml | kubectl apply -f -

# 2. profiles with the real endpoints, then the providers
hack/bootstrap-providers.sh            # reads joczbox-bootstrap/joczbox-enmaas
hack/bootstrap-providers.sh --dry-run  # prints what it would do
```

A provider is created from a profile by name; there is no rename. A second run
imports (or updates) the profiles and refreshes the remote credential, so
rotation is the same command. The operator never reads either profile or the
Secret; it attaches the provider by name and reports what the sandbox carries.
