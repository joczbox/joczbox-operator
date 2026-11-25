#!/usr/bin/env bash
# controller-gen only ever emits a ClusterRole. S0 runs in exactly one
# namespace, so the generated manager role is rewritten to a Role after
# generation.
#
# The script fails rather than silently degrading when a generated rule needs
# cluster scope: a Role cannot grant those verbs, so the operator would start
# and then fail every read it depends on.
#
# Usage: hack/namespaced-rbac.sh
set -euo pipefail

root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
cd "$root"

role_file=config/rbac/role.yaml
if [ ! -f "$role_file" ]; then
  echo "namespaced-rbac: $role_file is missing; run make manifests" >&2
  exit 1
fi

# Cluster-scoped resources and non-resource URLs cannot be granted by a Role.
if grep -nE '^\s+-\s+(namespaces|nodes|persistentvolumes|customresourcedefinitions|clusterroles|clusterrolebindings|tokenreviews|subjectaccessreviews|storageclasses|nonResourceURLs)$|^\s+- /metrics$' "$role_file"; then
  echo "namespaced-rbac: the generated role grants cluster-scoped access; the namespaced deployment model cannot honour it" >&2
  exit 1
fi

if grep -q '^kind: ClusterRole$' "$role_file"; then
  sed -i 's/^kind: ClusterRole$/kind: Role/' "$role_file"
  echo "namespaced-rbac: rewrote $role_file to kind: Role"
else
  echo "namespaced-rbac: $role_file is already namespaced"
fi
