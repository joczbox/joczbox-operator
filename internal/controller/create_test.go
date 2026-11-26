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
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	joczboxv1alpha1 "github.com/joczbox/joczbox-operator/api/v1alpha1"
	"github.com/joczbox/joczbox-operator/internal/gateway"
)

// Both tests in this file exercise the create and adopt paths against a fake
// Writer: the cluster is real (envtest), the gateway is not.
const (
	testDigest      = "quay.io/acme/joczbox-image@sha256:0123456789abcdef"
	testBaseDomain  = "gw.example"
	testPolicyDoc   = "version: 1\nfilesystem_policy:\n  include_workdir: true\n  read_only:\n    - /bin\n"
	testRuntimeName = "acme-runtime"
)

// createHarness keeps gateway state that changes as the operator creates.
type createHarness struct {
	gw        *gateway.Fake
	writer    *gateway.FakeWriter
	routes    *fakeRouteApplier
	sandboxes map[string]gateway.Sandbox
}

func newCreateHarness() *createHarness {
	harness := &createHarness{
		gw:        readyGateway(),
		writer:    &gateway.FakeWriter{},
		routes:    &fakeRouteApplier{},
		sandboxes: map[string]gateway.Sandbox{},
	}
	harness.gw.GetSandboxFn = func(_ context.Context, name string) (gateway.Sandbox, error) {
		if sandbox, ok := harness.sandboxes[name]; ok {
			return sandbox, nil
		}
		return gateway.Sandbox{}, gateway.ErrNotFound
	}
	harness.writer.CreateFn = func(_ context.Context, name string, spec gateway.CreateSpec) (gateway.Sandbox, error) {
		sandbox := gateway.Sandbox{Name: name, Phase: "Provisioning", Labels: spec.Labels}
		harness.sandboxes[name] = sandbox
		return sandbox, nil
	}
	return harness
}

func (h *createHarness) reconciler() *WorkspaceReconciler {
	reconciler := NewWorkspaceReconciler(k8sClient, k8sClient.Scheme())
	reconciler.GatewayName = gatewayRecord.Name
	reconciler.UseAdapters(nil, h.gw, gatewayRecord)
	reconciler.UseWriter(h.writer)
	reconciler.Routes = h.routes
	reconciler.Resync = time.Minute
	return reconciler
}

// ensurePolicyProfile installs the profile the create path reads. It is created
// once for the whole suite; the create path never mutates it.
func ensurePolicyProfile() {
	profile := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: DefaultPolicyProfile, Namespace: testNamespace},
		Data:       map[string]string{policyKey: testPolicyDoc},
	}
	err := k8sClient.Create(ctx, profile)
	if err != nil && !apierrors.IsAlreadyExists(err) {
		ExpectWithOffset(1, err).NotTo(HaveOccurred())
	}
}

// creating declares a workspace the operator must create a sandbox for.
func creating() func(*joczboxv1alpha1.Workspace) {
	return func(workspace *joczboxv1alpha1.Workspace) {
		workspace.Spec.Image.Digest = testDigest
		workspace.Spec.Exposure = joczboxv1alpha1.Exposure{
			Mode:       joczboxv1alpha1.ExposureModeService,
			Port:       15000,
			BaseDomain: testBaseDomain,
		}
		workspace.Spec.Secrets.Runtime = testRuntimeName
		DeferCleanup(func() {
			cleanupObject(ctx, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: testRuntimeName, Namespace: testNamespace}})
			cleanupObject(ctx, &rbacv1.RoleBinding{ObjectMeta: metav1.ObjectMeta{
				Name: workspace.Name + "-image-puller", Namespace: testNamespace,
			}})
		})
	}
}

// cleanupObject deletes a created object, ignoring a missing one.
func cleanupObject(ctx context.Context, object client.Object) {
	err := k8sClient.Delete(ctx, object)
	if err != nil && !apierrors.IsNotFound(err) {
		ExpectWithOffset(2, err).NotTo(HaveOccurred())
	}
}

