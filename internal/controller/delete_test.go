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
	"errors"
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	joczboxv1alpha1 "github.com/joczbox/joczbox-operator/api/v1alpha1"
	"github.com/joczbox/joczbox-operator/internal/gateway"
)

func TestDeleteConfirmed(t *testing.T) {
	workspace := testWorkspace()
	if deleteConfirmed(workspace) {
		t.Fatal("an unannotated workspace must not be deletable")
	}
	workspace.Annotations = map[string]string{joczboxv1alpha1.AnnotationConfirmDelete: "another"}
	if deleteConfirmed(workspace) {
		t.Fatal("an annotation naming another workspace must not delete this one")
	}
	workspace.Annotations[joczboxv1alpha1.AnnotationConfirmDelete] = workspace.Name
	if !deleteConfirmed(workspace) {
		t.Fatal("a matching annotation must confirm the delete")
	}
}

// TestFinalizerFailureBlocksTheCreate pins the ordering: the guard must be
// persisted before any sandbox exists, otherwise a crash orphans the sandbox.
func TestFinalizerFailureBlocksTheCreate(t *testing.T) {
	workspace := exposureWorkspace()
	workspace.Spec.Image.Digest = testDigest
	reconciler, writer := unitCreateReconciler(t, workspace, interceptor.Funcs{
		Update: func(ctx context.Context, underlying client.WithWatch, obj client.Object, opts ...client.UpdateOption) error {
			if _, ok := obj.(*joczboxv1alpha1.Workspace); ok {
				return errors.New("apiserver said no")
			}
			return underlying.Update(ctx, obj, opts...)
		},
	})
	result, err := reconciler.createSandbox(context.Background(), workspace, hypershellGateway(), 1)
	if err != nil {
		t.Fatalf("createSandbox: %v", err)
	}
	if result.RequeueAfter == 0 {
		t.Fatal("a finalizer write failure must retry")
	}
	if created, _ := writer.Snapshot(); len(created) != 0 {
		t.Fatalf("created %d sandboxes before the finalizer was persisted", len(created))
	}
	if controllerutil.ContainsFinalizer(workspace, FinalizerName) == false {
		t.Fatal("the in-memory workspace should carry the intended finalizer")
	}
}

