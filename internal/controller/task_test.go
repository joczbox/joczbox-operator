/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package controller

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	joczboxv1alpha1 "github.com/joczbox/joczbox-operator/api/v1alpha1"
	"github.com/joczbox/joczbox-operator/internal/gateway"
	"github.com/joczbox/joczbox-operator/internal/task"
)

// fakeTaskRunner records what the controller asks of the sandbox.
type fakeTaskRunner struct {
	launched  []task.Payload
	launchErr error
	result    task.Result
	resultErr error
	collects  int
}

func (f *fakeTaskRunner) Launch(_ context.Context, _ string, payload task.Payload) error {
	f.launched = append(f.launched, payload)
	return f.launchErr
}

func (f *fakeTaskRunner) Collect(_ context.Context, _ string) (task.Result, error) {
	f.collects++
	return f.result, f.resultErr
}

// seededTaskWorkspace is a task workspace whose seed is current.
func seededTaskWorkspace() *joczboxv1alpha1.Workspace {
	workspace := taskWorkspace()
	SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionSeeded,
		metav1.ConditionTrue, joczboxv1alpha1.ReasonSeeded, "seeded", 1)
	return workspace
}

func taskSandbox() gateway.Sandbox { return gateway.Sandbox{Name: "acme"} }

// TestReconcileTaskDeliversPayload pins the first step: the attempt token and the
// payload are delivered once, and the phase moves to Running.
func TestReconcileTaskDeliversPayload(t *testing.T) {
	workspace := seededTaskWorkspace()
	runner := &fakeTaskRunner{}
	reconciler := &WorkspaceReconciler{TaskRunner: runner}

	reconciler.reconcileTask(context.Background(), workspace, taskSandbox(), 1)

	status := workspace.Status.Task
	if status == nil || status.Phase != joczboxv1alpha1.TaskPhaseRunning {
		t.Fatalf("phase = %+v, want Running", status)
	}
	if len(runner.launched) != 1 {
		t.Fatalf("launches = %d, want 1", len(runner.launched))
	}
	payload := runner.launched[0]
	if payload.Change != "add-x" || payload.Branch != "opsx/add-x" || payload.Attempt != 1 {
		t.Fatalf("unexpected payload: %+v", payload)
	}
	if payload.TimeoutSeconds != task.DefaultTimeoutSeconds {
		t.Fatalf("timeout = %d, want %d", payload.TimeoutSeconds, task.DefaultTimeoutSeconds)
	}
	if status.PayloadHash != payload.PayloadHash {
		t.Fatalf("status hash = %q, payload hash = %q", status.PayloadHash, payload.PayloadHash)
	}
	if !ConditionTrue(workspace.Status.Conditions, joczboxv1alpha1.ConditionTaskRunning) {
		t.Fatal("TaskRunning should be true")
	}
}

// TestReconcileTaskWaitsWithoutResult pins that a missing result is not a
// failure: the controller keeps waiting.
func TestReconcileTaskWaitsWithoutResult(t *testing.T) {
	workspace := seededTaskWorkspace()
	runner := &fakeTaskRunner{resultErr: task.ErrNoResult}
	reconciler := &WorkspaceReconciler{TaskRunner: runner}

	reconciler.reconcileTask(context.Background(), workspace, taskSandbox(), 1) // deliver
	reconciler.reconcileTask(context.Background(), workspace, taskSandbox(), 1) // collect

	if got := workspace.Status.Task.Phase; got != joczboxv1alpha1.TaskPhaseRunning {
		t.Fatalf("phase = %q, want Running", got)
	}
}

