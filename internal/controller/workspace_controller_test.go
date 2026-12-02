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
	"reflect"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	joczboxv1alpha1 "github.com/joczbox/joczbox-operator/api/v1alpha1"
	"github.com/joczbox/joczbox-operator/internal/gateway"
	"github.com/joczbox/joczbox-operator/internal/hypershell"
)

const (
	adoptedSandbox = "sandbox-1"
	gatewayVersion = "0.1.10"
	gatewayURL     = "https://gateway.example"
	serviceURL     = "https://default--sandbox-1--svc.gw.example.com/"
)

// readyGateway reports a healthy gateway with the adopted sandbox.
func readyGateway() *gateway.Fake {
	return &gateway.Fake{
		StatusFn: func(context.Context) (gateway.Status, error) {
			return gateway.Status{Version: gatewayVersion, Reachable: true, AuthMode: "oidc"}, nil
		},
		GetSandboxFn: func(_ context.Context, name string) (gateway.Sandbox, error) {
			return gateway.Sandbox{Name: name, Phase: "Ready", PolicyVersion: 12}, nil
		},
		ListServicesFn: func(context.Context, string) ([]gateway.Service, error) {
			return []gateway.Service{{
				Name:              "svc",
				TargetPort:        15000,
				URL:               serviceURL,
				AuthorizationMode: "strip",
			}}, nil
		},
		PolicyStatusFn: func(context.Context, string) (gateway.PolicyStatus, error) {
			return gateway.PolicyStatus{Version: 12, Hash: "sha256:abc", Loaded: true}, nil
		},
	}
}

// gatewayRecord is the platform record the reconciler starts with.
var gatewayRecord = hypershell.Gateway{
	ID:        "gw-1",
	Name:      "openshell",
	Namespace: "openshell-example",
	Endpoint:  "grpcs://" + gatewayURL,
	Address:   strings.TrimPrefix(gatewayURL, "https://"),
	Version:   gatewayVersion,
	Phase:     "Ready",
}

func newTestReconciler(gw gateway.Gateway) *WorkspaceReconciler {
	reconciler := NewWorkspaceReconciler(k8sClient, k8sClient.Scheme())
	reconciler.GatewayName = gatewayRecord.Name
	reconciler.UseAdapters(nil, gw, gatewayRecord)
	reconciler.GatewayBaseDomain = testBaseDomain
	reconciler.Resync = time.Minute
	return reconciler
}

func createWorkspace(name string, mutate func(*joczboxv1alpha1.Workspace)) *joczboxv1alpha1.Workspace {
	workspace := &joczboxv1alpha1.Workspace{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: testNamespace},
		Spec:       joczboxv1alpha1.WorkspaceSpec{Org: "github.com/" + name},
	}
	if mutate != nil {
		mutate(workspace)
	}
	ExpectWithOffset(1, k8sClient.Create(ctx, workspace)).To(Succeed())
	DeferCleanup(func() {
		if err := k8sClient.Delete(ctx, workspace); err != nil && !apierrors.IsNotFound(err) {
			Expect(err).NotTo(HaveOccurred())
		}
	})
	return workspace
}

func adopting(sandbox string) func(*joczboxv1alpha1.Workspace) {
	return func(workspace *joczboxv1alpha1.Workspace) {
		workspace.Spec.Sandbox.Name = sandbox
		workspace.Spec.Exposure = joczboxv1alpha1.Exposure{
			Mode: joczboxv1alpha1.ExposureModeService,
			Port: 15000,
		}
		// Adoption of an unmarked sandbox is opt-in; the shared helper is the
		// documented adopted-workspace path (sandbox-1 predates the operator).
		if workspace.Annotations == nil {
			workspace.Annotations = map[string]string{}
		}
		workspace.Annotations[joczboxv1alpha1.AnnotationAdoptUnmarked] = "true"
	}
}

func reconcileOnce(reconciler *WorkspaceReconciler, workspace *joczboxv1alpha1.Workspace) reconcile.Result {
	result, err := reconciler.Reconcile(ctx, reconcile.Request{
		NamespacedName: types.NamespacedName{Namespace: workspace.Namespace, Name: workspace.Name},
	})
	ExpectWithOffset(1, err).NotTo(HaveOccurred())
	return result
}