var _ = Describe("Workspace deletion (US4)", func() {
	BeforeEach(func() {
		ensurePolicyProfile()
	})

	// createdWorkspace runs the create path so the finalizer exists, then makes
	// the sandbox ready so the workspace is fully deployed.
	createdWorkspace := func(harness *createHarness, name string) *joczboxv1alpha1.Workspace {
		workspace := createWorkspace(name, creating())
		reconciler := harness.reconciler()
		reconcileOnce(reconciler, workspace)
		harness.sandboxes[name] = gateway.Sandbox{
			Name: name, Phase: "Ready",
			Labels: map[string]string{labelWorkspace: name, labelManagedBy: managedByOperator},
		}
		reconcileOnce(reconciler, fetchWorkspace(workspace))
		return workspace
	}

	It("refuses to delete without confirmation and changes nothing", func() {
		harness := newCreateHarness()
		workspace := createdWorkspace(harness, "guarded")
		reconciler := harness.reconciler()
		reconciler.GatewayBaseDomain = testBaseDomain

		Expect(k8sClient.Delete(ctx, workspace)).To(Succeed())
		reconcileOnce(reconciler, workspace)

		latest := &joczboxv1alpha1.Workspace{}
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(workspace), latest)).To(Succeed(), "the finalizer must hold the resource")
		Expect(latest.DeletionTimestamp).NotTo(BeNil())
		Expect(controllerutil.ContainsFinalizer(latest, FinalizerName)).To(BeTrue())
		expectCondition(latest, joczboxv1alpha1.ConditionReady, metav1.ConditionFalse, joczboxv1alpha1.ReasonDeleteConfirmation)

		Expect(harness.writer.Deleted).To(BeEmpty())
		Expect(harness.routes.Deleted).To(BeEmpty())
		Expect(harness.sandboxes).To(HaveKey("guarded"))
	})

	It("deletes on confirmation once the sandbox is verified gone", func() {
		harness := newCreateHarness()
		workspace := createdWorkspace(harness, "removable")
		harness.writer.DeleteFn = func(_ context.Context, name string) error {
			delete(harness.sandboxes, name)
			return nil
		}
		reconciler := harness.reconciler()
		reconciler.GatewayBaseDomain = testBaseDomain

		latest := fetchWorkspace(workspace)
		latest.Annotations = map[string]string{joczboxv1alpha1.AnnotationConfirmDelete: "removable"}
		Expect(k8sClient.Update(ctx, latest)).To(Succeed())
		Expect(k8sClient.Delete(ctx, latest)).To(Succeed())

		reconcileOnce(reconciler, latest)

		Expect(harness.writer.Deleted).To(ContainElement("removable"))
		Expect(harness.routes.Deleted).To(ConsistOf(
			"HTTPRoute/"+gatewayRecord.Namespace+"/default--removable--svc",
			"BackendTrafficPolicy/"+gatewayRecord.Namespace+"/default--removable--svc-streaming",
		))
		gone := &joczboxv1alpha1.Workspace{}
		err := k8sClient.Get(ctx, client.ObjectKeyFromObject(workspace), gone)
		Expect(apierrors.IsNotFound(err)).To(BeTrue(), "the resource must be released after verified deletion, got %v", err)
	})

	It("deletes the short-lived publish sandbox before releasing", func() {
		harness := newCreateHarness()
		workspace := createdWorkspace(harness, "published-away")
		harness.sandboxes["pub-abc123"] = gateway.Sandbox{Name: "pub-abc123", Phase: "Ready"}
		harness.writer.DeleteFn = func(_ context.Context, name string) error {
			delete(harness.sandboxes, name)
			return nil
		}
		reconciler := harness.reconciler()
		reconciler.GatewayBaseDomain = testBaseDomain

		latest := fetchWorkspace(workspace)
		latest.Status.Publish = &joczboxv1alpha1.PublishStatus{
			Request: "repo-a:opsx/add-x", Phase: publishPhaseSucceeded, SandboxName: "pub-abc123",
		}
		Expect(k8sClient.Status().Update(ctx, latest)).To(Succeed())
		latest.Annotations = map[string]string{joczboxv1alpha1.AnnotationConfirmDelete: "published-away"}
		Expect(k8sClient.Update(ctx, latest)).To(Succeed())
		Expect(k8sClient.Delete(ctx, latest)).To(Succeed())

		reconcileOnce(reconciler, latest)

		Expect(harness.writer.Deleted).To(ContainElements("published-away", "pub-abc123"))
		Expect(harness.sandboxes).NotTo(HaveKey("pub-abc123"), "the publish sandbox must not be orphaned")
		gone := &joczboxv1alpha1.Workspace{}
		err := k8sClient.Get(ctx, client.ObjectKeyFromObject(workspace), gone)
		Expect(apierrors.IsNotFound(err)).To(BeTrue(), "the resource must be released, got %v", err)
	})

	It("retries and verifies when the delete times out while completing", func() {
		harness := newCreateHarness()
		workspace := createdWorkspace(harness, "slow-delete")
		attempts := 0
		harness.writer.DeleteFn = func(_ context.Context, name string) error {
			attempts++
			if attempts == 1 {
				return gateway.ErrUnavailable
			}
			delete(harness.sandboxes, name)
			return nil
		}
		reconciler := harness.reconciler()

		latest := fetchWorkspace(workspace)
		latest.Annotations = map[string]string{joczboxv1alpha1.AnnotationConfirmDelete: "slow-delete"}
		Expect(k8sClient.Update(ctx, latest)).To(Succeed())
		Expect(k8sClient.Delete(ctx, latest)).To(Succeed())

		result := reconcileOnce(reconciler, latest)
		Expect(result.RequeueAfter).To(Equal(deleteRetryDelay))
		held := &joczboxv1alpha1.Workspace{}
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(workspace), held)).To(Succeed())
		expectCondition(held, joczboxv1alpha1.ConditionReady, metav1.ConditionFalse, joczboxv1alpha1.ReasonSandboxTerminating)

		reconcileOnce(reconciler, held)
		Expect(attempts).To(Equal(2), "the first call timed out; the retry must happen")
		Expect(harness.sandboxes).NotTo(HaveKey("slow-delete"))
		gone := &joczboxv1alpha1.Workspace{}
		Expect(apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKeyFromObject(workspace), gone))).To(BeTrue())
	})

	It("refuses to delete a sandbox it does not own", func() {
		harness := newCreateHarness()
		workspace := createdWorkspace(harness, "not-mine")
		harness.sandboxes["not-mine"] = gateway.Sandbox{
			Name: "not-mine", Phase: "Ready",
			Labels: map[string]string{labelWorkspace: "someone-else"},
		}
		reconciler := harness.reconciler()

		latest := fetchWorkspace(workspace)
		latest.Annotations = map[string]string{joczboxv1alpha1.AnnotationConfirmDelete: "not-mine"}
		Expect(k8sClient.Update(ctx, latest)).To(Succeed())
		Expect(k8sClient.Delete(ctx, latest)).To(Succeed())

		reconcileOnce(reconciler, latest)

		Expect(harness.writer.Deleted).To(BeEmpty())
		held := &joczboxv1alpha1.Workspace{}
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(workspace), held)).To(Succeed())
		expectCondition(held, joczboxv1alpha1.ConditionReady, metav1.ConditionFalse, joczboxv1alpha1.ReasonSandboxCollision)
	})

	It("adds the finalizer to an owned sandbox that predates it", func() {
		harness := newCreateHarness()
		harness.sandboxes["legacy"] = gateway.Sandbox{
			Name: "legacy", Phase: "Ready",
			Labels: map[string]string{labelWorkspace: "legacy", labelManagedBy: managedByOperator},
		}
		workspace := createWorkspace("legacy", creating())

		reconcileOnce(harness.reconciler(), workspace)

		latest := fetchWorkspace(workspace)
		Expect(controllerutil.ContainsFinalizer(latest, FinalizerName)).To(BeTrue())
		Expect(harness.writer.Created).To(BeEmpty(), "the sandbox already existed")
	})

	It("adds no finalizer to an adopted workspace and leaves its sandbox alone", func() {
		harness := newCreateHarness()
		harness.sandboxes["adopted-x"] = gateway.Sandbox{Name: "adopted-x", Phase: "Ready"}
		workspace := createWorkspace("adopted-x", adopting("adopted-x"))

		reconcileOnce(harness.reconciler(), workspace)

		latest := fetchWorkspace(workspace)
		Expect(controllerutil.ContainsFinalizer(latest, FinalizerName)).To(BeFalse(),
			"the operator never created this sandbox, so it must not gate its deletion")

		Expect(k8sClient.Delete(ctx, latest)).To(Succeed())
		gone := &joczboxv1alpha1.Workspace{}
		Expect(apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKeyFromObject(workspace), gone))).To(BeTrue())
		Expect(harness.writer.Deleted).To(BeEmpty())
		Expect(harness.sandboxes).To(HaveKey("adopted-x"))
	})

	It("removes the pairing Secret and the pull grant before releasing the resource", func() {
		harness := newCreateHarness()
		harness.writer.DeleteFn = func(_ context.Context, name string) error {
			delete(harness.sandboxes, name)
			return nil
		}
		harness.writer.ExecFn = func(context.Context, string, []string) (string, error) {
			return "https://default--cleaned--svc.gw.example/pair?token=x", nil
		}
		workspace := createdWorkspace(harness, "cleaned")
		reconciler := harness.reconciler()
		reconciler.GatewayBaseDomain = testBaseDomain
		reconcileOnce(reconciler, fetchWorkspace(workspace))

		secretKey := types.NamespacedName{Namespace: testNamespace, Name: PairingSecretPrefix + "cleaned"}
		grantKey := types.NamespacedName{Namespace: testNamespace, Name: "cleaned-image-puller"}
		Expect(k8sClient.Get(ctx, secretKey, &corev1.Secret{})).To(Succeed())
		Expect(k8sClient.Get(ctx, grantKey, &rbacv1.RoleBinding{})).To(Succeed())

		latest := fetchWorkspace(workspace)
		latest.Annotations = map[string]string{joczboxv1alpha1.AnnotationConfirmDelete: "cleaned"}
		Expect(k8sClient.Update(ctx, latest)).To(Succeed())
		Expect(k8sClient.Delete(ctx, latest)).To(Succeed())
		reconcileOnce(reconciler, latest)

		Expect(apierrors.IsNotFound(k8sClient.Get(ctx, secretKey, &corev1.Secret{}))).To(BeTrue(),
			"the pairing Secret must be removed with the workspace")
		Expect(apierrors.IsNotFound(k8sClient.Get(ctx, grantKey, &rbacv1.RoleBinding{}))).To(BeTrue(),
			"the pull grant must be removed with the workspace")
	})
})