// TestReconcileTaskOutcomes maps every result kind to its phase and reason.
func TestReconcileTaskOutcomes(t *testing.T) {
	commit := "0123456789abcdef0123456789abcdef01234567"
	cases := []struct {
		name   string
		result task.Result
		phase  joczboxv1alpha1.TaskPhase
		reason string
	}{
		{
			name:   "commit produced",
			result: task.Result{Schema: task.SchemaResult, Attempt: 1, ExitCode: 0, FailureKind: task.FailureNone, Commit: commit, FinishedAt: time.Now()},
			phase:  joczboxv1alpha1.TaskPhaseSucceeded,
		},
		{
			name:   "no changes",
			result: task.Result{Schema: task.SchemaResult, Attempt: 1, ExitCode: 0, FailureKind: task.FailureNone, FinishedAt: time.Now()},
			phase:  joczboxv1alpha1.TaskPhaseNoChanges,
		},
		{
			name:   "timed out by the supervisor",
			result: task.Result{Schema: task.SchemaResult, Attempt: 1, ExitCode: 124, TimedOut: true, FailureKind: task.FailureAgent, FinishedAt: time.Now()},
			phase:  joczboxv1alpha1.TaskPhaseTimedOut,
			reason: joczboxv1alpha1.ReasonTaskTimedOut,
		},
		{
			name:   "model unavailable",
			result: task.Result{Schema: task.SchemaResult, Attempt: 1, ExitCode: 1, FailureKind: task.FailureModelUnavailable, FinishedAt: time.Now()},
			phase:  joczboxv1alpha1.TaskPhaseFailed,
			reason: joczboxv1alpha1.ReasonTaskModelUnavailable,
		},
		{
			name:   "missing change",
			result: task.Result{Schema: task.SchemaResult, Attempt: 1, ExitCode: 1, FailureKind: task.FailureMissingChange, FinishedAt: time.Now()},
			phase:  joczboxv1alpha1.TaskPhaseFailed,
			reason: joczboxv1alpha1.ReasonTaskMissingChange,
		},
		{
			name:   "agent failure",
			result: task.Result{Schema: task.SchemaResult, Attempt: 1, ExitCode: 1, FailureKind: task.FailureAgent, OutputTail: "boom", FinishedAt: time.Now()},
			phase:  joczboxv1alpha1.TaskPhaseFailed,
			reason: joczboxv1alpha1.ReasonTaskAgentFailed,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			workspace := seededTaskWorkspace()
			runner := &fakeTaskRunner{result: tc.result}
			reconciler := &WorkspaceReconciler{TaskRunner: runner}

			reconciler.reconcileTask(context.Background(), workspace, taskSandbox(), 1)
			reconciler.reconcileTask(context.Background(), workspace, taskSandbox(), 1)

			if got := workspace.Status.Task.Phase; got != tc.phase {
				t.Fatalf("phase = %q, want %q", got, tc.phase)
			}
			if tc.reason != "" && workspace.Status.Task.Reason != tc.reason {
				t.Fatalf("reason = %q, want %q", workspace.Status.Task.Reason, tc.reason)
			}
			// A terminal attempt must not leave TaskRunning=True behind.
			condition := conditionOf(workspace, joczboxv1alpha1.ConditionTaskRunning)
			if condition == nil || condition.Status != metav1.ConditionFalse {
				t.Fatalf("TaskRunning = %+v, want False after a terminal phase", condition)
			}
		})
	}
}

// TestReconcileTaskInvalidResultIsTerminal pins FR-017: an unreadable result
// fails the attempt at once instead of waiting for the deadline.
func TestReconcileTaskInvalidResultIsTerminal(t *testing.T) {
	workspace := seededTaskWorkspace()
	runner := &fakeTaskRunner{resultErr: fmt.Errorf("%w: bad json", task.ErrInvalidResult)}
	reconciler := &WorkspaceReconciler{TaskRunner: runner}

	reconciler.reconcileTask(context.Background(), workspace, taskSandbox(), 1) // deliver
	reconciler.reconcileTask(context.Background(), workspace, taskSandbox(), 1) // collect

	status := workspace.Status.Task
	if status.Phase != joczboxv1alpha1.TaskPhaseFailed {
		t.Fatalf("phase = %q, want Failed", status.Phase)
	}
	if status.Reason != joczboxv1alpha1.ReasonTaskInvalidResult {
		t.Fatalf("reason = %q, want %q", status.Reason, joczboxv1alpha1.ReasonTaskInvalidResult)
	}
}

