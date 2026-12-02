package controller

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/log"

	joczboxv1alpha1 "github.com/joczbox/joczbox-operator/api/v1alpha1"
	"github.com/joczbox/joczbox-operator/internal/gateway"
	"github.com/joczbox/joczbox-operator/internal/task"
)

// reconcileTask drives a mode: task workspace: deliver the payload once the seed
// is current, then classify the supervisor's result. It never execs into the
// sandbox and never blocks exposure.
func (r *WorkspaceReconciler) reconcileTask(ctx context.Context, workspace *joczboxv1alpha1.Workspace, sandbox gateway.Sandbox, generation int64) {
	if effectiveMode(workspace) != joczboxv1alpha1.WorkspaceModeTask {
		return
	}
	if !ConditionTrue(workspace.Status.Conditions, joczboxv1alpha1.ConditionSeeded) {
		return
	}

	status := workspace.Status.Task
	if status == nil {
		status = &joczboxv1alpha1.TaskStatus{Phase: joczboxv1alpha1.TaskPhasePending, Attempt: 1}
		workspace.Status.Task = status
	}
	if status.Attempt < 1 {
		status.Attempt = 1
	}

	switch status.Phase {
	case joczboxv1alpha1.TaskPhaseSucceeded, joczboxv1alpha1.TaskPhaseNoChanges,
		joczboxv1alpha1.TaskPhaseFailed, joczboxv1alpha1.TaskPhaseTimedOut:
		// Terminal for this attempt; a retry is a separate trigger. The publish
		// outcome is still reflected here: the publish step short-circuits on a
		// recorded request, so this is where a refusal becomes the task's
		// failure.
		applyTaskPublishOutcome(workspace, generation)
		settleTaskRunning(workspace, generation)
		if status.Phase == joczboxv1alpha1.TaskPhaseSucceeded {
			return
		}
		// A failed or timed-out attempt may be retried in place; a refusal
		// leaves the phase terminal.
		r.maybeRetryTask(workspace, status, generation)
		if status.Phase != joczboxv1alpha1.TaskPhasePending {
			return
		}
	}

	// The runner is an explicit override in tests; in production it is derived
	// from the write adapter, so a read-only deployment refuses task workspaces.
	runner := r.TaskRunner
	if runner == nil {
		if writer := r.writerAdapter(); writer != nil {
			runner = task.GatewayRunner{Files: writer}
		}
	}
	if runner == nil {
		r.failTask(workspace, status, generation, joczboxv1alpha1.ReasonWritesDisabled,
			"the task runner is not configured; enable writes to run tasks")
		return
	}

	payload, err := task.BuildPayload(workspace.Spec.Task.Repo, workspace.Spec.Task.Change,
		status.Attempt, workspace.Spec.Task.TimeoutSeconds)
	if err != nil {
		r.failTask(workspace, status, generation, joczboxv1alpha1.ReasonValidationFailed,
			task.Message(err.Error()))
		return
	}

	switch status.Phase {
	case "", joczboxv1alpha1.TaskPhasePending:
		if err := runner.Launch(ctx, sandbox.Name, payload); err != nil {
			// Infrastructure hiccup: retried on the next reconcile.
			log.FromContext(ctx).Error(err, "deliver task payload", "sandbox", sandbox.Name)
			return
		}
		now := metav1.Now()
		status.Phase = joczboxv1alpha1.TaskPhaseRunning
		status.StartedAt = &now
		status.FinishedAt = nil
		status.PayloadHash = payload.PayloadHash
		status.Reason = string(joczboxv1alpha1.TaskPhaseRunning)
		status.Message = ""
		SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionTaskRunning,
			metav1.ConditionTrue, string(joczboxv1alpha1.TaskPhaseRunning),
			"task payload delivered to the workspace", generation)
	case joczboxv1alpha1.TaskPhaseRunning:
		r.collectTaskResult(ctx, workspace, status, sandbox, runner, generation)
	}
	settleTaskRunning(workspace, generation)
}

