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
	"encoding/json"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	joczboxv1alpha1 "github.com/joczbox/joczbox-operator/api/v1alpha1"
	"github.com/joczbox/joczbox-operator/internal/gateway"
	"github.com/joczbox/joczbox-operator/internal/publish"
	"github.com/joczbox/joczbox-operator/internal/seed"
)

// publishing declares one seeded repository and the publish annotation.
func publishing(request string) func(*joczboxv1alpha1.Workspace) {
	return func(workspace *joczboxv1alpha1.Workspace) {
		workspace.Spec.Seed = joczboxv1alpha1.SeedSpec{
			Repos: []joczboxv1alpha1.SeedRepo{{Name: "repo-a", Revision: "main"}},
		}
		workspace.Spec.Exposure.Mode = joczboxv1alpha1.ExposureModeNone
		if workspace.Annotations == nil {
			workspace.Annotations = map[string]string{}
		}
		workspace.Annotations[joczboxv1alpha1.AnnotationPublish] = request
	}
}

// publishHarness prepares the seeded state and the fake runners. It leaves the
// provider empty so validation-only cases return before any sandbox work.
func publishHarness(runner publish.Runner) *WorkspaceReconciler {
	reconciler := newTestReconciler(readyOwnedGateway())
	reconciler.JobImage = "publish@sha256:abc"
	reconciler.SeedRunner = &seed.FakeRunner{}
	reconciler.PublishRunner = runner
	return reconciler
}

// providerHarness enables the provider path and prepares its policy ConfigMap.
func providerHarness(runner publish.Runner, exec func(context.Context, string, []string) (string, error)) (*WorkspaceReconciler, *gateway.FakeWriter) {
	writer := &gateway.FakeWriter{ExecFn: exec}
	reconciler := publishHarness(runner)
	reconciler.PublishProvider = "joczbox-forgejo-push"
	reconciler.UseWriter(writer)
	ExpectWithOffset(1, k8sClient.Create(ctx, &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: DefaultPublishPolicyProfile, Namespace: testNamespace},
		Data:       map[string]string{"policy.yaml": "version: 1\nfilesystem_policy:\n  include_workdir: true\n"},
	})).To(Succeed())
	DeferCleanup(func() {
		_ = k8sClient.Delete(ctx, &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{Name: DefaultPublishPolicyProfile, Namespace: testNamespace},
		})
	})
	return reconciler, writer
}

// seedStatus records the repository as already seeded, which is what the
// publish path requires.
func seedStatus(workspace *joczboxv1alpha1.Workspace) {
	latest := fetchWorkspace(workspace)
	latest.Status.Seed = &joczboxv1alpha1.SeedStatus{
		Repos: []joczboxv1alpha1.SeedRepoStatus{{
			Name: "repo-a", RequestedRevision: "main", Revision: "abc123",
			DefaultBranch: "main", Result: seed.RepoSeeded,
		}},
	}
	ExpectWithOffset(1, k8sClient.Status().Update(ctx, latest)).To(Succeed())
}

