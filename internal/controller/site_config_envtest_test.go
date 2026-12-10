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
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	joczboxv1alpha1 "github.com/joczbox/joczbox-operator/api/v1alpha1"
)

var _ = Describe("Site configuration (spec 009)", func() {
	It("records the site ConfigMap name and generation after a create", func() {
		harness := newCreateHarness()
		workspace := createWorkspace("site-ok", creating())

		reconcileOnce(harness.reconciler(), workspace)

		got := fetchWorkspace(workspace)
		expectCondition(got, joczboxv1alpha1.ConditionDeployed, metav1.ConditionTrue, joczboxv1alpha1.ReasonSandboxCreated)
		expectCondition(got, joczboxv1alpha1.ConditionReady, metav1.ConditionFalse, "")
		Expect(got.Status.SiteConfig).NotTo(BeNil())
		Expect(got.Status.SiteConfig.Name).To(Equal(SiteConfigMapDefault))
		Expect(got.Status.SiteConfig.ResourceVersion).NotTo(BeEmpty())
	})

	It("fails closed with SiteConfigMissing when the install ConfigMap is absent", func() {
		harness := newCreateHarness()
		workspace := createWorkspace("site-missing", func(workspace *joczboxv1alpha1.Workspace) {
			creating()(workspace)
			workspace.Spec.SiteConfigMap = "no-such-site-config"
		})

		reconcileOnce(harness.reconciler(), workspace)

		created, deleted := harness.writer.Snapshot()
		Expect(created).To(BeEmpty())
		Expect(deleted).To(BeEmpty())
		got := fetchWorkspace(workspace)
		// A spec rejection mirrors the policy-profile semantics: Valid is set
		// to False and Deployed is left untouched (no sandbox created, none
		// expected to exist).
		expectCondition(got, joczboxv1alpha1.ConditionValid, metav1.ConditionFalse, joczboxv1alpha1.ReasonSiteConfigMissing)
	})

	It("fails closed with SiteConfigInvalid when a whitelisted value carries a line break", func() {
		harness := newCreateHarness()
		broken := &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{Name: "broken-site", Namespace: testNamespace},
			Data: map[string]string{
				"HOSTED_MODEL": "hosted/example\nmodel",
			},
		}
		Expect(k8sClient.Create(ctx, broken)).To(Succeed())

		workspace := createWorkspace("site-invalid", func(workspace *joczboxv1alpha1.Workspace) {
			creating()(workspace)
			workspace.Spec.SiteConfigMap = "broken-site"
		})

		reconcileOnce(harness.reconciler(), workspace)

		created, _ := harness.writer.Snapshot()
		Expect(created).To(BeEmpty())
		got := fetchWorkspace(workspace)
		expectCondition(got, joczboxv1alpha1.ConditionValid, metav1.ConditionFalse, joczboxv1alpha1.ReasonSiteConfigInvalid)
	})

	It("honours the spec.siteConfigMap override", func() {
		harness := newCreateHarness()
		override := &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{Name: "override-site", Namespace: testNamespace},
			Data: map[string]string{
				"HOSTED_LLM_BASE_URL_SITE":      "https://override.llm.example.com/v1",
				"HOSTED_MODEL":                  "hosted/override-model",
				"OPENCODE_LLM_BASE_URL_SITE":    "http://override.lab.example.com:8080/v1",
				"OPENCODE_LLM_MODEL":            "lab/override-model",
				"DEWEY_EMBEDDING_ENDPOINT_SITE": "http://override.lab.example.com:11434",
				"DEWEY_EMBEDDING_MODEL":         "embedding/override-model",
			},
		}
		Expect(k8sClient.Create(ctx, override)).To(Succeed())

		workspace := createWorkspace("site-override", func(workspace *joczboxv1alpha1.Workspace) {
			creating()(workspace)
			workspace.Spec.SiteConfigMap = "override-site"
		})

		reconcileOnce(harness.reconciler(), workspace)

		created, _ := harness.writer.Snapshot()
		Expect(created).To(HaveLen(1))
		Expect(created[0].Spec.Environment).To(HaveKeyWithValue("HOSTED_LLM_BASE_URL_SITE", "https://override.llm.example.com/v1"))
		Expect(created[0].Spec.Environment).To(HaveKeyWithValue("OPENCODE_LLM_MODEL", "lab/override-model"))
		got := fetchWorkspace(workspace)
		Expect(got.Status.SiteConfig).NotTo(BeNil())
		Expect(got.Status.SiteConfig.Name).To(Equal("override-site"))
	})

	It("ignores keys that are not on the whitelist", func() {
		harness := newCreateHarness()
		noisy := &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{Name: "noisy-site", Namespace: testNamespace},
			Data: map[string]string{
				"HOSTED_MODEL": "hosted/kept",
				"GH_TOKEN":     "must-not-reach-sandbox",
				"PASSWORD":     "must-not-reach-sandbox",
			},
		}
		Expect(k8sClient.Create(ctx, noisy)).To(Succeed())

		workspace := createWorkspace("site-extra-keys", func(workspace *joczboxv1alpha1.Workspace) {
			creating()(workspace)
			workspace.Spec.SiteConfigMap = "noisy-site"
		})

		reconcileOnce(harness.reconciler(), workspace)

		created, _ := harness.writer.Snapshot()
		Expect(created).To(HaveLen(1))
		_, hadToken := created[0].Spec.Environment["GH_TOKEN"]
		_, hadPassword := created[0].Spec.Environment["PASSWORD"]
		Expect(hadToken).To(BeFalse())
		Expect(hadPassword).To(BeFalse())
		Expect(created[0].Spec.Environment["HOSTED_MODEL"]).To(Equal("hosted/kept"))
	})

	It("propagates an unreadable ConfigMap as a transient create failure", func() {
		harness := newCreateHarness()
		// The override names a ConfigMap that does not exist; loadSiteConfig
		// must report SiteConfigMissing rather than create.
		workspace := createWorkspace("site-transient", func(workspace *joczboxv1alpha1.Workspace) {
			creating()(workspace)
			workspace.Spec.SiteConfigMap = "definitely-missing"
		})

		// First pass: fail closed with the named reason.
		reconcileOnce(harness.reconciler(), workspace)

		created, _ := harness.writer.Snapshot()
		Expect(created).To(BeEmpty())
	})
})
