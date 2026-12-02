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
	"fmt"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	joczboxv1alpha1 "github.com/joczbox/joczbox-operator/api/v1alpha1"
	"github.com/joczbox/joczbox-operator/internal/task"
)

var _ = Describe("Task failure modes (US2)", func() {
	// resultFor delivers the payload and hands back a fixed result.
	resultFor := func(result task.Result) (*fakeTaskRunner, *WorkspaceReconciler, *joczboxv1alpha1.Workspace) {
		runner := &fakeTaskRunner{result: result}
		reconciler := taskHarness(runner)
		// A numeric suffix keeps the name a DNS label while staying unique.
		workspace := createWorkspace(fmt.Sprintf("task-fail-%d", time.Now().UnixNano()%1000000000),
			taskMode("repo-a"))
		reconcileOnce(reconciler, workspace) // deliver
		return runner, reconciler, workspace
	}

	DescribeTable("classifies a terminal result",
		func(result task.Result, wantPhase joczboxv1alpha1.TaskPhase, wantReason string) {
			_, reconciler, workspace := resultFor(result)
			reconcileOnce(reconciler, workspace) // collect

			got := fetchWorkspace(workspace)
			Expect(got.Status.Task).NotTo(BeNil())
			Expect(got.Status.Task.Phase).To(Equal(wantPhase))
			Expect(got.Status.Task.Reason).To(Equal(wantReason))
			Expect(got.Status.Publish).To(BeNil(), "a failed task must not publish")
			expectCondition(got, joczboxv1alpha1.ConditionTaskRunning, metav1.ConditionFalse, "")
			expectCondition(got, joczboxv1alpha1.ConditionTaskFailed, metav1.ConditionFalse, wantReason)
		},
		Entry("model unavailable",
			task.Result{Schema: task.SchemaResult, Attempt: 1, ExitCode: 1,
				FailureKind: task.FailureModelUnavailable, FinishedAt: time.Now()},
			joczboxv1alpha1.TaskPhaseFailed, joczboxv1alpha1.ReasonTaskModelUnavailable),
		Entry("missing change",
			task.Result{Schema: task.SchemaResult, Attempt: 1, ExitCode: 1,
				FailureKind: task.FailureMissingChange, FinishedAt: time.Now()},
			joczboxv1alpha1.TaskPhaseFailed, joczboxv1alpha1.ReasonTaskMissingChange),
		Entry("agent failure",
			task.Result{Schema: task.SchemaResult, Attempt: 1, ExitCode: 1,
				FailureKind: task.FailureAgent, OutputTail: "boom", FinishedAt: time.Now()},
			joczboxv1alpha1.TaskPhaseFailed, joczboxv1alpha1.ReasonTaskAgentFailed),
		Entry("supervisor timeout",
			task.Result{Schema: task.SchemaResult, Attempt: 1, ExitCode: 124, TimedOut: true,
				FailureKind: task.FailureAgent, FinishedAt: time.Now()},
			joczboxv1alpha1.TaskPhaseTimedOut, joczboxv1alpha1.ReasonTaskTimedOut),
	)

	It("times out a wedged run without the sandbox reporting", func() {
		runner := &fakeTaskRunner{resultErr: task.ErrNoResult}
		reconciler := taskHarness(runner)
		workspace := createWorkspace("task-wedged", taskMode("repo-a"))
		reconcileOnce(reconciler, workspace) // deliver

		// The sandbox never answers; the deadline is the operator's own.
		got := fetchWorkspace(workspace)
		Expect(got.Status.Task).NotTo(BeNil())
		stale := metav1.NewTime(time.Now().Add(-4 * time.Hour))
		got.Status.Task.StartedAt = &stale
		Expect(k8sClient.Status().Update(ctx, got)).To(Succeed())

		reconcileOnce(reconciler, got)

		latest := fetchWorkspace(workspace)
		Expect(latest.Status.Task.Phase).To(Equal(joczboxv1alpha1.TaskPhaseTimedOut))
		Expect(latest.Status.Task.Reason).To(Equal(joczboxv1alpha1.ReasonTaskTimedOut))
		expectCondition(latest, joczboxv1alpha1.ConditionTaskRunning, metav1.ConditionFalse, "")
		Expect(latest.Status.Publish).To(BeNil())
	})

	It("fails a task whose publish was refused, without re-running the agent", func() {
		runner := &fakeTaskRunner{}
		reconciler := taskHarness(runner)
		workspace := createWorkspace("task-refused", taskMode("repo-a"))

		// A finished run with a refused publish, as the pipeline leaves it.
		got := fetchWorkspace(workspace)
		finished := metav1.Now()
		got.Status.Task = &joczboxv1alpha1.TaskStatus{
			Phase:      joczboxv1alpha1.TaskPhaseSucceeded,
			Reason:     string(joczboxv1alpha1.TaskPhaseSucceeded),
			Attempt:    1,
			Commit:     "0123456789abcdef0123456789abcdef01234567",
			FinishedAt: &finished,
			StartedAt:  &finished,
		}
		got.Status.Publish = &joczboxv1alpha1.PublishStatus{
			Request: "repo-a:opsx/add-x",
			Phase:   publishPhaseRefused,
			Message: "changed path .uf/replicator/replicator.log is protected",
		}
		Expect(k8sClient.Status().Update(ctx, got)).To(Succeed())

		reconcileOnce(reconciler, got)

		latest := fetchWorkspace(workspace)
		Expect(latest.Status.Task.Phase).To(Equal(joczboxv1alpha1.TaskPhaseFailed))
		Expect(latest.Status.Task.Reason).To(Equal(joczboxv1alpha1.ReasonPublishRefused))
		Expect(latest.Status.Task.Commit).NotTo(BeEmpty(), "the commit survives the refusal")
		Expect(runner.launched).To(BeEmpty(), "a refusal must not re-run the agent")
		expectCondition(latest, joczboxv1alpha1.ConditionTaskFailed, metav1.ConditionFalse, joczboxv1alpha1.ReasonPublishRefused)
	})

	It("bounds a failure message and carries no credential", func() {
		runner := &fakeTaskRunner{result: task.Result{
			Schema:      task.SchemaResult,
			Attempt:     1,
			ExitCode:    1,
			FailureKind: task.FailureAgent,
			OutputTail:  "boom",
			FinishedAt:  time.Now(),
		}}
		reconciler := taskHarness(runner)
		workspace := createWorkspace("task-message", taskMode("repo-a"))
		reconcileOnce(reconciler, workspace) // deliver
		reconcileOnce(reconciler, workspace) // collect

		got := fetchWorkspace(workspace)
		Expect(got.Status.Task.Message).NotTo(BeEmpty())
		Expect(len(got.Status.Task.Message)).To(BeNumerically("<=", 512))
		Expect(got.Status.Task.Message).NotTo(MatchRegexp(`(?i)token|password|secret`))
	})
})
