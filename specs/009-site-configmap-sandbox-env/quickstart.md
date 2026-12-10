# Quickstart: site ConfigMap rollout

**Spec**: [spec.md](./spec.md) — **Plan**: [plan.md](./plan.md)

## 1. Create the installation ConfigMap (untracked)

```sh
cp config/samples/joczbox_siteconfigmap.yaml config/site/joczbox-site.yaml
# edit config/site/joczbox-site.yaml: real endpoints and model names
oc apply -f config/site/joczbox-site.yaml
```

## 2. Verify the gate

```sh
oc apply -f - <<'YAML'
apiVersion: joczbox.kieley.io/v1alpha1
kind: Workspace
metadata:
  name: agent-dev
  namespace: joczbox-prod
spec:
  org: github.com/jumpstarter-dev
  inference: remote
  image:
    digest: image-registry.openshift-image-registry.svc:5000/joczbox/joczbox-image@sha256:fd19e8585c45fa3c30d57ddc89ac1a55441465694f90a0919392759bd71eac2c
  devcontainer:
    name: jumpstarter-dev
  exposure:
    mode: service
    port: 15000
    services:
      - { name: svc,    port: 15000 }
      - { name: zellij, port: 8082 }
  policyProfile: joczbox-sandbox-policy
  secrets:
    runtime: joczbox-runtime
YAML
```

Expect `Valid=True`, `Ready=True`, `Exposed=True` without any image rebuild.

## 3. Confirm the gate fails closed

```sh
oc delete cm joczbox-site -n joczbox-prod
oc apply -f <workspace.yaml>
oc get jbws agent-dev -n joczbox-prod -o json |
  jq '[.status.conditions[] | select(.reason=="SiteConfigMissing")]'
# no sandbox created; "Valid=False/SiteConfigMissing" reported
```

## 4. Hosted prompt proof

Pair from your browser, open OpenCode, run a hosted prompt
(`hosted/rits/deepseek-ai/…`). Expect a completed response.

## 5. Restore the installation ConfigMap

```sh
oc apply -f config/site/joczbox-site.yaml
```