// TestFailTaskNamesTheRetry pins FR-012: a failure with attempt budget left
// states how to continue.
func TestFailTaskNamesTheRetry(t *testing.T) {
	workspace := seededTaskWorkspace()
	status := &joczboxv1alpha1.TaskStatus{Phase: joczboxv1alpha1.TaskPhaseRunning, Attempt: 1}
	reconciler := &WorkspaceReconciler{}
	reconciler.failTask(workspace, status, 1, joczboxv1alpha1.ReasonTaskAgentFailed, "boom")
	if !strings.Contains(status.Message, joczboxv1alpha1.AnnotationTaskRetry) {
		t.Fatalf("message %q does not name the retry annotation", status.Message)
	}

	// The last attempt cannot be retried, so no hint is offered.
	last := &joczboxv1alpha1.TaskStatus{Phase: joczboxv1alpha1.TaskPhaseRunning, Attempt: task.MaxAttempt}
	reconciler.failTask(workspace, last, 1, joczboxv1alpha1.ReasonTaskAgentFailed, "boom")
	if strings.Contains(last.Message, joczboxv1alpha1.AnnotationTaskRetry) {
		t.Fatalf("the last attempt must not offer a retry: %q", last.Message)
	}
}

// TestReconcileTaskTerminalIsFinal pins that a terminal attempt is not re-run.
func TestReconcileTaskTerminalIsFinal(t *testing.T) {
	workspace := seededTaskWorkspace()
	runner := &fakeTaskRunner{result: task.Result{
		Schema: task.SchemaResult, Attempt: 1, ExitCode: 0, FailureKind: task.FailureNone,
		Commit: "0123456789abcdef0123456789abcdef01234567", FinishedAt: time.Now(),
	}}
	reconciler := &WorkspaceReconciler{TaskRunner: runner}
	reconciler.reconcileTask(context.Background(), workspace, taskSandbox(), 1)
	reconciler.reconcileTask(context.Background(), workspace, taskSandbox(), 1)
	launches := len(runner.launched)
	collects := runner.collects

	reconciler.reconcileTask(context.Background(), workspace, taskSandbox(), 1)

	if len(runner.launched) != launches || runner.collects != collects {
		t.Fatal("a terminal task must not be re-run")
	}
}

// TestReconcileTaskStaleResultIsIgnored pins attempt matching.
func TestReconcileTaskStaleResultIsIgnored(t *testing.T) {
	workspace := seededTaskWorkspace()
	runner := &fakeTaskRunner{result: task.Result{
		Schema: task.SchemaResult, Attempt: 2, ExitCode: 0, FailureKind: task.FailureNone,
		Commit: "0123456789abcdef0123456789abcdef01234567", FinishedAt: time.Now(),
	}}
	reconciler := &WorkspaceReconciler{TaskRunner: runner}
	reconciler.reconcileTask(context.Background(), workspace, taskSandbox(), 1)
	reconciler.reconcileTask(context.Background(), workspace, taskSandbox(), 1)

	if got := workspace.Status.Task.Phase; got != joczboxv1alpha1.TaskPhaseRunning {
		t.Fatalf("a stale result must not finish the attempt; phase = %q", got)
	}
}

// TestReconcileTaskOwnDeadline pins that the operator times out a wedged run.
func TestReconcileTaskOwnDeadline(t *testing.T) {
	workspace := seededTaskWorkspace()
	runner := &fakeTaskRunner{resultErr: task.ErrNoResult}
	reconciler := &WorkspaceReconciler{TaskRunner: runner}
	reconciler.reconcileTask(context.Background(), workspace, taskSandbox(), 1)

	started := metav1.NewTime(time.Now().Add(-4 * time.Hour))
	workspace.Status.Task.StartedAt = &started

	reconciler.reconcileTask(context.Background(), workspace, taskSandbox(), 1)

	if got := workspace.Status.Task.Phase; got != joczboxv1alpha1.TaskPhaseTimedOut {
		t.Fatalf("phase = %q, want TimedOut", got)
	}
}

// TestReconcileTaskRefusesWithoutWrites pins the fail-closed path.
func TestReconcileTaskRefusesWithoutWrites(t *testing.T) {
	workspace := seededTaskWorkspace()
	reconciler := &WorkspaceReconciler{}
	reconciler.reconcileTask(context.Background(), workspace, taskSandbox(), 1)

	if got := workspace.Status.Task.Phase; got != joczboxv1alpha1.TaskPhaseFailed {
		t.Fatalf("phase = %q, want Failed", got)
	}
	if workspace.Status.Task.Reason != joczboxv1alpha1.ReasonWritesDisabled {
		t.Fatalf("reason = %q", workspace.Status.Task.Reason)
	}
}