var _ = Describe("Sandbox creation (US1)", func() {
	BeforeEach(func() {
		ensurePolicyProfile()
	})

	It("creates a sandbox from an empty pin with image, policy and ownership", func() {
		harness := newCreateHarness()
		workspace := createWorkspace("fresh", creating())

		reconcileOnce(harness.reconciler(), workspace)

		created, deleted := harness.writer.Snapshot()
		Expect(deleted).To(BeEmpty())
		Expect(created).To(HaveLen(1))
		spec := created[0].Spec
		Expect(created[0].Name).To(Equal("fresh"))
		Expect(spec.Image).To(Equal(testDigest))
		Expect(spec.Command).To(Equal([]string{sandboxEntrypoint}))
		Expect(spec.RestartPolicy).To(Equal(gateway.RestartNever))
		Expect(spec.Policy).NotTo(BeNil())
		Expect(spec.Policy.Version).To(Equal(uint32(1)))
		Expect(spec.Labels).To(HaveKeyWithValue(labelWorkspace, "fresh"))
		Expect(spec.Labels).To(HaveKeyWithValue(labelManagedBy, managedByOperator))
		Expect(spec.Environment).To(HaveKey(keyServerPassword))
		Expect(spec.Environment).To(HaveKeyWithValue(keyPairURL, "https://default--fresh--svc.gw.example/"))
		Expect(spec.Environment).To(HaveKeyWithValue(keyWebOrigin, "https://default--fresh--web.gw.example"))
		Expect(spec.Environment).NotTo(HaveKey(keyGitHubToken))

		got := fetchWorkspace(workspace)
		Expect(got.Status.SandboxName).To(Equal("fresh"))
		Expect(got.Status.ImageDigest).To(Equal(testDigest))
		expectCondition(got, joczboxv1alpha1.ConditionDeployed, metav1.ConditionTrue, joczboxv1alpha1.ReasonSandboxCreated)
		expectCondition(got, joczboxv1alpha1.ConditionReady, metav1.ConditionFalse, "")
		Expect(got.Status.Phase).To(Equal(joczboxv1alpha1.WorkspacePhasePending))

		// The password lives in a Secret and is the value passed at create.
		secret := &corev1.Secret{}
		Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: testNamespace, Name: testRuntimeName}, secret)).To(Succeed())
		Expect(string(secret.Data[keyServerPassword])).To(Equal(spec.Environment[keyServerPassword]))
		Expect(string(secret.Data[keyServerPassword])).NotTo(BeEmpty())

		// The sandbox service account may pull from the image namespace.
		binding := &rbacv1.RoleBinding{}
		Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: testNamespace, Name: "fresh-image-puller"}, binding)).To(Succeed())
		Expect(binding.RoleRef.Name).To(Equal("system:image-puller"))
		Expect(binding.Subjects).To(HaveLen(1))
		Expect(binding.Subjects[0].Namespace).To(Equal(gatewayRecord.Namespace + "-" + gateway.Workspace))
		Expect(binding.Subjects[0].Name).To(Equal("openshell-gateway-sandbox"))
	})

	It("adopts a pinned sandbox without creating anything", func() {
		harness := newCreateHarness()
		harness.sandboxes[adoptedSandbox] = gateway.Sandbox{Name: adoptedSandbox, Phase: "Ready", PolicyVersion: 3}
		workspace := createWorkspace("adopter", adopting(adoptedSandbox))

		reconcileOnce(harness.reconciler(), workspace)

		created, _ := harness.writer.Snapshot()
		Expect(created).To(BeEmpty())
		got := fetchWorkspace(workspace)
		expectCondition(got, joczboxv1alpha1.ConditionDeployed, metav1.ConditionTrue, joczboxv1alpha1.ReasonSandboxAdopted)
		expectCondition(got, joczboxv1alpha1.ConditionReady, metav1.ConditionTrue, joczboxv1alpha1.ReasonReconciled)
		Expect(got.Status.SandboxName).To(Equal(adoptedSandbox))
		Expect(got.Status.ImageDigest).To(BeEmpty(), "an adopted sandbox's image was not chosen by the operator")
	})

	It("errors on a set pin that names nothing and never creates", func() {
		harness := newCreateHarness()
		workspace := createWorkspace("pinned-gone", adopting("joczbox-gone"))

		reconcileOnce(harness.reconciler(), workspace)

		created, _ := harness.writer.Snapshot()
		Expect(created).To(BeEmpty())
		got := fetchWorkspace(workspace)
		expectCondition(got, joczboxv1alpha1.ConditionDeployed, metav1.ConditionFalse, joczboxv1alpha1.ReasonSandboxNotFound)
		Expect(got.Status.Phase).To(Equal(joczboxv1alpha1.WorkspacePhaseDegraded))
	})

	It("refuses a same-name sandbox it does not own", func() {
		harness := newCreateHarness()
		harness.sandboxes["foreign"] = gateway.Sandbox{
			Name:   "foreign",
			Phase:  "Ready",
			Labels: map[string]string{labelWorkspace: "someone-else"},
		}
		workspace := createWorkspace("foreign", creating())

		reconcileOnce(harness.reconciler(), workspace)

		created, _ := harness.writer.Snapshot()
		Expect(created).To(BeEmpty())
		got := fetchWorkspace(workspace)
		expectCondition(got, joczboxv1alpha1.ConditionDeployed, metav1.ConditionFalse, joczboxv1alpha1.ReasonSandboxCollision)
		expectCondition(got, joczboxv1alpha1.ConditionReady, metav1.ConditionFalse, joczboxv1alpha1.ReasonSandboxCollision)
		Expect(got.Status.Phase).To(Equal(joczboxv1alpha1.WorkspacePhaseDegraded))
	})

	It("refuses an unmarked same-name sandbox when the pin is empty", func() {
		harness := newCreateHarness()
		harness.sandboxes["unmarked"] = gateway.Sandbox{Name: "unmarked", Phase: "Ready"}
		workspace := createWorkspace("unmarked", creating())

		reconcileOnce(harness.reconciler(), workspace)

		created, _ := harness.writer.Snapshot()
		Expect(created).To(BeEmpty())
		expectCondition(fetchWorkspace(workspace), joczboxv1alpha1.ConditionDeployed,
			metav1.ConditionFalse, joczboxv1alpha1.ReasonSandboxCollision)
	})

	It("does not create twice and does not recreate on an unrelated edit", func() {
		harness := newCreateHarness()
		workspace := createWorkspace("steady-create", creating())
		reconciler := harness.reconciler()

		reconcileOnce(reconciler, workspace)
		reconcileOnce(reconciler, workspace)
		created, _ := harness.writer.Snapshot()
		Expect(created).To(HaveLen(1), "a second reconcile must observe the sandbox it created")

		// An unrelated spec change must not disturb the running sandbox.
		latest := fetchWorkspace(workspace)
		latest.Spec.Org = "github.com/steady-create-renamed"
		Expect(k8sClient.Update(ctx, latest)).To(Succeed())
		reconcileOnce(reconciler, latest)
		created, _ = harness.writer.Snapshot()
		Expect(created).To(HaveLen(1))
	})

	It("reports a referenced GitHub Secret that is missing without blocking", func() {
		harness := newCreateHarness()
		workspace := createWorkspace("gh-missing", func(workspace *joczboxv1alpha1.Workspace) {
			creating()(workspace)
			workspace.Spec.Secrets.GitHub = "does-not-exist"
		})

		reconcileOnce(harness.reconciler(), workspace)

		created, _ := harness.writer.Snapshot()
		Expect(created).To(HaveLen(1))
		Expect(created[0].Spec.Environment).NotTo(HaveKey(keyGitHubToken))
		got := fetchWorkspace(workspace)
		expectCondition(got, joczboxv1alpha1.ConditionValid, metav1.ConditionTrue, joczboxv1alpha1.ReasonCredentialsIncomplete)
		expectCondition(got, joczboxv1alpha1.ConditionDeployed, metav1.ConditionTrue, joczboxv1alpha1.ReasonSandboxCreated)
	})
})
