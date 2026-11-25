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
	"fmt"
	"sync"
	"testing"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	joczboxv1alpha1 "github.com/joczbox/joczbox-operator/api/v1alpha1"
)

// recordingClient records every write that passes through it, including the
// subresource a write targets. Reads are delegated untouched.
type recordingClient struct {
	client.Client

	mu     sync.Mutex
	writes []string
}

func (c *recordingClient) record(entry string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.writes = append(c.writes, entry)
}

func (c *recordingClient) recorded() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.writes...)
}

func (c *recordingClient) Create(ctx context.Context, obj client.Object, opts ...client.CreateOption) error {
	c.record(fmt.Sprintf("create/%T/%s", obj, obj.GetName()))
	return c.Client.Create(ctx, obj, opts...)
}

func (c *recordingClient) Update(ctx context.Context, obj client.Object, opts ...client.UpdateOption) error {
	c.record(fmt.Sprintf("update/%T/%s", obj, obj.GetName()))
	return c.Client.Update(ctx, obj, opts...)
}

func (c *recordingClient) Patch(ctx context.Context, obj client.Object, patch client.Patch, opts ...client.PatchOption) error {
	c.record(fmt.Sprintf("patch/%T/%s", obj, obj.GetName()))
	return c.Client.Patch(ctx, obj, patch, opts...)
}

func (c *recordingClient) Delete(ctx context.Context, obj client.Object, opts ...client.DeleteOption) error {
	c.record(fmt.Sprintf("delete/%T/%s", obj, obj.GetName()))
	return c.Client.Delete(ctx, obj, opts...)
}

func (c *recordingClient) DeleteAllOf(ctx context.Context, obj client.Object, opts ...client.DeleteAllOfOption) error {
	c.record(fmt.Sprintf("deleteallof/%T", obj))
	return c.Client.DeleteAllOf(ctx, obj, opts...)
}

func (c *recordingClient) Status() client.SubResourceWriter {
	return &recordingSubResource{SubResourceWriter: c.Client.Status(), client: c}
}

type recordingSubResource struct {
	client.SubResourceWriter
	client *recordingClient
}

func (s *recordingSubResource) Create(ctx context.Context, obj client.Object, subResource client.Object, opts ...client.SubResourceCreateOption) error {
	s.client.record(fmt.Sprintf("create/%T/%s/status", obj, obj.GetName()))
	return s.SubResourceWriter.Create(ctx, obj, subResource, opts...)
}

func (s *recordingSubResource) Update(ctx context.Context, obj client.Object, opts ...client.SubResourceUpdateOption) error {
	s.client.record(fmt.Sprintf("update/%T/%s/status", obj, obj.GetName()))
	return s.SubResourceWriter.Update(ctx, obj, opts...)
}

func (s *recordingSubResource) Patch(ctx context.Context, obj client.Object, patch client.Patch, opts ...client.SubResourcePatchOption) error {
	s.client.record(fmt.Sprintf("patch/%T/%s/status", obj, obj.GetName()))
	return s.SubResourceWriter.Patch(ctx, obj, patch, opts...)
}

var _ = Describe("Provable read-only mode (US2)", func() {
	It("writes only the workspace status during a full reconcile", func() {
		workspace := createWorkspace("writes", adopting(adoptedSandbox))
		recorder := &recordingClient{Client: k8sClient}
		reconciler := newTestReconciler(readyGateway())
		reconciler.Client = recorder

		reconcileOnce(reconciler, workspace)
		Expect(recorder.recorded()).To(Equal([]string{
			fmt.Sprintf("update/%T/%s/status", workspace, workspace.Name),
		}), "the only write is the status subresource")

		// A steady workspace produces no further writes at all.
		reconcileOnce(reconciler, workspace)
		Expect(recorder.recorded()).To(HaveLen(1))
	})

	It("removes nothing when the workspace is deleted", func() {
		workspace := createWorkspace("delete-me", adopting(adoptedSandbox))
		reconciler := newTestReconciler(readyGateway())

		reconcileOnce(reconciler, workspace)
		settled := fetchWorkspace(workspace)
		Expect(settled.Finalizers).To(BeEmpty(), "S0 must not add a finalizer")

		Expect(k8sClient.Delete(ctx, settled)).To(Succeed())
		err := k8sClient.Get(ctx, client.ObjectKeyFromObject(workspace), &joczboxv1alpha1.Workspace{})
		Expect(apierrors.IsNotFound(err)).To(BeTrue(), "deletion completes immediately")

		result, err := reconciler.Reconcile(ctx, reconcile.Request{
			NamespacedName: types.NamespacedName{Namespace: workspace.Namespace, Name: workspace.Name},
		})
		Expect(err).NotTo(HaveOccurred())
		Expect(result).To(Equal(reconcile.Result{}), "reconciling a deleted workspace is a no-op")
	})

	It("starts without a gateway and reports it instead of crash-looping", func() {
		workspace := createWorkspace("no-gateway", adopting(adoptedSandbox))
		reconciler := newTestReconciler(nil)

		result := reconcileOnce(reconciler, workspace)
		Expect(result.RequeueAfter).To(Equal(time.Minute))

		got := fetchWorkspace(workspace)
		expectCondition(got, joczboxv1alpha1.ConditionGatewayReachable, metav1.ConditionFalse, joczboxv1alpha1.ReasonGatewayUnreachable)
		expectCondition(got, joczboxv1alpha1.ConditionValid, metav1.ConditionTrue, joczboxv1alpha1.ReasonValidationSucceeded)
		Expect(got.Status.Phase).To(Equal(joczboxv1alpha1.WorkspacePhasePending))
		Expect(got.Status.Gateway.Reachable).To(BeFalse())
	})
})

func TestReconcilerDefaultsToReadOnlyAndRefusesWrites(t *testing.T) {
	reconciler := NewWorkspaceReconciler(nil, nil)
	if !reconciler.ReadOnly {
		t.Fatal("NewWorkspaceReconciler must default to read-only")
	}
	if reconciler.Resync <= 0 {
		t.Fatal("NewWorkspaceReconciler must default the resync interval")
	}

	reconciler.ReadOnly = false
	_, err := reconciler.Reconcile(context.Background(), reconcile.Request{})
	if !errors.Is(err, ErrWriteModeUnsupported) {
		t.Fatalf("Reconcile error = %v, want ErrWriteModeUnsupported", err)
	}
}
