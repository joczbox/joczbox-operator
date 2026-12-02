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

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	joczboxv1alpha1 "github.com/joczbox/joczbox-operator/api/v1alpha1"
	"github.com/joczbox/joczbox-operator/internal/gateway"
)

func TestEnsureProviderEnvironmentDeliversOnce(t *testing.T) {
	reconciler, writer := unitReconciler(t)
	workspace := testWorkspace()
	workspace.Spec.Inference = joczboxv1alpha1.InferenceRemote
	workspace.Status.Providers = []string{ProviderRemoteEnmaas}
	sandbox := gateway.Sandbox{ID: "sb-1", Name: "acme", Phase: sandboxPhaseReady}

	ready, result := reconciler.ensureProviderEnvironment(context.Background(), workspace, sandbox, 1)
	if !ready || result.RequeueAfter != 0 {
		t.Fatalf("ready=%v result=%+v", ready, result)
	}
	if len(writer.Execs) != 1 {
		t.Fatalf("exec calls = %d, want 1", len(writer.Execs))
	}
	if len(writer.Execs[0].Command) != 3 || writer.Execs[0].Command[0] != "/bin/sh" || writer.Execs[0].Command[1] != "-lc" {
		t.Fatalf("command = %v", writer.Execs[0].Command)
	}
	if workspace.Status.ProviderEnvDeliveredFor != "sb-1|remote-rh-enmaas" {
		t.Fatalf("deliveredFor = %q", workspace.Status.ProviderEnvDeliveredFor)
	}
	condition := conditionAt(workspace, joczboxv1alpha1.ConditionProviderEnv)
	if condition == nil || condition.Status != metav1.ConditionTrue || condition.Reason != joczboxv1alpha1.ReasonProviderEnvDelivered {
		t.Fatalf("condition = %+v", condition)
	}

	// A steady reconcile must not restart the service again.
	ready, _ = reconciler.ensureProviderEnvironment(context.Background(), workspace, sandbox, 1)
	if !ready || len(writer.Execs) != 1 {
		t.Fatalf("second delivery: ready=%v execs=%d", ready, len(writer.Execs))
	}

	// A recreated sandbox has a new identity and needs the environment again.
	recreated := sandbox
	recreated.ID = "sb-2"
	ready, _ = reconciler.ensureProviderEnvironment(context.Background(), workspace, recreated, 1)
	if !ready || len(writer.Execs) != 2 {
		t.Fatalf("recreated delivery: ready=%v execs=%d", ready, len(writer.Execs))
	}

	// A changed provider set also needs a fresh process environment.
	workspace.Spec.Providers = []string{"extra"}
	ready, _ = reconciler.ensureProviderEnvironment(context.Background(), workspace, recreated, 1)
	if !ready || len(writer.Execs) != 3 {
		t.Fatalf("provider-change delivery: ready=%v execs=%d", ready, len(writer.Execs))
	}
}

func TestEnsureProviderEnvironmentSkipsLocal(t *testing.T) {
	reconciler, writer := unitReconciler(t)
	workspace := testWorkspace()
	workspace.Spec.Inference = joczboxv1alpha1.InferenceLocal
	sandbox := gateway.Sandbox{ID: "sb-1", Name: "acme", Phase: sandboxPhaseReady}

	ready, _ := reconciler.ensureProviderEnvironment(context.Background(), workspace, sandbox, 1)
	if !ready {
		t.Fatal("local inference must not block reconciliation")
	}
	if len(writer.Execs) != 0 {
		t.Fatalf("local inference restarted the service: %v", writer.Execs)
	}
	condition := conditionAt(workspace, joczboxv1alpha1.ConditionProviderEnv)
	if condition == nil || condition.Status != metav1.ConditionTrue || condition.Reason != joczboxv1alpha1.ReasonProviderEnvNotRequired {
		t.Fatalf("condition = %+v", condition)
	}
}