// deleteUnitReconciler builds a confirmed, finalizer-guarded workspace over a
// fake client with a gateway whose sandbox can disappear.
func deleteUnitReconciler(t *testing.T, funcs interceptor.Funcs) (*WorkspaceReconciler, *gateway.FakeWriter, *gateway.Fake, *joczboxv1alpha1.Workspace) {
	t.Helper()
	workspace := testWorkspace()
	workspace.Status.SandboxName = "acme"
	controllerutil.AddFinalizer(workspace, FinalizerName)
	workspace.Annotations = map[string]string{joczboxv1alpha1.AnnotationConfirmDelete: workspace.Name}

	scheme := unitScheme(t)
	reader := fake.NewClientBuilder().WithScheme(scheme).WithObjects(workspace).WithInterceptorFuncs(funcs).Build()
	reconciler := NewWorkspaceReconciler(reader, scheme)

	sandboxes := map[string]gateway.Sandbox{
		"acme": {Name: "acme", Phase: "Ready", Labels: map[string]string{
			labelWorkspace: workspace.Name, labelManagedBy: managedByOperator,
		}},
	}
	gw := &gateway.Fake{GetSandboxFn: func(_ context.Context, name string) (gateway.Sandbox, error) {
		if sandbox, ok := sandboxes[name]; ok {
			return sandbox, nil
		}
		return gateway.Sandbox{}, gateway.ErrNotFound
	}}
	writer := &gateway.FakeWriter{DeleteFn: func(_ context.Context, name string) error {
		delete(sandboxes, name)
		return nil
	}}
	reconciler.UseAdapters(nil, gw, hypershellGateway())
	reconciler.UseWriter(writer)
	reconciler.Routes = &fakeRouteApplier{}
	return reconciler, writer, gw, workspace
}

