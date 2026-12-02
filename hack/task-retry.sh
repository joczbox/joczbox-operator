#!/usr/bin/env bash
# Request the next attempt of a failed task workspace and wait for it to start.
#
# The annotation is input-only: the operator records the token it acted on in
# status.task.retryToken, so repeating the same token is a no-op. This script
# uses a fresh token each time unless one is given.
#
# Usage: hack/task-retry.sh <workspace> [token]
#   JOCZBOX_NAMESPACE  namespace of the Workspace (default: joczbox)
set -uo pipefail

workspace=${1:?usage: task-retry.sh <workspace> [token]}
token=${2:-$(date +%s)}
namespace=${JOCZBOX_NAMESPACE:-joczbox}
before=$(oc get jbws -n "$namespace" "$workspace" -o jsonpath='{.status.task.attempt}')

oc annotate jbws -n "$namespace" "$workspace" "joczbox.kieley.io/task-retry=$token" --overwrite >/dev/null

for _ in $(seq 1 60); do
  read -r attempt phase reason < <(oc get jbws -n "$namespace" "$workspace" \
    -o jsonpath='{.status.task.attempt} {.status.task.phase} {.status.task.reason}')
  if [ "$attempt" != "$before" ] || [ "$reason" = "RetryRefused" ]; then
    echo "attempt=$attempt phase=$phase reason=$reason"
    exit 0
  fi
  sleep 5
done

echo "timed out waiting for a new attempt (attempt=$attempt phase=$phase reason=$reason)" >&2
exit 1