func TestEnsureProviderEnvironmentFailsClosed(t *testing.T) {
	reconciler, writer := unitReconciler(t)
	workspace := testWorkspace()
	workspace.Spec.Inference = joczboxv1alpha1.InferenceRemote
	workspace.Status.Providers = []string{ProviderRemoteEnmaas}
	sandbox := gateway.Sandbox{ID: "sb-1", Name: "acme", Phase: sandboxPhaseReady}
	writer.ExecFn = func(context.Context, string, []string) (string, error) {
		return "", errors.New("exec denied")
	}

	ready, result := reconciler.ensureProviderEnvironment(context.Background(), workspace, sandbox, 1)
	if ready || result.RequeueAfter == 0 {
		t.Fatalf("ready=%v result=%+v", ready, result)
	}
	if workspace.Status.ProviderEnvDeliveredFor != "" {
		t.Fatalf("failed delivery recorded: %q", workspace.Status.ProviderEnvDeliveredFor)
	}
	condition := conditionAt(workspace, joczboxv1alpha1.ConditionProviderEnv)
	if condition == nil || condition.Status != metav1.ConditionFalse || condition.Reason != joczboxv1alpha1.ReasonProviderEnvFailed {
		t.Fatalf("condition = %+v", condition)
	}
}

func TestEnsureProviderEnvironmentWaitsForReady(t *testing.T) {
	reconciler, writer := unitReconciler(t)
	workspace := testWorkspace()
	workspace.Spec.Inference = joczboxv1alpha1.InferenceRemote
	workspace.Status.Providers = []string{ProviderRemoteEnmaas}
	sandbox := gateway.Sandbox{ID: "sb-1", Name: "acme", Phase: "Provisioning"}

	ready, result := reconciler.ensureProviderEnvironment(context.Background(), workspace, sandbox, 1)
	if ready || result.RequeueAfter == 0 {
		t.Fatalf("ready=%v result=%+v", ready, result)
	}
	if len(writer.Execs) != 0 {
		t.Fatalf("exec before ready: %v", writer.Execs)
	}
	condition := conditionAt(workspace, joczboxv1alpha1.ConditionProviderEnv)
	if condition == nil || condition.Reason != joczboxv1alpha1.ReasonProviderEnvPending {
		t.Fatalf("condition = %+v", condition)
	}
}

func TestEnsureProviderEnvironmentReadOnlyDoesNotBlock(t *testing.T) {
	reconciler, _ := unitReconciler(t)
	reconciler.UseWriter(nil)
	workspace := testWorkspace()
	workspace.Spec.Inference = joczboxv1alpha1.InferenceRemote
	workspace.Status.Providers = []string{ProviderRemoteEnmaas}
	sandbox := gateway.Sandbox{ID: "sb-1", Name: "acme", Phase: sandboxPhaseReady}

	ready, _ := reconciler.ensureProviderEnvironment(context.Background(), workspace, sandbox, 1)
	if !ready {
		t.Fatal("read-only delivery must not block exposure")
	}
	condition := conditionAt(workspace, joczboxv1alpha1.ConditionProviderEnv)
	if condition == nil || condition.Status != metav1.ConditionFalse || condition.Reason != joczboxv1alpha1.ReasonWritesDisabled {
		t.Fatalf("condition = %+v", condition)
	}
}

var _ = Describe("Provider environment delivery", func() {
	BeforeEach(func() {
		ensurePolicyProfile()
	})

	It("delivers the provider environment once for a remote workspace", func() {
		harness := newCreateHarness()
		const name = "provider-env"
		harness.sandboxes[name] = gateway.Sandbox{
			ID:     "sb-provider-env",
			Name:   name,
			Phase:  "Ready",
			Labels: map[string]string{labelWorkspace: name, labelManagedBy: managedByOperator},
		}
		workspace := createWorkspace(name, func(workspace *joczboxv1alpha1.Workspace) {
			creating()(workspace)
			workspace.Spec.Inference = joczboxv1alpha1.InferenceRemote
		})

		reconciler := harness.reconciler()
		reconcileOnce(reconciler, workspace)

		got := fetchWorkspace(workspace)
		expectCondition(got, joczboxv1alpha1.ConditionProviderEnv, metav1.ConditionTrue, joczboxv1alpha1.ReasonProviderEnvDelivered)
		Expect(got.Status.ProviderEnvDeliveredFor).To(HavePrefix("sb-provider-env|"))
		serviceExecs := 0
		for _, exec := range harness.writer.Execs {
			if len(exec.Command) == 3 && exec.Command[0] == "/bin/sh" && exec.Command[1] == "-lc" {
				serviceExecs++
			}
		}
		Expect(serviceExecs).To(Equal(1))
		reconcileOnce(reconciler, got)
		got = fetchWorkspace(workspace)
		serviceExecs = 0
		for _, exec := range harness.writer.Execs {
			if len(exec.Command) == 3 && exec.Command[0] == "/bin/sh" && exec.Command[1] == "-lc" {
				serviceExecs++
			}
		}
		Expect(serviceExecs).To(Equal(1), "a steady reconcile must not restart the service again")
	})
})
