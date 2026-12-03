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
	sandbox := gateway.Sandbox{ID: "sb-1", Name: "acme", Phase: sandboxPhaseReady, MainProcessStartedAtMs: 111}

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
	if workspace.Status.ProviderEnvDeliveredFor != "sb-1|remote-rh-enmaas|process=111" {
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

	// A restarted runtime keeps the sandbox ID but replaces the main process,
	// so the provider environment is gone and must be delivered again.
	restarted := sandbox
	restarted.MainProcessStartedAtMs = 222
	ready, _ = reconciler.ensureProviderEnvironment(context.Background(), workspace, restarted, 1)
	if !ready || len(writer.Execs) != 2 {
		t.Fatalf("runtime-restart delivery: ready=%v execs=%d", ready, len(writer.Execs))
	}

	// A recreated sandbox has a new identity and needs the environment again.
	recreated := restarted
	recreated.ID = "sb-2"
	ready, _ = reconciler.ensureProviderEnvironment(context.Background(), workspace, recreated, 1)
	if !ready || len(writer.Execs) != 3 {
		t.Fatalf("recreated delivery: ready=%v execs=%d", ready, len(writer.Execs))
	}

	// A changed provider set also needs a fresh process environment.
	workspace.Spec.Providers = []string{"extra"}
	ready, _ = reconciler.ensureProviderEnvironment(context.Background(), workspace, recreated, 1)
	if !ready || len(writer.Execs) != 4 {
		t.Fatalf("provider-change delivery: ready=%v execs=%d", ready, len(writer.Execs))
	}
}

func TestProviderEnvKeyTracksRuntimeGeneration(t *testing.T) {
	cases := []struct {
		name      string
		sandbox   gateway.Sandbox
		providers []string
		want      string
	}{
		{
			name:      "identity, sorted providers and process start",
			sandbox:   gateway.Sandbox{ID: "sb-1", MainProcessStartedAtMs: 111},
			providers: []string{"remote-rh-enmaas", "local-llm"},
			want:      "sb-1|local-llm,remote-rh-enmaas|process=111",
		},
		{
			name:    "sandbox name stands in for an empty ID",
			sandbox: gateway.Sandbox{Name: "acme", MainProcessStartedAtMs: 5},
			want:    "acme||process=5",
		},
		{
			name:    "older gateway without a process start keeps the legacy key",
			sandbox: gateway.Sandbox{ID: "sb-1"},
			want:    "sb-1|",
		},
		{
			name:    "no identity yields no key",
			sandbox: gateway.Sandbox{MainProcessStartedAtMs: 5},
			want:    "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := providerEnvKey(tc.sandbox, tc.providers); got != tc.want {
				t.Fatalf("providerEnvKey() = %q, want %q", got, tc.want)
			}
		})
	}

	first := providerEnvKey(gateway.Sandbox{ID: "sb-1", MainProcessStartedAtMs: 1}, []string{"p"})
	second := providerEnvKey(gateway.Sandbox{ID: "sb-1", MainProcessStartedAtMs: 2}, []string{"p"})
	if first == second {
		t.Fatalf("a new main process must change the key: %q", first)
	}
	repeated := providerEnvKey(gateway.Sandbox{ID: "sb-1", MainProcessStartedAtMs: 1}, []string{"p"})
	if first != repeated {
		t.Fatalf("the same runtime must keep the key: %q vs %q", first, repeated)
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
			ID:                     "sb-provider-env",
			Name:                   name,
			Phase:                  "Ready",
			MainProcessStartedAtMs: 1000,
			Labels:                 map[string]string{labelWorkspace: name, labelManagedBy: managedByOperator},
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
		Expect(got.Status.ProviderEnvDeliveredFor).To(HaveSuffix("|process=1000"))
		serviceExecs := 0
		for _, exec := range harness.writer.Execs {
			if len(exec.Command) == 3 && exec.Command[0] == "/bin/sh" && exec.Command[1] == "-lc" {
				serviceExecs++
			}
		}
		Expect(serviceExecs).To(Equal(1))
		reconcileOnce(reconciler, got)
		serviceExecs = 0
		for _, exec := range harness.writer.Execs {
			if len(exec.Command) == 3 && exec.Command[0] == "/bin/sh" && exec.Command[1] == "-lc" {
				serviceExecs++
			}
		}
		Expect(serviceExecs).To(Equal(1), "a steady reconcile must not restart the service again")

		// A runtime restart keeps the sandbox ID but starts a new main process.
		restarted := harness.sandboxes[name]
		restarted.MainProcessStartedAtMs = 2000
		harness.sandboxes[name] = restarted
		reconcileOnce(reconciler, got)
		serviceExecs = 0
		for _, exec := range harness.writer.Execs {
			if len(exec.Command) == 3 && exec.Command[0] == "/bin/sh" && exec.Command[1] == "-lc" {
				serviceExecs++
			}
		}
		Expect(serviceExecs).To(Equal(2), "a restarted runtime must receive the provider environment again")
		Expect(fetchWorkspace(workspace).Status.ProviderEnvDeliveredFor).To(HaveSuffix("|process=2000"))
	})
})
