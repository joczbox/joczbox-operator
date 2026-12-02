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
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	joczboxv1alpha1 "github.com/joczbox/joczbox-operator/api/v1alpha1"
	"github.com/joczbox/joczbox-operator/internal/task"
)

// failedTaskWorkspace is a task workspace whose first attempt ended in failure.
func failedTaskWorkspace(retry string) *joczboxv1alpha1.Workspace {
	workspace := seededTaskWorkspace()
	workspace.Status.Task = &joczboxv1alpha1.TaskStatus{
		Phase:      joczboxv1alpha1.TaskPhaseFailed,
		Reason:     joczboxv1alpha1.ReasonTaskAgentFailed,
		Attempt:    1,
		Commit:     "0123456789abcdef0123456789abcdef01234567",
		StartedAt:  &metav1.Time{Time: time.Now().Add(-time.Minute)},
		FinishedAt: &metav1.Time{Time: time.Now()},
		Message:    "boom",
	}
	if retry != "" {
		workspace.Annotations = map[string]string{joczboxv1alpha1.AnnotationTaskRetry: retry}
	}
	return workspace
}

// TestMaybeRetryTask pins the token rule: a new token starts the next attempt,
// the same token is a no-op, and the last attempt refuses.
func TestMaybeRetryTask(t *testing.T) {
	// A delivery-capable reconciler: a retry that cannot reach a sandbox would
	// fail for the wrong reason.
	reconciler := &WorkspaceReconciler{TaskRunner: &fakeTaskRunner{resultErr: task.ErrNoResult}}

	t.Run("a new token starts attempt 2", func(t *testing.T) {
		workspace := failedTaskWorkspace("1")
		reconciler.reconcileTask(context.Background(), workspace, taskSandbox(), 1)

		status := workspace.Status.Task
		if status.Attempt != 2 {
			t.Fatalf("attempt = %d, want 2", status.Attempt)
		}
		if status.Phase != joczboxv1alpha1.TaskPhaseRunning {
			t.Fatalf("phase = %q, want Running (the delivered attempt)", status.Phase)
		}
		if status.RetryToken != "1" {
			t.Fatalf("retry token = %q, want 1", status.RetryToken)
		}
		if status.Commit != "" {
			t.Fatalf("commit = %q, want cleared", status.Commit)
		}
		if workspace.Status.Publish != nil {
			t.Fatal("the previous publish must not suppress the new one")
		}
	})

	t.Run("the same token is a no-op", func(t *testing.T) {
		workspace := failedTaskWorkspace("1")
		workspace.Status.Task.RetryToken = "1"
		reconciler.reconcileTask(context.Background(), workspace, taskSandbox(), 1)

		status := workspace.Status.Task
		if status.Attempt != 1 || status.Phase != joczboxv1alpha1.TaskPhaseFailed {
			t.Fatalf("attempt/phase = %d/%q, want 1/Failed", status.Attempt, status.Phase)
		}
	})

	t.Run("the last attempt refuses and stays terminal", func(t *testing.T) {
		workspace := failedTaskWorkspace("4")
		workspace.Status.Task.Attempt = task.MaxAttempt
		reconciler.reconcileTask(context.Background(), workspace, taskSandbox(), 1)

		status := workspace.Status.Task
		if status.Attempt != task.MaxAttempt {
			t.Fatalf("attempt = %d, want %d", status.Attempt, task.MaxAttempt)
		}
		if status.Phase != joczboxv1alpha1.TaskPhaseFailed {
			t.Fatalf("phase = %q, want Failed", status.Phase)
		}
		if status.Reason != joczboxv1alpha1.ReasonTaskRetryRefused {
			t.Fatalf("reason = %q, want %q", status.Reason, joczboxv1alpha1.ReasonTaskRetryRefused)
		}
		if status.Message == "" {
			t.Fatal("the refusal must name the cap")
		}
	})

	t.Run("a succeeded task publishes instead of retrying", func(t *testing.T) {
		workspace := failedTaskWorkspace("2")
		workspace.Status.Task.Phase = joczboxv1alpha1.TaskPhaseSucceeded
		workspace.Status.Task.Commit = "0123456789abcdef0123456789abcdef01234567"
		reconciler.reconcileTask(context.Background(), workspace, taskSandbox(), 1)

		if workspace.Status.Task.Attempt != 1 {
			t.Fatalf("attempt = %d, want 1: a successful run is not retried", workspace.Status.Task.Attempt)
		}
	})
}

// TestMaybeRetryBoundary walks the whole ladder: 1->2->3->4, then refused.
func TestMaybeRetryBoundary(t *testing.T) {
	reconciler := &WorkspaceReconciler{TaskRunner: &fakeTaskRunner{resultErr: task.ErrNoResult}}
	workspace := failedTaskWorkspace("")
	for attempt := int32(1); attempt <= task.MaxAttempt; attempt++ {
		if workspace.Status.Task.Attempt != attempt {
			t.Fatalf("attempt = %d, want %d", workspace.Status.Task.Attempt, attempt)
		}
		if workspace.Status.Task.Phase == joczboxv1alpha1.TaskPhaseRunning {
			// Make the attempt terminal again, as a failed run would.
			workspace.Status.Task.Phase = joczboxv1alpha1.TaskPhaseFailed
			workspace.Status.Task.Reason = joczboxv1alpha1.ReasonTaskAgentFailed
			workspace.Status.Task.FinishedAt = &metav1.Time{Time: time.Now()}
		}
		if workspace.Annotations == nil {
			workspace.Annotations = map[string]string{}
		}
		workspace.Annotations[joczboxv1alpha1.AnnotationTaskRetry] = fmt.Sprintf("tok-%d", attempt)
		reconciler.reconcileTask(context.Background(), workspace, taskSandbox(), 1)
	}

	status := workspace.Status.Task
	if status.Attempt != task.MaxAttempt {
		t.Fatalf("attempt = %d, want %d after the ladder", status.Attempt, task.MaxAttempt)
	}
	if status.Reason != joczboxv1alpha1.ReasonTaskRetryRefused {
		t.Fatalf("reason = %q, want a refusal at %d", status.Reason, task.MaxAttempt)
	}
}
