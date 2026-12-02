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
	"sigs.k8s.io/controller-runtime/pkg/client"

	joczboxv1alpha1 "github.com/joczbox/joczbox-operator/api/v1alpha1"
)

// classOf declares an inference class on a created workspace.
func classOf(class joczboxv1alpha1.InferenceClass) func(*joczboxv1alpha1.Workspace) {
	return func(workspace *joczboxv1alpha1.Workspace) {
		creating()(workspace)
		workspace.Spec.Inference = class
	}
}

var _ = Describe("Inference classes (US1/US2)", func() {
	BeforeEach(func() {
		ensurePolicyProfile()
	})

	DescribeTable("carries exactly the class provider and reports the effective class",
		func(class joczboxv1alpha1.InferenceClass, wantProvider, wantClass, wantReason string) {
			harness := newCreateHarness()
			reconciler := harness.reconciler()
			// Short names: the 19-character sandbox limit is enforced.
			workspace := createWorkspace(shortClassWorkspace(class), classOf(class))

			reconcileOnce(reconciler, workspace)

			created, _ := harness.writer.Snapshot()
			Expect(created).To(HaveLen(1))
			Expect(created[0].Spec.Providers).To(ConsistOf(wantProvider),
				"exactly one inference provider is attached")
			Expect(created[0].Spec.Providers).NotTo(ContainElement(otherProvider(wantProvider)))
			Expect(created[0].Spec.Environment).To(HaveKeyWithValue("JOCZBOX_INFERENCE", modelClass(wantClass)))

			got := fetchWorkspace(workspace)
			Expect(got.Status.Inference).To(Equal(wantClass))
			Expect(got.Status.Providers).To(ConsistOf(wantProvider))
			expectCondition(got, joczboxv1alpha1.ConditionInference, metav1.ConditionTrue, wantReason)
		},
		Entry("local", joczboxv1alpha1.InferenceLocal, ProviderLocalLLM, "local", "InferenceExplicit"),
		Entry("remote", joczboxv1alpha1.InferenceRemote, ProviderRemoteEnmaas, "remote", "InferenceExplicit"),
		Entry("unclassified is local", joczboxv1alpha1.InferenceClass(""), ProviderLocalLLM, "local", "InferenceImplicit"),
	)

	It("refuses a class the installation forbids, without creating anything", func() {
		harness := newCreateHarness()
		reconciler := harness.reconciler()
		reconciler.RequireInference = joczboxv1alpha1.InferenceLocal
		workspace := createWorkspace("inf-lock-out", classOf(joczboxv1alpha1.InferenceRemote))

		reconcileOnce(reconciler, workspace)

		created, _ := harness.writer.Snapshot()
		Expect(created).To(BeEmpty())
		got := fetchWorkspace(workspace)
		expectCondition(got, joczboxv1alpha1.ConditionValid, metav1.ConditionFalse, joczboxv1alpha1.ReasonInferenceForbidden)
	})

	It("accepts an unclassified workspace under a local lock", func() {
		harness := newCreateHarness()
		reconciler := harness.reconciler()
		reconciler.RequireInference = joczboxv1alpha1.InferenceLocal
		workspace := createWorkspace("inf-lock-loc", classOf(""))

		reconcileOnce(reconciler, workspace)

		created, _ := harness.writer.Snapshot()
		Expect(created).To(HaveLen(1))
		Expect(created[0].Spec.Providers).To(ConsistOf(ProviderLocalLLM))
	})

	It("refuses an unclassified workspace under a remote lock", func() {
		harness := newCreateHarness()
		reconciler := harness.reconciler()
		reconciler.RequireInference = joczboxv1alpha1.InferenceRemote
		workspace := createWorkspace("inf-lock-rem", classOf(""))

		reconcileOnce(reconciler, workspace)

		created, _ := harness.writer.Snapshot()
		Expect(created).To(BeEmpty())
		got := fetchWorkspace(workspace)
		expectCondition(got, joczboxv1alpha1.ConditionValid, metav1.ConditionFalse, joczboxv1alpha1.ReasonInferenceForbidden)
	})

	It("refuses a class whose provider the installation does not allow", func() {
		harness := newCreateHarness()
		reconciler := harness.reconciler()
		reconciler.AllowedInferenceProviders = []string{ProviderRemoteEnmaas}
		workspace := createWorkspace("inf-not-allowed", classOf(joczboxv1alpha1.InferenceLocal))

		reconcileOnce(reconciler, workspace)

		created, _ := harness.writer.Snapshot()
		Expect(created).To(BeEmpty())
		got := fetchWorkspace(workspace)
		expectCondition(got, joczboxv1alpha1.ConditionValid, metav1.ConditionFalse, joczboxv1alpha1.ReasonProviderNotAllowed)
	})

	It("refuses an inference provider named in spec.providers", func() {
		harness := newCreateHarness()
		reconciler := harness.reconciler()
		workspace := createWorkspace("inf-two-prov", func(workspace *joczboxv1alpha1.Workspace) {
			creating()(workspace)
			workspace.Spec.Providers = []string{ProviderRemoteEnmaas}
		})

		reconcileOnce(reconciler, workspace)

		created, _ := harness.writer.Snapshot()
		Expect(created).To(BeEmpty())
		got := fetchWorkspace(workspace)
		expectCondition(got, joczboxv1alpha1.ConditionValid, metav1.ConditionFalse, joczboxv1alpha1.ReasonProviderNotAllowed)
	})

	It("refuses a class change on a workspace whose sandbox exists", func() {
		harness := newCreateHarness()
		reconciler := harness.reconciler()
		workspace := createWorkspace("inf-immutable", classOf(joczboxv1alpha1.InferenceLocal))
		reconcileOnce(reconciler, workspace)
		created, _ := harness.writer.Snapshot()
		Expect(created).To(HaveLen(1))

		latest := fetchWorkspace(workspace)
		latest.Spec.Inference = joczboxv1alpha1.InferenceRemote
		Expect(k8sClient.Update(ctx, latest)).To(Succeed())

		reconcileOnce(reconciler, latest)

		created, _ = harness.writer.Snapshot()
		Expect(created).To(HaveLen(1), "the running sandbox is never re-pointed")
		got := fetchWorkspace(workspace)
		expectCondition(got, joczboxv1alpha1.ConditionValid, metav1.ConditionFalse, joczboxv1alpha1.ReasonInferenceImmutable)
		Expect(got.Status.Inference).To(Equal("local"), "status keeps describing the sandbox that exists")
	})

	It("names the scope in status and in the sandbox environment", func() {
		harness := newCreateHarness()
		reconciler := harness.reconciler()
		reconciler.OpenShellWorkspace = "dev"
		workspace := createWorkspace("inf-scoped", classOf(joczboxv1alpha1.InferenceLocal))

		reconcileOnce(reconciler, workspace)

		created, _ := harness.writer.Snapshot()
		Expect(created).To(HaveLen(1))
		Expect(created[0].Spec.Environment["OPENCODE_PAIR_URL"]).To(ContainSubstring("dev--"),
			"an exposed URL names its environment")

		got := fetchWorkspace(workspace)
		Expect(got.Status.OpenShellWorkspace).To(Equal("dev"))
	})

	It("reports a missing scope before creating anything", func() {
		harness := newCreateHarness()
		harness.gw.WorkspaceExistsFn = func(context.Context, string) (bool, error) { return false, nil }
		reconciler := harness.reconciler()
		reconciler.OpenShellWorkspace = "prod"
		workspace := createWorkspace("inf-no-scope", classOf(joczboxv1alpha1.InferenceLocal))

		reconcileOnce(reconciler, workspace)

		created, _ := harness.writer.Snapshot()
		Expect(created).To(BeEmpty())
		got := fetchWorkspace(workspace)
		expectCondition(got, joczboxv1alpha1.ConditionReady, metav1.ConditionFalse, joczboxv1alpha1.ReasonGatewayScopeMissing)
	})

	It("does not create a sandbox when the class provider is missing", func() {
		harness := newCreateHarness()
		harness.gw.ProviderExistsFn = func(context.Context, string) (bool, error) { return false, nil }
		reconciler := harness.reconciler()
		workspace := createWorkspace("inf-no-provider", classOf(joczboxv1alpha1.InferenceRemote))

		reconcileOnce(reconciler, workspace)

		created, _ := harness.writer.Snapshot()
		Expect(created).To(BeEmpty(), "a missing provider must not produce a half-configured sandbox")
		got := fetchWorkspace(workspace)
		expectCondition(got, joczboxv1alpha1.ConditionReady, metav1.ConditionFalse, joczboxv1alpha1.ReasonProviderMissing)
	})

	It("refuses a workspace name that exceeds the sandbox limit", func() {
		harness := newCreateHarness()
		reconciler := harness.reconciler()
		workspace := createWorkspace("a-very-long-workspace", classOf(joczboxv1alpha1.InferenceLocal))

		reconcileOnce(reconciler, workspace)

		created, _ := harness.writer.Snapshot()
		Expect(created).To(BeEmpty())
		got := fetchWorkspace(workspace)
		expectCondition(got, joczboxv1alpha1.ConditionValid, metav1.ConditionFalse, joczboxv1alpha1.ReasonSandboxNameTooLong)
	})
})

// shortClassWorkspace names a workspace for a class without exceeding the
// sandbox-name limit.
func shortClassWorkspace(class joczboxv1alpha1.InferenceClass) string {
	switch class {
	case joczboxv1alpha1.InferenceRemote:
		return "inf-remote"
	case joczboxv1alpha1.InferenceLocal:
		return "inf-local"
	default:
		return "inf-unset"
	}
}

// otherProvider returns the inference provider the class does not use.
func otherProvider(provider string) string {
	if provider == ProviderLocalLLM {
		return ProviderRemoteEnmaas
	}
	return ProviderLocalLLM
}

// modelClass maps a status class to the value the image receives.
func modelClass(class string) string {
	if class == "remote" {
		return "remote"
	}
	return "local"
}

// keep the imports honest if the file grows.
var _ client.Object = &joczboxv1alpha1.Workspace{}
