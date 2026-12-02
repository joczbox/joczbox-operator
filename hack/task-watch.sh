#!/usr/bin/env bash
# Watch a task workspace to a terminal state, printing one line per change.
#
# This is the live proof harness for spec 004: it turns "watch the CR" into a
# repeatable step for a release candidate, so the end-to-end evidence does not
# depend on a session's scratch directory.
#
# Usage: hack/task-watch.sh <workspace> [max-seconds]
#   JOCZBOX_NAMESPACE  namespace of the Workspace (default: joczbox)
set -uo pipefail

workspace=${1:?usage: task-watch.sh <workspace> [max-seconds]}
limit=${2:-1800}
namespace=${JOCZBOX_NAMESPACE:-joczbox}
start=$(date +%s)
last=""

while :; do
  line=$(oc get jbws -n "$namespace" "$workspace" -o json 2>/dev/null | jq -r '
    [(.status.task.phase // "-"),
     ("attempt=" + ((.status.task.attempt // 0) | tostring)),
     (.status.task.reason // "-"),
     ("seeded=" + ([.status.conditions[]? | select(.type=="Seeded") | .status][0] // "-")),
     ("publish=" + (.status.publish.phase // "-")),
     (.status.publish.prURL // ""),
     ((.status.task.message // "") | .[0:110])] | @tsv')
  if [ -n "$line" ] && [ "$line" != "$last" ]; then
    printf '%s  %s\n' "$(date +%H:%M:%S)" "$line"
    last=$line
  fi
  case "$line" in
    Succeeded* | NoChanges* | Failed* | TimedOut*) break ;;
  esac
  if [ $(( $(date +%s) - start )) -ge "$limit" ]; then
    echo "watch: limit ${limit}s reached" >&2
    exit 1
  fi
  sleep 10
done