// TestPublishRequestFor pins how each mode derives its request.
func TestPublishRequestFor(t *testing.T) {
	interactive := seedWorkspace()
	interactive.Annotations = map[string]string{joczboxv1alpha1.AnnotationPublish: "repo-a:task/x"}
	if got, ok := publishRequestFor(interactive); !ok || got != "repo-a:task/x" {
		t.Fatalf("interactive request = %q/%v", got, ok)
	}

	noAnnotation := seedWorkspace()
	if _, ok := publishRequestFor(noAnnotation); ok {
		t.Fatal("interactive without an annotation must not publish")
	}

	taskWorkspace := seededTaskWorkspace()
	taskWorkspace.Status.Task = &joczboxv1alpha1.TaskStatus{Phase: joczboxv1alpha1.TaskPhaseRunning, Attempt: 1}
	if _, ok := publishRequestFor(taskWorkspace); ok {
		t.Fatal("a running task must not publish")
	}

	taskWorkspace.Status.Task.Phase = joczboxv1alpha1.TaskPhaseSucceeded
	taskWorkspace.Status.Task.Commit = "0123456789abcdef0123456789abcdef01234567"
	got, ok := publishRequestFor(taskWorkspace)
	if !ok || got != "repo-a:opsx/add-x" {
		t.Fatalf("task request = %q/%v, want repo-a:opsx/add-x", got, ok)
	}
}

// TestTaskRequeueDelay pins the observation cadence and the deadline hand-off.
func TestTaskRequeueDelay(t *testing.T) {
	if got := taskRequeueDelay(seedWorkspace()); got != 0 {
		t.Fatalf("an interactive workspace waits %s, want 0", got)
	}

	justStarted := metav1.Now()
	running := seededTaskWorkspace()
	running.Status.Task = &joczboxv1alpha1.TaskStatus{
		Phase: joczboxv1alpha1.TaskPhaseRunning, Attempt: 1, StartedAt: &justStarted,
	}
	if got := taskRequeueDelay(running); got != taskPoll {
		t.Fatalf("a running task waits %s, want %s", got, taskPoll)
	}

	// Close to the deadline the wait shortens to the remaining budget.
	near := seededTaskWorkspace()
	near.Spec.Task.TimeoutSeconds = 60
	started := metav1.NewTime(time.Now().Add(-(60*time.Second + taskDeadlineSlack - 5*time.Second)))
	near.Status.Task = &joczboxv1alpha1.TaskStatus{
		Phase: joczboxv1alpha1.TaskPhaseRunning, Attempt: 1, StartedAt: &started,
	}
	if got := taskRequeueDelay(near); got <= 0 || got > 5*time.Second {
		t.Fatalf("near the deadline the wait is %s, want <= 5s", got)
	}

	overdue := seededTaskWorkspace()
	late := metav1.NewTime(time.Now().Add(-4 * time.Hour))
	overdue.Status.Task = &joczboxv1alpha1.TaskStatus{
		Phase: joczboxv1alpha1.TaskPhaseRunning, Attempt: 1, StartedAt: &late,
	}
	if got := taskRequeueDelay(overdue); got != time.Second {
		t.Fatalf("an overdue task waits %s, want 1s", got)
	}

	done := seededTaskWorkspace()
	done.Status.Task = &joczboxv1alpha1.TaskStatus{Phase: joczboxv1alpha1.TaskPhaseSucceeded, Attempt: 1}
	if got := taskRequeueDelay(done); got != 0 {
		t.Fatalf("a terminal task waits %s, want 0", got)
	}
}

