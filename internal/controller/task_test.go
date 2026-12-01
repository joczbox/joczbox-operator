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
			reason: joczboxv1alpha1.ReasonValidationFailed,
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
		})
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