func TestReconcileDeleteFailureBranches(t *testing.T) {
	expectReason := func(t *testing.T, workspace *joczboxv1alpha1.Workspace, reason string) {
		t.Helper()
		condition := conditionAt(workspace, joczboxv1alpha1.ConditionReady)
		if condition == nil || condition.Reason != reason {
			t.Fatalf("Ready = %+v, want reason %s", condition, reason)
		}
	}

	t.Run("a disabled write path keeps the finalizer", func(t *testing.T) {
		reconciler, _, _, workspace := deleteUnitReconciler(t, interceptor.Funcs{})
		reconciler.UseWriter(nil)
		result, err := reconciler.reconcileDelete(context.Background(), workspace)
		if err != nil {
			t.Fatalf("reconcileDelete: %v", err)
		}
		if result.RequeueAfter == 0 {
			t.Fatal("a blocked delete must retry")
		}
		expectReason(t, workspace, joczboxv1alpha1.ReasonWritesDisabled)
		if !controllerutil.ContainsFinalizer(workspace, FinalizerName) {
			t.Fatal("the finalizer was released without deleting the sandbox")
		}
	})

	t.Run("no gateway client blocks the delete", func(t *testing.T) {
		seeded, _, _, workspace := deleteUnitReconciler(t, interceptor.Funcs{})
		reconciler := NewWorkspaceReconciler(seeded.Client, seeded.Scheme)
		reconciler.UseWriter(&gateway.FakeWriter{})
		reconciler.UseAdapters(nil, nil, hypershellGateway())
		if _, err := reconciler.reconcileDelete(context.Background(), workspace); err != nil {
			t.Fatalf("reconcileDelete: %v", err)
		}
		expectReason(t, workspace, joczboxv1alpha1.ReasonGatewayUnreachable)
	})

	t.Run("a missing service on withdraw is not a failure", func(t *testing.T) {
		reconciler, writer, _, workspace := deleteUnitReconciler(t, interceptor.Funcs{})
		writer.UnexposeFn = func(context.Context, string, string) error { return gateway.ErrNotFound }
		if _, err := reconciler.reconcileDelete(context.Background(), workspace); err != nil {
			t.Fatalf("reconcileDelete: %v", err)
		}
		if controllerutil.ContainsFinalizer(workspace, FinalizerName) {
			t.Fatal("the deletion must proceed when the sandbox is already gone")
		}
	})

	t.Run("a withdraw failure is a delete failure", func(t *testing.T) {
		reconciler, writer, _, workspace := deleteUnitReconciler(t, interceptor.Funcs{})
		writer.UnexposeFn = func(context.Context, string, string) error { return gateway.ErrInvalid }
		if _, err := reconciler.reconcileDelete(context.Background(), workspace); err != nil {
			t.Fatalf("reconcileDelete: %v", err)
		}
		expectReason(t, workspace, joczboxv1alpha1.ReasonDeleteFailed)
	})

	t.Run("a gateway failure while withdrawing reports reachability", func(t *testing.T) {
		reconciler, writer, _, workspace := deleteUnitReconciler(t, interceptor.Funcs{})
		writer.UnexposeFn = func(context.Context, string, string) error { return gateway.ErrUnavailable }
		if _, err := reconciler.reconcileDelete(context.Background(), workspace); err != nil {
			t.Fatalf("reconcileDelete: %v", err)
		}
		// Gateway outages are reported on GatewayReachable, not Ready.
		condition := conditionAt(workspace, joczboxv1alpha1.ConditionGatewayReachable)
		if condition == nil || condition.Reason != joczboxv1alpha1.ReasonGatewayUnreachable {
			t.Fatalf("GatewayReachable = %+v", condition)
		}
	})

	t.Run("a read failure is a delete failure", func(t *testing.T) {
		reconciler, _, gw, workspace := deleteUnitReconciler(t, interceptor.Funcs{})
		gw.GetSandboxFn = func(context.Context, string) (gateway.Sandbox, error) {
			return gateway.Sandbox{}, gateway.ErrInvalid
		}
		if _, err := reconciler.reconcileDelete(context.Background(), workspace); err != nil {
			t.Fatalf("reconcileDelete: %v", err)
		}
		expectReason(t, workspace, joczboxv1alpha1.ReasonDeleteFailed)
	})

	t.Run("a delete failure is a delete failure", func(t *testing.T) {
		reconciler, writer, _, workspace := deleteUnitReconciler(t, interceptor.Funcs{})
		writer.DeleteFn = func(context.Context, string) error { return gateway.ErrInvalid }
		if _, err := reconciler.reconcileDelete(context.Background(), workspace); err != nil {
			t.Fatalf("reconcileDelete: %v", err)
		}
		expectReason(t, workspace, joczboxv1alpha1.ReasonDeleteFailed)
	})

	t.Run("a route failure is a delete failure", func(t *testing.T) {
		reconciler, _, _, workspace := deleteUnitReconciler(t, interceptor.Funcs{})
		reconciler.Routes = &fakeRouteApplier{DeleteFn: func(context.Context, schema.GroupVersionKind, string, string) error {
			return errors.New("forbidden")
		}}
		if _, err := reconciler.reconcileDelete(context.Background(), workspace); err != nil {
			t.Fatalf("reconcileDelete: %v", err)
		}
		expectReason(t, workspace, joczboxv1alpha1.ReasonDeleteFailed)
	})

	t.Run("a dependent delete failure is a delete failure", func(t *testing.T) {
		reconciler, _, _, workspace := deleteUnitReconciler(t, interceptor.Funcs{
			Delete: func(ctx context.Context, underlying client.WithWatch, obj client.Object, opts ...client.DeleteOption) error {
				if _, ok := obj.(*corev1.Secret); ok {
					return errors.New("forbidden")
				}
				return underlying.Delete(ctx, obj, opts...)
			},
		})
		if _, err := reconciler.reconcileDelete(context.Background(), workspace); err != nil {
			t.Fatalf("reconcileDelete: %v", err)
		}
		expectReason(t, workspace, joczboxv1alpha1.ReasonDeleteFailed)
		if !controllerutil.ContainsFinalizer(workspace, FinalizerName) {
			t.Fatal("the finalizer was released while a dependent could not be deleted")
		}
	})

	t.Run("releasing the finalizer can fail", func(t *testing.T) {
		reconciler, _, _, workspace := deleteUnitReconciler(t, interceptor.Funcs{
			Update: func(ctx context.Context, underlying client.WithWatch, obj client.Object, opts ...client.UpdateOption) error {
				if _, ok := obj.(*joczboxv1alpha1.Workspace); ok {
					return errors.New("apiserver said no")
				}
				return underlying.Update(ctx, obj, opts...)
			},
		})
		if _, err := reconciler.reconcileDelete(context.Background(), workspace); err == nil {
			t.Fatal("a failed finalizer release must be returned")
		}
	})
}