// TestPublishRefusalFailsTask pins T030: a refused publish is the task's
// failure, and no agent re-runs for it.
func TestPublishRefusalFailsTask(t *testing.T) {
	workspace := seededTaskWorkspace()
	workspace.Spec.Task = joczboxv1alpha1.TaskSpec{Repo: "repo-a", Change: "add-x"}
	workspace.Status.Task = &joczboxv1alpha1.TaskStatus{
		Phase:  joczboxv1alpha1.TaskPhaseSucceeded,
		Reason: string(joczboxv1alpha1.TaskPhaseSucceeded),
		Commit: "0123456789abcdef0123456789abcdef01234567",
	}
	workspace.Status.Publish = &joczboxv1alpha1.PublishStatus{
		Request: "repo-a:opsx/add-x", Phase: publishPhaseRefused,
		Message: "changed path .uf/replicator/replicator.log is protected",
	}

	applyTaskPublishOutcome(workspace, 1)

	if workspace.Status.Task.Phase != joczboxv1alpha1.TaskPhaseFailed {
		t.Fatalf("phase = %q, want Failed", workspace.Status.Task.Phase)
	}
	if workspace.Status.Task.Reason != joczboxv1alpha1.ReasonPublishRefused {
		t.Fatalf("reason = %q, want %q", workspace.Status.Task.Reason, joczboxv1alpha1.ReasonPublishRefused)
	}
	if workspace.Status.Task.Commit == "" {
		t.Fatal("the commit must survive the refusal")
	}
	condition := conditionOf(workspace, joczboxv1alpha1.ConditionTaskFailed)
	if condition == nil || condition.Status != metav1.ConditionFalse {
		t.Fatalf("TaskFailed = %+v, want False with a reason", condition)
	}

	succeeded := conditionOf(workspace, joczboxv1alpha1.ConditionTaskSucceeded)
	if succeeded == nil || succeeded.Status != metav1.ConditionFalse {
		t.Fatalf("TaskSucceeded = %+v, want False after a refusal", succeeded)
	}

	// The commit still derives a publish request, so publish-retry can work.
	if _, ok := publishRequestFor(workspace); !ok {
		t.Fatal("a refused publish must still derive its request from the commit")
	}

	// A later success restores the task, because the work did land.
	workspace.Status.Publish.Phase = publishPhaseSucceeded
	workspace.Status.Publish.PRURL = "https://forge.example/pr/1"
	applyTaskPublishOutcome(workspace, 1)
	if workspace.Status.Task.Phase != joczboxv1alpha1.TaskPhaseSucceeded {
		t.Fatalf("phase = %q after a successful retry, want Succeeded", workspace.Status.Task.Phase)
	}
	if condition := conditionOf(workspace, joczboxv1alpha1.ConditionTaskSucceeded); condition == nil ||
		condition.Status != metav1.ConditionTrue {
		t.Fatalf("TaskSucceeded = %+v, want True after a successful retry", condition)
	}
}

// TestPublishFailureLeavesTaskAlone pins that a transport failure is not a
// refusal: the task stays Succeeded and publish-retry is the remedy.
func TestPublishFailureLeavesTaskAlone(t *testing.T) {
	workspace := seededTaskWorkspace()
	workspace.Status.Task = &joczboxv1alpha1.TaskStatus{
		Phase: joczboxv1alpha1.TaskPhaseSucceeded, Commit: "0123456789abcdef0123456789abcdef01234567",
	}
	workspace.Status.Publish = &joczboxv1alpha1.PublishStatus{Phase: publishPhaseFailed}
	applyTaskPublishOutcome(workspace, 1)
	if workspace.Status.Task.Phase != joczboxv1alpha1.TaskPhaseSucceeded {
		t.Fatalf("phase = %q, want Succeeded", workspace.Status.Task.Phase)
	}
}

// TestPublishRequestForRefusedTask pins the retry derivation.
func TestPublishRequestForRefusedTask(t *testing.T) {
	workspace := seededTaskWorkspace()
	workspace.Status.Task = &joczboxv1alpha1.TaskStatus{
		Phase:  joczboxv1alpha1.TaskPhaseFailed,
		Reason: joczboxv1alpha1.ReasonPublishRefused,
		Commit: "0123456789abcdef0123456789abcdef01234567",
	}
	if got, ok := publishRequestFor(workspace); !ok || got != "repo-a:opsx/add-x" {
		t.Fatalf("request = %q/%v, want repo-a:opsx/add-x", got, ok)
	}

	workspace.Status.Task.Reason = joczboxv1alpha1.ReasonTaskAgentFailed
	if _, ok := publishRequestFor(workspace); ok {
		t.Fatal("an agent failure must not derive a publish request")
	}
}