func fetchWorkspace(workspace *joczboxv1alpha1.Workspace) *joczboxv1alpha1.Workspace {
	latest := &joczboxv1alpha1.Workspace{}
	ExpectWithOffset(1, k8sClient.Get(ctx, client.ObjectKeyFromObject(workspace), latest)).To(Succeed())
	return latest
}

func conditionOf(workspace *joczboxv1alpha1.Workspace, conditionType string) *metav1.Condition {
	return meta.FindStatusCondition(workspace.Status.Conditions, conditionType)
}

func expectCondition(workspace *joczboxv1alpha1.Workspace, conditionType string, status metav1.ConditionStatus, reason string) {
	condition := conditionOf(workspace, conditionType)
	ExpectWithOffset(1, condition).NotTo(BeNil(), "condition %s is missing", conditionType)
	ExpectWithOffset(1, condition.Status).To(Equal(status), "condition %s", conditionType)
	if reason != "" {
		ExpectWithOffset(1, condition.Reason).To(Equal(reason), "condition %s", conditionType)
	}
}

// expectObservedGeneration pins which generation a condition describes. A
// condition preserved across a rejected generation keeps the older value.
func expectObservedGeneration(workspace *joczboxv1alpha1.Workspace, conditionType string, generation int64) {
	condition := conditionOf(workspace, conditionType)
	ExpectWithOffset(1, condition).NotTo(BeNil(), "condition %s is missing", conditionType)
	ExpectWithOffset(1, condition.ObservedGeneration).To(Equal(generation), "condition %s observedGeneration", conditionType)
}

