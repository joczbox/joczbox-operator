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
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	joczboxv1alpha1 "github.com/joczbox/joczbox-operator/api/v1alpha1"
	"github.com/joczbox/joczbox-operator/internal/gateway"
)

var _ = Describe("Write guard (T014)", func() {
	It("refuses to create when writes are disabled", func() {
		gw := readyGateway()
		gw.GetSandboxFn = func(context.Context, string) (gateway.Sandbox, error) {
			return gateway.Sandbox{}, gateway.ErrNotFound
		}

		workspace := createWorkspace("no-writes", nil)
		reconciler := newTestReconciler(gw) // no writer installed
		reconcileOnce(reconciler, workspace)

		got := fetchWorkspace(workspace)
		expectCondition(got, joczboxv1alpha1.ConditionDeployed, metav1.ConditionFalse, joczboxv1alpha1.ReasonWritesDisabled)
		expectCondition(got, joczboxv1alpha1.ConditionReady, metav1.ConditionFalse, joczboxv1alpha1.ReasonWritesDisabled)
		Expect(got.Status.Phase).To(Equal(joczboxv1alpha1.WorkspacePhaseDegraded))
	})

	It("adds no finalizer to an owned sandbox when writes are disabled", func() {
		gw := readyGateway()
		gw.GetSandboxFn = func(_ context.Context, name string) (gateway.Sandbox, error) {
			return gateway.Sandbox{Name: name, Phase: "Ready", Labels: map[string]string{
				labelWorkspace: "owned-readonly", labelManagedBy: managedByOperator,
			}}, nil
		}

		workspace := createWorkspace("owned-readonly", nil)
		recorder := &recordingClient{Client: k8sClient}
		reconciler := newTestReconciler(gw) // no writer installed
		reconciler.Client = recorder

		reconcileOnce(reconciler, workspace)

		got := fetchWorkspace(workspace)
		Expect(got.Finalizers).To(BeEmpty(), "a read-only deployment must not write a finalizer it cannot honour")
		Expect(recorder.recorded()).To(HaveLen(1))
		Expect(recorder.recorded()[0]).To(ContainSubstring("/status"))
	})

	It("writes only the status when it refuses", func() {
		gw := readyGateway()
		gw.GetSandboxFn = func(context.Context, string) (gateway.Sandbox, error) {
			return gateway.Sandbox{}, gateway.ErrNotFound
		}

		workspace := createWorkspace("no-writes-audit", nil)
		recorder := &recordingClient{Client: k8sClient}
		reconciler := newTestReconciler(gw)
		reconciler.Client = recorder

		reconcileOnce(reconciler, workspace)
		Expect(recorder.recorded()).To(HaveLen(1))
		Expect(recorder.recorded()[0]).To(ContainSubstring("/status"))
	})
})

func TestNewReconcilerHasNoWriterByDefault(t *testing.T) {
	reconciler := NewWorkspaceReconciler(nil, nil)
	if reconciler.writerAdapter() != nil {
		t.Fatal("a new reconciler must not have a write adapter")
	}
}