// withRetryHint states how to continue manually (FR-012). A failure that has
// attempt budget left can be retried with the annotation; a refused retry
// already says why it cannot.
func withRetryHint(workspace *joczboxv1alpha1.Workspace, status *joczboxv1alpha1.TaskStatus, message string) string {
	if effectiveMode(workspace) != joczboxv1alpha1.WorkspaceModeTask {
		return message
	}
	if status.Attempt >= task.MaxAttempt {
		return message
	}
	return message + "; retry with the joczbox.kieley.io/task-retry annotation"
}

// maybeRetryTask starts a new attempt when a fresh task-retry token asks for
// one. The token is recorded before the attempt increments, so a reconcile that
// sees the same token never restarts it twice. The cap is MaxAttempt: three
// retries after the first run, and the fourth request is refused.
func (r *WorkspaceReconciler) maybeRetryTask(workspace *joczboxv1alpha1.Workspace, status *joczboxv1alpha1.TaskStatus, generation int64) {
	token := strings.TrimSpace(workspace.Annotations[joczboxv1alpha1.AnnotationTaskRetry])
	if token == "" || token == status.RetryToken {
		return
	}
	status.RetryToken = token
	if status.Attempt >= task.MaxAttempt {
		status.Reason = joczboxv1alpha1.ReasonTaskRetryRefused
		status.Message = fmt.Sprintf("retry refused: attempt %d is the last of %d",
			status.Attempt, task.MaxAttempt)
		SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionTaskFailed,
			metav1.ConditionFalse, joczboxv1alpha1.ReasonTaskRetryRefused, status.Message, generation)
		return
	}

	status.Attempt++
	status.Phase = joczboxv1alpha1.TaskPhasePending
	status.Reason = ""
	status.Message = ""
	status.Commit = ""
	status.PayloadHash = ""
	status.StartedAt = nil
	status.FinishedAt = nil
	// The previous publish described a commit the new attempt replaces, so its
	// record must not suppress the publication of the new one.
	workspace.Status.Publish = nil
	SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionTaskRunning,
		metav1.ConditionFalse, "RetryRequested",
		fmt.Sprintf("attempt %d requested", status.Attempt), generation)
}

// settleTaskRunning flips the in-flight condition off once an attempt ends: a
// condition that describes the current state must not stay True beside a
// terminal condition.
func settleTaskRunning(workspace *joczboxv1alpha1.Workspace, generation int64) {
	status := workspace.Status.Task
	if status == nil {
		return
	}
	switch status.Phase {
	case joczboxv1alpha1.TaskPhaseSucceeded, joczboxv1alpha1.TaskPhaseNoChanges,
		joczboxv1alpha1.TaskPhaseFailed, joczboxv1alpha1.TaskPhaseTimedOut:
		reason := firstNonEmpty(status.Reason, string(status.Phase))
		SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionTaskRunning,
			metav1.ConditionFalse, reason, "the attempt is finished", generation)
	}
}

