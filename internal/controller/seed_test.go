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

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	joczboxv1alpha1 "github.com/joczbox/joczbox-operator/api/v1alpha1"
	"github.com/joczbox/joczbox-operator/internal/gateway"
	"github.com/joczbox/joczbox-operator/internal/seed"
)

// readyOwnedGateway returns a gateway whose sandbox is Ready and owned by the
// workspace, the state seeding starts from.
func readyOwnedGateway() *gateway.Fake {
	gw := readyGateway()
	gw.GetSandboxFn = func(_ context.Context, name string) (gateway.Sandbox, error) {
		return gateway.Sandbox{
			Name:  name,
			Phase: "Ready",
			Labels: map[string]string{
				labelWorkspace: name, labelManagedBy: managedByOperator,
			},
		}, nil
	}
	return gw
}

// seeding declares one repository and no exposure.
func seeding() func(*joczboxv1alpha1.Workspace) {
	return func(workspace *joczboxv1alpha1.Workspace) {
		workspace.Spec.Seed = joczboxv1alpha1.SeedSpec{
			Repos: []joczboxv1alpha1.SeedRepo{{Name: "repo-a", Revision: "main"}},
			Context: joczboxv1alpha1.SeedContext{
				Ref:   "issue:42",
				Paths: []string{"docs/spec.md"},
			},
		}
		workspace.Spec.Exposure.Mode = joczboxv1alpha1.ExposureModeNone
	}
}

func seedHarness(runner seed.Runner) *WorkspaceReconciler {
	reconciler := newTestReconciler(readyOwnedGateway())
	reconciler.JobImage = "publish@sha256:abc"
	reconciler.SeedRunner = runner
	return reconciler
}

var _ = Describe("Workspace seeding (US1)", func() {
	It("creates the seed job and reports progress", func() {
		runner := &seed.FakeRunner{StatusFn: func(context.Context, string) (seed.Phase, error) {
			return "", seed.ErrNotFound
		}}
		reconciler := seedHarness(runner)
		workspace := createWorkspace("seeding", seeding())

		reconcileOnce(reconciler, workspace)

		Expect(runner.Created).To(HaveLen(1))
		Expect(runner.Created[0].Org).To(Equal("github.com/seeding"))
		Expect(runner.Created[0].Repos).To(HaveLen(1))
		Expect(runner.Created[0].Repos[0].Dest).To(Equal("/sandbox/src/github.com/seeding/repo-a"))
		got := fetchWorkspace(workspace)
		expectCondition(got, joczboxv1alpha1.ConditionSeeded, metav1.ConditionFalse, joczboxv1alpha1.ReasonSeedInProgress)
	})

	It("reports a running job without creating a second one", func() {
		runner := &seed.FakeRunner{Phase: seed.PhaseRunning}
		reconciler := seedHarness(runner)
		workspace := createWorkspace("seeding-running", seeding())

		reconcileOnce(reconciler, workspace)

		Expect(runner.Created).To(BeEmpty())
		got := fetchWorkspace(workspace)
		expectCondition(got, joczboxv1alpha1.ConditionSeeded, metav1.ConditionFalse, joczboxv1alpha1.ReasonSeedInProgress)
	})

	It("records the per-repository outcome and the layout hash", func() {
		runner := &seed.FakeRunner{
			Phase: seed.PhaseSucceeded,
			ResultV: seed.Result{
				Schema: seed.Schema,
				Repos: []seed.RepoResult{{
					Name: "repo-a", Revision: "a982bf9", DefaultBranch: "main", Result: seed.RepoSeeded,
				}},
			},
		}
		reconciler := seedHarness(runner)
		workspace := createWorkspace("seeding-done", seeding())

		reconcileOnce(reconciler, workspace)

		got := fetchWorkspace(workspace)
		expectCondition(got, joczboxv1alpha1.ConditionSeeded, metav1.ConditionTrue, joczboxv1alpha1.ReasonSeeded)
		Expect(got.Status.Seed).NotTo(BeNil())
		Expect(got.Status.Seed.LayoutHash).NotTo(BeEmpty())
		Expect(got.Status.Seed.Repos).To(HaveLen(1))
		Expect(got.Status.Seed.Repos[0].RequestedRevision).To(Equal("main"))
		Expect(got.Status.Seed.Repos[0].Revision).To(Equal("a982bf9"))
		Expect(got.Status.Seed.Repos[0].DefaultBranch).To(Equal("main"))
	})

	It("reports a partial seed", func() {
		runner := &seed.FakeRunner{
			Phase: seed.PhaseSucceeded,
			ResultV: seed.Result{
				Schema: seed.Schema,
				Repos:  []seed.RepoResult{{Name: "repo-a", Result: seed.RepoFailed, Message: "revision not found"}},
			},
		}
		reconciler := seedHarness(runner)
		workspace := createWorkspace("seeding-partial", seeding())

		reconcileOnce(reconciler, workspace)

		got := fetchWorkspace(workspace)
		expectCondition(got, joczboxv1alpha1.ConditionSeeded, metav1.ConditionFalse, joczboxv1alpha1.ReasonSeedPartial)
	})

	It("reports a failed job", func() {
		runner := &seed.FakeRunner{Phase: seed.PhaseFailed}
		reconciler := seedHarness(runner)
		workspace := createWorkspace("seeding-failed", seeding())

		reconcileOnce(reconciler, workspace)

		got := fetchWorkspace(workspace)
		expectCondition(got, joczboxv1alpha1.ConditionSeeded, metav1.ConditionFalse, joczboxv1alpha1.ReasonSeedFailed)
	})

	It("skips a workspace with no repositories", func() {
		reconciler := seedHarness(&seed.FakeRunner{})
		workspace := createWorkspace("no-seed", func(w *joczboxv1alpha1.Workspace) {
			w.Spec.Exposure.Mode = joczboxv1alpha1.ExposureModeNone
		})

		reconcileOnce(reconciler, workspace)

		got := fetchWorkspace(workspace)
		expectCondition(got, joczboxv1alpha1.ConditionSeeded, metav1.ConditionTrue, joczboxv1alpha1.ReasonSeedSkipped)
	})

	It("does not start a second job when the revisions are recorded", func() {
		runner := &seed.FakeRunner{}
		reconciler := seedHarness(runner)
		workspace := createWorkspace("seeded", seeding())

		first := fetchWorkspace(workspace)
		first.Status.Seed = &joczboxv1alpha1.SeedStatus{
			Repos: []joczboxv1alpha1.SeedRepoStatus{{
				Name: "repo-a", RequestedRevision: "main", Revision: "a982bf9", Result: seed.RepoSeeded,
			}},
		}
		Expect(k8sClient.Status().Update(ctx, first)).To(Succeed())

		reconcileOnce(reconciler, first)

		Expect(runner.Created).To(BeEmpty())
		got := fetchWorkspace(workspace)
		expectCondition(got, joczboxv1alpha1.ConditionSeeded, metav1.ConditionTrue, joczboxv1alpha1.ReasonSeedSkipped)
	})

	It("refuses to start a job without a configured image", func() {
		reconciler := seedHarness(&seed.FakeRunner{})
		reconciler.JobImage = ""
		workspace := createWorkspace("no-image", seeding())

		reconcileOnce(reconciler, workspace)

		got := fetchWorkspace(workspace)
		expectCondition(got, joczboxv1alpha1.ConditionSeeded, metav1.ConditionFalse, joczboxv1alpha1.ReasonSeedFailed)
	})
})
