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
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	joczboxv1alpha1 "github.com/joczbox/joczbox-operator/api/v1alpha1"
	"github.com/joczbox/joczbox-operator/internal/seed"
	"github.com/joczbox/joczbox-operator/internal/task"
)

// taskMode declares a task workspace over the repository seeding() declares.
// The change name is the one the live proof uses.
func taskMode(repo string) func(*joczboxv1alpha1.Workspace) {
	return func(workspace *joczboxv1alpha1.Workspace) {
		seeding()(workspace)
		workspace.Spec.Mode = joczboxv1alpha1.WorkspaceModeTask
		workspace.Spec.Task = joczboxv1alpha1.TaskSpec{Repo: repo, Change: "add-x"}
	}
}

// seededRunner reports a complete seed on the first read, with the default
// branch the publish path needs.
func seededRunner() *seed.FakeRunner {
	return &seed.FakeRunner{
		Phase: seed.PhaseSucceeded,
		ResultV: seed.Result{
			Schema: seed.Schema,
			Repos: []seed.RepoResult{{
				Name:          "repo-a",
				Revision:      "main",
				DefaultBranch: "main",
				Result:        seed.RepoSeeded,
			}},
		},
	}
}

// taskHarness is a reconciler whose sandbox is Ready and whose seed is done, so
// the task step is the only work left.
func taskHarness(runner task.Runner) *WorkspaceReconciler {
	reconciler := newTestReconciler(readyOwnedGateway())
	reconciler.JobImage = "publish@sha256:abc"
	reconciler.SeedRunner = seededRunner()
	reconciler.TaskRunner = runner
	return reconciler
}

var _ = Describe("Task workspaces (US1)", func() {
	It("delivers the payload and records status.task", func() {
		runner := &fakeTaskRunner{}
		reconciler := taskHarness(runner)
		workspace := createWorkspace("task-run", taskMode("repo-a"))

		result := reconcileOnce(reconciler, workspace)

		Expect(runner.launched).To(HaveLen(1), "the payload is delivered once the seed is current")
		Expect(result.RequeueAfter).To(BeNumerically(">", 0), "a running task is observed promptly")
		Expect(result.RequeueAfter).To(BeNumerically("<=", taskPoll))
		payload := runner.launched[0]
		Expect(payload.Schema).To(Equal(task.SchemaPayload))
		Expect(payload.Repo).To(Equal("repo-a"))
		Expect(payload.Change).To(Equal("add-x"))
		Expect(payload.Branch).To(Equal("opsx/add-x"))
		Expect(payload.Attempt).To(Equal(int32(1)))
		Expect(payload.TimeoutSeconds).To(Equal(task.DefaultTimeoutSeconds))
		Expect(payload.PayloadHash).To(HavePrefix("sha256:"))

		got := fetchWorkspace(workspace)
		Expect(got.Status.Task).NotTo(BeNil())
		Expect(got.Status.Task.Phase).To(Equal(joczboxv1alpha1.TaskPhaseRunning))
		Expect(got.Status.Task.Attempt).To(Equal(int32(1)))
		Expect(got.Status.Task.PayloadHash).To(Equal(payload.PayloadHash))
		Expect(got.Status.Task.StartedAt).NotTo(BeNil(), "the attempt deadline is anchored on the CR")
		expectCondition(got, joczboxv1alpha1.ConditionTaskRunning, metav1.ConditionTrue, string(joczboxv1alpha1.TaskPhaseRunning))
		expectCondition(got, joczboxv1alpha1.ConditionSeeded, metav1.ConditionTrue, "")
	})

	It("records a commit and derives the publish request from it", func() {
		commit := "0123456789abcdef0123456789abcdef01234567"
		runner := &fakeTaskRunner{result: task.Result{
			Schema:      task.SchemaResult,
			Attempt:     1,
			ExitCode:    0,
			FailureKind: task.FailureNone,
			Commit:      commit,
			FinishedAt:  time.Now(),
		}}
		reconciler := taskHarness(runner)
		workspace := createWorkspace("task-done", taskMode("repo-a"))

		reconcileOnce(reconciler, workspace) // deliver
		reconcileOnce(reconciler, workspace) // collect

		got := fetchWorkspace(workspace)
		Expect(got.Status.Task).NotTo(BeNil())
		Expect(got.Status.Task.Phase).To(Equal(joczboxv1alpha1.TaskPhaseSucceeded))
		Expect(got.Status.Task.Commit).To(Equal(commit))
		Expect(got.Status.Task.FinishedAt).NotTo(BeNil())
		expectCondition(got, joczboxv1alpha1.ConditionTaskSucceeded, metav1.ConditionTrue, string(joczboxv1alpha1.TaskPhaseSucceeded))

		// No annotation asked for this publish: the finished run with a commit
		// is the request. The pipeline then refuses only because this harness has
		// no publish provider, which proves the derived request reached it.
		Expect(got.Status.Publish).NotTo(BeNil())
		Expect(got.Status.Publish.Request).To(Equal("repo-a:opsx/add-x"))
	})

	It("refuses a task whose repository is not seeded", func() {
		runner := &fakeTaskRunner{}
		reconciler := taskHarness(runner)
		workspace := createWorkspace("task-bad-repo", taskMode("repo-b"))

		reconcileOnce(reconciler, workspace)

		got := fetchWorkspace(workspace)
		expectCondition(got, joczboxv1alpha1.ConditionValid, metav1.ConditionFalse, joczboxv1alpha1.ReasonValidationFailed)
		Expect(runner.launched).To(BeEmpty(), "an invalid task must not reach the sandbox")
		Expect(got.Status.Task).To(BeNil())
	})

	It("does not run a task for an interactive workspace", func() {
		runner := &fakeTaskRunner{}
		reconciler := taskHarness(runner)
		workspace := createWorkspace("interactive-still", seeding())

		reconcileOnce(reconciler, workspace)

		got := fetchWorkspace(workspace)
		expectCondition(got, joczboxv1alpha1.ConditionValid, metav1.ConditionTrue, "")
		Expect(got.Status.Task).To(BeNil(), "an interactive workspace has no task status")
		Expect(runner.launched).To(BeEmpty())
		Expect(got.Status.Conditions).NotTo(ContainElement(
			HaveField("Type", joczboxv1alpha1.ConditionTaskRunning)))
	})

	It("rejects a declared task block without mode: task", func() {
		runner := &fakeTaskRunner{}
		reconciler := taskHarness(runner)
		workspace := createWorkspace("task-block-only", func(workspace *joczboxv1alpha1.Workspace) {
			seeding()(workspace)
			workspace.Spec.Task = joczboxv1alpha1.TaskSpec{Repo: "repo-a", Change: "add-x"}
		})

		reconcileOnce(reconciler, workspace)

		got := fetchWorkspace(workspace)
		expectCondition(got, joczboxv1alpha1.ConditionValid, metav1.ConditionFalse, joczboxv1alpha1.ReasonValidationFailed)
		Expect(runner.launched).To(BeEmpty())
	})
})