var _ = Describe("Workspace publishing (US2/US3)", func() {
	It("creates a provider sandbox, prepares a bundle, then pushes with the placeholder", func() {
		runner := &publish.FakeRunner{
			StatusFn: func(context.Context, string) (publish.Phase, error) {
				return publish.PhaseSucceeded, nil
			},
			ResultFn: func(context.Context, string) (publish.Result, error) {
				return publish.Result{
					Schema: publish.Schema, Repo: "repo-a", Branch: "task/x", Base: "main",
					Outcome: publish.OutcomePrepared, Reason: publish.ReasonPrepared, Commit: "abc123",
				}, nil
			},
		}
		pushed, err := json.Marshal(publish.Result{
			Schema: publish.Schema, Repo: "repo-a", Branch: "task/x", Base: "main",
			Outcome: publish.OutcomeSucceeded, Reason: publish.ReasonNone,
			PRURL: "https://forgejo.example/pr/3", Commit: "abc123", FilesChanged: 1,
		})
		Expect(err).NotTo(HaveOccurred())
		reconciler, writer := providerHarness(runner, func(context.Context, string, []string) (string, error) {
			return string(pushed), nil
		})

		workspace := createWorkspace("publishing-provider", publishing("repo-a:task/x"))
		seedStatus(workspace)

		reconcileOnce(reconciler, workspace)

		Expect(writer.Created).To(HaveLen(1))
		sandboxName := writer.Created[0].Name
		Expect(len(sandboxName)).To(BeNumerically("<=", 19))
		Expect(writer.Created[0].Spec.Providers).To(Equal([]string{"joczbox-forgejo-push"}))
		Expect(writer.Created[0].Spec.Policy).NotTo(BeNil())
		got := fetchWorkspace(workspace)
		Expect(got.Status.Publish.SandboxName).To(Equal(sandboxName))

		reconcileOnce(reconciler, got)
		Expect(runner.Created).To(HaveLen(1))
		Expect(runner.Created[0].PushSandbox).To(Equal(sandboxName))

		reconcileOnce(reconciler, fetchWorkspace(workspace))

		Expect(writer.Execs).To(HaveLen(1))
		Expect(writer.Execs[0].Sandbox).To(Equal(sandboxName))
		Expect(writer.Deleted).To(ContainElement(sandboxName))
		Expect(runner.Deleted).NotTo(BeEmpty())

		got = fetchWorkspace(workspace)
		expectCondition(got, joczboxv1alpha1.ConditionPublished, metav1.ConditionTrue, joczboxv1alpha1.ReasonPublished)
		Expect(got.Status.Publish.Phase).To(Equal(publishPhaseSucceeded))
		Expect(got.Status.Publish.PRURL).To(Equal("https://forgejo.example/pr/3"))
	})

	It("records a gate-Job refusal and deletes the sandbox without pushing", func() {
		runner := &publish.FakeRunner{
			StatusFn: func(context.Context, string) (publish.Phase, error) {
				return publish.PhaseSucceeded, nil
			},
			ResultFn: func(context.Context, string) (publish.Result, error) {
				return publish.Result{
					Schema: publish.Schema, Outcome: publish.OutcomeRefused,
					Reason: publish.ReasonSecretInHistory, Message: "secret detected in branch history",
				}, nil
			},
		}
		reconciler, writer := providerHarness(runner, nil)
		workspace := createWorkspace("publishing-refused", publishing("repo-a:task/x"))
		seedStatus(workspace)

		reconcileOnce(reconciler, workspace)                 // sandbox
		reconcileOnce(reconciler, fetchWorkspace(workspace)) // gate Job
		reconcileOnce(reconciler, fetchWorkspace(workspace)) // result

		Expect(writer.Execs).To(BeEmpty())
		Expect(writer.Deleted).NotTo(BeEmpty())
		got := fetchWorkspace(workspace)
		expectCondition(got, joczboxv1alpha1.ConditionPublished, metav1.ConditionFalse, joczboxv1alpha1.ReasonPublishRefused)
		Expect(got.Status.Publish.Phase).To(Equal(publishPhaseRefused))
	})

	It("treats a push success without a PR URL as a failure", func() {
		runner := &publish.FakeRunner{
			StatusFn: func(context.Context, string) (publish.Phase, error) {
				return publish.PhaseSucceeded, nil
			},
			ResultFn: func(context.Context, string) (publish.Result, error) {
				return publish.Result{
					Schema: publish.Schema, Outcome: publish.OutcomePrepared, Reason: publish.ReasonPrepared,
				}, nil
			},
		}
		noPR, err := json.Marshal(publish.Result{
			Schema: publish.Schema, Outcome: publish.OutcomeSucceeded, Reason: publish.ReasonNone,
		})
		Expect(err).NotTo(HaveOccurred())
		reconciler, _ := providerHarness(runner, func(context.Context, string, []string) (string, error) {
			return string(noPR), nil
		})
		workspace := createWorkspace("publishing-no-pr", publishing("repo-a:task/x"))
		seedStatus(workspace)

		reconcileOnce(reconciler, workspace)
		reconcileOnce(reconciler, fetchWorkspace(workspace))
		reconcileOnce(reconciler, fetchWorkspace(workspace))

		got := fetchWorkspace(workspace)
		expectCondition(got, joczboxv1alpha1.ConditionPublished, metav1.ConditionFalse, joczboxv1alpha1.ReasonPublishFailed)
		Expect(got.Status.Publish.Phase).To(Equal(publishPhaseFailed))
	})

	It("refuses the default branch before creating a sandbox", func() {
		runner := &publish.FakeRunner{}
		reconciler := publishHarness(runner)
		workspace := createWorkspace("publishing-default", publishing("repo-a:main"))
		seedStatus(workspace)

		reconcileOnce(reconciler, workspace)

		Expect(runner.Created).To(BeEmpty())
		got := fetchWorkspace(workspace)
		expectCondition(got, joczboxv1alpha1.ConditionPublished, metav1.ConditionFalse, joczboxv1alpha1.ReasonPublishRefused)
	})

	It("refuses a repository that is not seeded", func() {
		runner := &publish.FakeRunner{}
		reconciler := publishHarness(runner)
		workspace := createWorkspace("publishing-unknown", publishing("other:task/x"))
		seedStatus(workspace)

		reconcileOnce(reconciler, workspace)

		Expect(runner.Created).To(BeEmpty())
		got := fetchWorkspace(workspace)
		expectCondition(got, joczboxv1alpha1.ConditionPublished, metav1.ConditionFalse, joczboxv1alpha1.ReasonPublishRefused)
	})

	It("does not retry a terminal request", func() {
		runner := &publish.FakeRunner{}
		reconciler := publishHarness(runner)
		workspace := createWorkspace("publishing-terminal", publishing("repo-a:task/x"))
		seedStatus(workspace)

		latest := fetchWorkspace(workspace)
		finished := metav1.NewTime(time.Now())
		latest.Status.Publish = &joczboxv1alpha1.PublishStatus{
			Request: "repo-a:task/x", Repo: "repo-a", Branch: "task/x", Base: "main",
			Phase: publishPhaseSucceeded, PRURL: "https://forgejo.example/pr/1", FinishedAt: &finished,
		}
		Expect(k8sClient.Status().Update(ctx, latest)).To(Succeed())

		reconcileOnce(reconciler, latest)

		Expect(runner.Created).To(BeEmpty())
		got := fetchWorkspace(workspace)
		Expect(got.Status.Publish.PRURL).To(Equal("https://forgejo.example/pr/1"))
	})
})