// collectTaskResult reads the supervisor's result and records the outcome.
func (r *WorkspaceReconciler) collectTaskResult(ctx context.Context, workspace *joczboxv1alpha1.Workspace, status *joczboxv1alpha1.TaskStatus, sandbox gateway.Sandbox, runner task.Runner, generation int64) {
	if taskTimedOut(status, workspace.Spec.Task, time.Now()) {
		observeTask("timed-out", taskElapsed(status))
		r.failTask(workspace, status, generation, joczboxv1alpha1.ReasonTaskTimedOut,
			fmt.Sprintf("the run exceeded its %ds budget", int(effectiveTaskTimeout(workspace.Spec.Task).Seconds())))
		return
	}

	result, err := runner.Collect(ctx, sandbox.Name)
	if err != nil {
		if errors.Is(err, task.ErrNoResult) {
			SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionTaskRunning,
				metav1.ConditionTrue, string(joczboxv1alpha1.TaskPhaseRunning),
				"waiting for the agent result", generation)
			return
		}
		if errors.Is(err, task.ErrInvalidResult) {
			// A document that cannot be parsed never becomes readable, so
			// waiting for the deadline would only delay the same verdict.
			observeTask("invalid-result", taskElapsed(status))
			r.failTask(workspace, status, generation, joczboxv1alpha1.ReasonTaskInvalidResult,
				fmt.Sprintf("the agent result is unreadable: %v", err))
			return
		}
		// A transport problem is not a task failure: keep waiting until the
		// deadline, which the operator owns.
		log.FromContext(ctx).Error(err, "collect task result", "sandbox", sandbox.Name)
		return
	}
	if result.Attempt != status.Attempt {
		// A stale document from a previous attempt; ignore it.
		return
	}

	now := metav1.Now()
	status.FinishedAt = &now
	status.Commit = result.Commit

	switch outcome := task.Classify(result); outcome {
	case task.OutcomeSucceeded:
		observeTask("succeeded", taskElapsed(status))
		status.Phase = joczboxv1alpha1.TaskPhaseSucceeded
		status.Reason = string(joczboxv1alpha1.TaskPhaseSucceeded)
		status.Message = fmt.Sprintf("committed %s on %s", result.Commit, task.BranchFor(workspace.Spec.Task.Change))
		SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionTaskSucceeded,
			metav1.ConditionTrue, string(joczboxv1alpha1.TaskPhaseSucceeded), status.Message, generation)
	case task.OutcomeNoChanges:
		observeTask("no-changes", taskElapsed(status))
		status.Phase = joczboxv1alpha1.TaskPhaseNoChanges
		status.Reason = string(joczboxv1alpha1.TaskPhaseNoChanges)
		status.Message = "the agent finished without changing a file"
		SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionNoChanges,
			metav1.ConditionTrue, string(joczboxv1alpha1.TaskPhaseNoChanges), status.Message, generation)
	case task.OutcomeTimedOut:
		observeTask("timed-out", taskElapsed(status))
		r.failTask(workspace, status, generation, joczboxv1alpha1.ReasonTaskTimedOut,
			"the agent run was terminated by its timeout")
	case task.OutcomeModelUnavailable:
		observeTask("model-unavailable", taskElapsed(status))
		r.failTask(workspace, status, generation, joczboxv1alpha1.ReasonTaskModelUnavailable,
			"the model backing the agent is unavailable")
	case task.OutcomeInvalid:
		observeTask("missing-change", taskElapsed(status))
		r.failTask(workspace, status, generation, joczboxv1alpha1.ReasonTaskMissingChange,
			fmt.Sprintf("openspec/changes/%s is not present in the seeded checkout", workspace.Spec.Task.Change))
	default:
		observeTask("agent-failed", taskElapsed(status))
		r.failTask(workspace, status, generation, joczboxv1alpha1.ReasonTaskAgentFailed,
			firstNonEmpty(result.OutputTail, "the agent exited unsuccessfully"))
	}
}

// failTask records a terminal task failure. It is idempotent: a terminal phase
// is never rewritten.
func (r *WorkspaceReconciler) failTask(workspace *joczboxv1alpha1.Workspace, status *joczboxv1alpha1.TaskStatus, generation int64, reason, message string) {
	switch status.Phase {
	case joczboxv1alpha1.TaskPhaseFailed, joczboxv1alpha1.TaskPhaseTimedOut:
		return
	}
	now := metav1.Now()
	status.FinishedAt = &now
	if reason == joczboxv1alpha1.ReasonTaskTimedOut {
		status.Phase = joczboxv1alpha1.TaskPhaseTimedOut
	} else {
		status.Phase = joczboxv1alpha1.TaskPhaseFailed
	}
	status.Reason = reason
	status.Message = task.Message(withRetryHint(workspace, status, message))
	SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionTaskFailed,
		metav1.ConditionFalse, reason, status.Message, generation)
}