var _ = Describe("Workspace status (US1)", func() {
	It("reports a Ready baseline for an adopted sandbox", func() {
		gw := readyGateway()
		var requested []string
		gw.GetSandboxFn = func(_ context.Context, name string) (gateway.Sandbox, error) {
			requested = append(requested, name)
			return gateway.Sandbox{Name: name, Phase: "Ready", PolicyVersion: 12}, nil
		}

		workspace := createWorkspace("joczbox", adopting(adoptedSandbox))
		reconciler := newTestReconciler(gw)

		result := reconcileOnce(reconciler, workspace)
		Expect(result.RequeueAfter).To(Equal(time.Minute))
		Expect(requested).To(Equal([]string{adoptedSandbox}), "the pinned sandbox is the one observed")

		got := fetchWorkspace(workspace)
		Expect(got.Status.Phase).To(Equal(joczboxv1alpha1.WorkspacePhaseReady))
		Expect(got.Status.SandboxName).To(Equal(adoptedSandbox))
		Expect(got.Status.Gateway.Reachable).To(BeTrue())
		Expect(got.Status.Gateway.Endpoint).To(Equal("grpcs://" + gatewayURL))
		Expect(got.Status.Gateway.Address).To(Equal(strings.TrimPrefix(gatewayURL, "https://")))
		Expect(got.Status.Gateway.Namespace).To(Equal(gatewayRecord.Namespace))
		Expect(got.Status.Gateway.Version).To(Equal(gatewayVersion))
		Expect(got.Status.PolicyVersion).To(Equal(uint32(12)))
		Expect(got.Status.ExposedServices).To(HaveLen(1))
		Expect(got.Status.ExposedServices[0].Name).To(Equal("svc"))
		Expect(got.Status.ExposedServices[0].Port).To(Equal(int32(15000)))
		Expect(got.Status.ExposedServices[0].URL).To(Equal("https://default--sandbox-1--svc.gw.example/"))
		Expect(got.Status.BoundSpec).NotTo(BeNil())
		Expect(got.Status.BoundSpec.Sandbox.Name).To(Equal(adoptedSandbox))
		Expect(got.Status.BoundGeneration).To(Equal(got.Generation))
		Expect(got.Status.ObservedGeneration).To(Equal(got.Generation))

		for _, conditionType := range []string{
			joczboxv1alpha1.ConditionValid,
			joczboxv1alpha1.ConditionDeployed,
			joczboxv1alpha1.ConditionReady,
			joczboxv1alpha1.ConditionGatewayReachable,
		} {
			expectCondition(got, conditionType, metav1.ConditionTrue, "")
			expectObservedGeneration(got, conditionType, got.Generation)
		}
		expectCondition(got, joczboxv1alpha1.ConditionReady, metav1.ConditionTrue, joczboxv1alpha1.ReasonReconciled)
	})

	It("produces identical status when reconciled twice", func() {
		workspace := createWorkspace("steady", adopting(adoptedSandbox))
		reconciler := newTestReconciler(readyGateway())

		reconcileOnce(reconciler, workspace)
		first := fetchWorkspace(workspace)

		reconcileOnce(reconciler, workspace)
		second := fetchWorkspace(workspace)

		Expect(reflect.DeepEqual(first.Status, second.Status)).To(BeTrue(), "status changed: %#v vs %#v", first.Status, second.Status)
		Expect(second.ResourceVersion).To(Equal(first.ResourceVersion), "an unchanged status must not be written")
		Expect(second.Status.Phase).To(Equal(joczboxv1alpha1.WorkspacePhaseReady))
	})

	It("preserves the last phase when the gateway becomes unreachable", func() {
		gw := readyGateway()
		workspace := createWorkspace("outage", adopting(adoptedSandbox))
		reconciler := newTestReconciler(gw)

		reconcileOnce(reconciler, workspace)
		Expect(fetchWorkspace(workspace).Status.Phase).To(Equal(joczboxv1alpha1.WorkspacePhaseReady))

		gw.StatusFn = func(context.Context) (gateway.Status, error) {
			return gateway.Status{}, gateway.ErrUnavailable
		}
		result := reconcileOnce(reconciler, workspace)
		Expect(result.RequeueAfter).To(Equal(time.Minute))

		got := fetchWorkspace(workspace)
		Expect(got.Status.Phase).To(Equal(joczboxv1alpha1.WorkspacePhaseReady), "an outage must not flap the phase")
		Expect(got.Status.Gateway.Reachable).To(BeFalse())
		Expect(got.Status.Gateway.Endpoint).To(Equal("grpcs://"+gatewayURL), "the last known gateway identity is kept")
		expectCondition(got, joczboxv1alpha1.ConditionGatewayReachable, metav1.ConditionFalse, joczboxv1alpha1.ReasonGatewayUnreachable)
		expectCondition(got, joczboxv1alpha1.ConditionReady, metav1.ConditionTrue, joczboxv1alpha1.ReasonReconciled)
	})

	It("recovers from a rejected credential without a restart", func() {
		gw := readyGateway()
		rejected := true
		gw.StatusFn = func(context.Context) (gateway.Status, error) {
			if rejected {
				return gateway.Status{}, gateway.ErrUnauthenticated
			}
			return gateway.Status{Version: gatewayVersion, Reachable: true, AuthMode: "oidc"}, nil
		}

		workspace := createWorkspace("renew", adopting(adoptedSandbox))
		reconciler := newTestReconciler(gw)

		result := reconcileOnce(reconciler, workspace)
		Expect(result.RequeueAfter).To(Equal(authRetryDelay), "an auth failure retries sooner than a resync")
		first := fetchWorkspace(workspace)
		expectCondition(first, joczboxv1alpha1.ConditionGatewayReachable, metav1.ConditionFalse, joczboxv1alpha1.ReasonGatewayUnauthenticated)

		rejected = false
		reconcileOnce(reconciler, workspace)
		recovered := fetchWorkspace(workspace)
		expectCondition(recovered, joczboxv1alpha1.ConditionGatewayReachable, metav1.ConditionTrue, joczboxv1alpha1.ReasonGatewayReady)
		Expect(recovered.Status.Phase).To(Equal(joczboxv1alpha1.WorkspacePhaseReady))
	})

	It("marks both workspaces that claim one sandbox", func() {
		first := createWorkspace("claim-a", adopting(adoptedSandbox))
		second := createWorkspace("claim-b", adopting(adoptedSandbox))
		reconciler := newTestReconciler(readyGateway())

		// Two passes: each pass sees the other claim.
		for i := 0; i < 2; i++ {
			reconcileOnce(reconciler, first)
			reconcileOnce(reconciler, second)
		}

		for _, workspace := range []*joczboxv1alpha1.Workspace{first, second} {
			got := fetchWorkspace(workspace)
			Expect(got.Status.Phase).To(Equal(joczboxv1alpha1.WorkspacePhaseDegraded))
			expectCondition(got, joczboxv1alpha1.ConditionReady, metav1.ConditionFalse, joczboxv1alpha1.ReasonDuplicateClaim)
		}
	})

	It("reports a missing pinned sandbox and never asks for another", func() {
		var requested []string
		gw := readyGateway()
		gw.GetSandboxFn = func(_ context.Context, name string) (gateway.Sandbox, error) {
			requested = append(requested, name)
			return gateway.Sandbox{}, gateway.ErrNotFound
		}

		workspace := createWorkspace("missing", adopting("joczbox-gone"))
		result := reconcileOnce(newTestReconciler(gw), workspace)
		Expect(result.RequeueAfter).To(Equal(time.Minute))
		Expect(requested).To(Equal([]string{"joczbox-gone"}))

		got := fetchWorkspace(workspace)
		Expect(got.Status.Phase).To(Equal(joczboxv1alpha1.WorkspacePhaseDegraded))
		Expect(got.Status.SandboxName).To(Equal("joczbox-gone"))
		Expect(got.Status.ExposedServices).To(BeEmpty())
		Expect(got.Status.PolicyVersion).To(BeZero())
		expectCondition(got, joczboxv1alpha1.ConditionDeployed, metav1.ConditionFalse, joczboxv1alpha1.ReasonSandboxNotFound)
		expectCondition(got, joczboxv1alpha1.ConditionReady, metav1.ConditionFalse, joczboxv1alpha1.ReasonSandboxNotFound)
	})

	It("keeps the running workspace reported when a new spec is rejected", func() {
		workspace := createWorkspace("move", adopting(adoptedSandbox))
		reconciler := newTestReconciler(readyGateway())

		reconcileOnce(reconciler, workspace)
		ready := fetchWorkspace(workspace)

		// Change the pin without the confirmation annotation.
		moved := fetchWorkspace(workspace)
		moved.Spec.Sandbox.Name = "joczbox-4"
		Expect(k8sClient.Update(ctx, moved)).To(Succeed())

		reconcileOnce(reconciler, workspace)
		rejected := fetchWorkspace(workspace)
		Expect(rejected.Generation).To(BeNumerically(">", ready.Generation))
		expectCondition(rejected, joczboxv1alpha1.ConditionValid, metav1.ConditionFalse, joczboxv1alpha1.ReasonSandboxMoveUnconfirmed)
		expectObservedGeneration(rejected, joczboxv1alpha1.ConditionValid, rejected.Generation)
		expectCondition(rejected, joczboxv1alpha1.ConditionReady, metav1.ConditionTrue, joczboxv1alpha1.ReasonReconciled)
		expectObservedGeneration(rejected, joczboxv1alpha1.ConditionReady, ready.Generation)
		Expect(rejected.Status.Phase).To(Equal(joczboxv1alpha1.WorkspacePhaseReady), "the firewall holds the last good phase")
		Expect(rejected.Status.BoundSpec.Sandbox.Name).To(Equal(adoptedSandbox), "boundSpec is never overwritten on failure")
		Expect(rejected.Status.BoundGeneration).To(Equal(ready.Generation))

		// Confirm the move: the new pin is adopted.
		confirmed := fetchWorkspace(workspace)
		confirmed.Annotations = map[string]string{joczboxv1alpha1.AnnotationConfirmMove: "joczbox-4"}
		Expect(k8sClient.Update(ctx, confirmed)).To(Succeed())

		reconcileOnce(reconciler, workspace)
		movedOn := fetchWorkspace(workspace)
		expectCondition(movedOn, joczboxv1alpha1.ConditionValid, metav1.ConditionTrue, joczboxv1alpha1.ReasonValidationSucceeded)
		Expect(movedOn.Status.SandboxName).To(Equal("joczbox-4"))
		Expect(movedOn.Status.BoundSpec.Sandbox.Name).To(Equal("joczbox-4"))
		Expect(movedOn.Status.BoundGeneration).To(Equal(movedOn.Generation))
	})
})
