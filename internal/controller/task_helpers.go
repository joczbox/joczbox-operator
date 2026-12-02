package controller

import (
	"time"

	joczboxv1alpha1 "github.com/joczbox/joczbox-operator/api/v1alpha1"
)

const (
	// taskDefaultTimeoutSeconds bounds a run when the task does not set one.
	taskDefaultTimeoutSeconds int32 = 1800
	// taskDeadlineSlack gives the supervisor time to report after its own
	// timeout fires. SC-011 requires the timeout to be visible within a minute
	// of the budget elapsing, and the running poll is 15s, so 30s leaves margin
	// without letting a wedged sandbox sit for minutes.
	taskDeadlineSlack = 30 * time.Second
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

// taskPoll is how often a running task is observed. The controller's resync is
// a full minute; a task needs its result sooner and its deadline honoured
// without waiting for an unrelated event.
const taskPoll = 15 * time.Second

// taskElapsed is the wall time of the current attempt, for the metric. It is
// zero when the attempt never started.
func taskElapsed(status *joczboxv1alpha1.TaskStatus) float64 {
	if status == nil || status.StartedAt == nil {
		return 0
	}
	end := time.Now()
	if status.FinishedAt != nil {
		end = status.FinishedAt.Time
	}
	elapsed := end.Sub(status.StartedAt.Time).Seconds()
	if elapsed < 0 {
		return 0
	}
	return elapsed
}

// taskRequeueDelay is how long the controller may sleep before it must look at
// a running task again. Zero means no task is running.
func taskRequeueDelay(workspace *joczboxv1alpha1.Workspace) time.Duration {
	if effectiveMode(workspace) != joczboxv1alpha1.WorkspaceModeTask {
		return 0
	}
	status := workspace.Status.Task
	if status == nil || status.Phase != joczboxv1alpha1.TaskPhaseRunning || status.StartedAt == nil {
		return 0
	}
	remaining := time.Until(taskDeadline(status, workspace.Spec.Task))
	if remaining <= 0 {
		// Overdue: the next pass records TimedOut, so do not wait for the
		// resync to notice.
		return time.Second
	}
	if remaining < taskPoll {
		return remaining
	}
	return taskPoll
}

// taskTimedOut reports whether the attempt is past its deadline.
func taskTimedOut(status *joczboxv1alpha1.TaskStatus, task joczboxv1alpha1.TaskSpec, now time.Time) bool {
	deadline := taskDeadline(status, task)
	return !deadline.IsZero() && now.After(deadline)
}
