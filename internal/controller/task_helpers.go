package controller

import (
	"time"

	joczboxv1alpha1 "github.com/joczbox/joczbox-operator/api/v1alpha1"
)

const (
	// taskDefaultTimeoutSeconds bounds a run when the task does not set one.
	taskDefaultTimeoutSeconds int32 = 1800
	// taskDeadlineSlack gives the supervisor time to report after its own
	// timeout fires before the operator declares the attempt dead.
	taskDeadlineSlack = 2 * time.Minute
)

// effectiveMode returns the declared mode, defaulting to interactive.
func effectiveMode(workspace *joczboxv1alpha1.Workspace) joczboxv1alpha1.WorkspaceMode {
	if workspace.Spec.Mode == "" {
		return joczboxv1alpha1.WorkspaceModeInteractive
	}
	return workspace.Spec.Mode
}

// effectiveTaskTimeout is the declared budget, defaulted.
func effectiveTaskTimeout(task joczboxv1alpha1.TaskSpec) time.Duration {
	seconds := task.TimeoutSeconds
	if seconds <= 0 {
		seconds = taskDefaultTimeoutSeconds
	}
	return time.Duration(seconds) * time.Second
}

// taskDeadline is when the current attempt is considered timed out. The operator
// owns this so a wedged or unreachable sandbox cannot postpone it.
func taskDeadline(status *joczboxv1alpha1.TaskStatus, task joczboxv1alpha1.TaskSpec) time.Time {
	if status == nil || status.StartedAt == nil {
		return time.Time{}
	}
	return status.StartedAt.Add(effectiveTaskTimeout(task) + taskDeadlineSlack)
}

// taskTimedOut reports whether the attempt is past its deadline.
func taskTimedOut(status *joczboxv1alpha1.TaskStatus, task joczboxv1alpha1.TaskSpec, now time.Time) bool {
	deadline := taskDeadline(status, task)
	return !deadline.IsZero() && now.After(deadline)
}
