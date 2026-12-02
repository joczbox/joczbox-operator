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
	"strings"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	joczboxv1alpha1 "github.com/joczbox/joczbox-operator/api/v1alpha1"
	"github.com/joczbox/joczbox-operator/internal/gateway"
)

// inferenceWorkspace is a valid workspace that declares nothing about inference.
func inferenceWorkspace() *joczboxv1alpha1.Workspace {
	return &joczboxv1alpha1.Workspace{
		ObjectMeta: metav1.ObjectMeta{Name: "acme", Namespace: "joczbox"},
		Spec:       joczboxv1alpha1.WorkspaceSpec{Org: "github.com/acme"},
	}
}

// TestEffectiveInference pins the privacy-preserving default.
func TestEffectiveInference(t *testing.T) {
	cases := []struct {
		name     string
		declared joczboxv1alpha1.InferenceClass
		want     joczboxv1alpha1.InferenceClass
		explicit bool
		provider string
	}{
		{name: "absent is local", declared: "", want: joczboxv1alpha1.InferenceLocal, explicit: false, provider: ProviderLocalLLM},
		{name: "explicit local", declared: joczboxv1alpha1.InferenceLocal, want: joczboxv1alpha1.InferenceLocal, explicit: true, provider: ProviderLocalLLM},
		{name: "explicit remote", declared: joczboxv1alpha1.InferenceRemote, want: joczboxv1alpha1.InferenceRemote, explicit: true, provider: ProviderRemoteEnmaas},
		{name: "unknown falls back to local", declared: joczboxv1alpha1.InferenceClass("sideways"), want: joczboxv1alpha1.InferenceLocal, explicit: false, provider: ProviderLocalLLM},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			workspace := inferenceWorkspace()
			workspace.Spec.Inference = tc.declared
			if got := Effective(workspace); got != tc.want {
				t.Fatalf("Effective = %q, want %q", got, tc.want)
			}
			if got := Declared(workspace); got != tc.explicit {
				t.Fatalf("Declared = %v, want %v", got, tc.explicit)
			}
			if got := ProviderFor(tc.want); got != tc.provider {
				t.Fatalf("ProviderFor(%q) = %q, want %q", tc.want, got, tc.provider)
			}
		})
	}
}

// TestValidateInference pins the class rules the CRD cannot express.
func TestValidateInference(t *testing.T) {
	allowed := []string{ProviderLocalLLM, ProviderRemoteEnmaas}
	cases := []struct {
		name    string
		policy  InferencePolicy
		mutate  func(*joczboxv1alpha1.Workspace)
		wantErr bool
		reason  string
	}{
		{name: "unclassified is valid", policy: InferencePolicy{Allowed: allowed}},
		{name: "explicit local", policy: InferencePolicy{Allowed: allowed}, mutate: func(w *joczboxv1alpha1.Workspace) {
			w.Spec.Inference = joczboxv1alpha1.InferenceLocal
		}},
		{name: "explicit remote", policy: InferencePolicy{Allowed: allowed}, mutate: func(w *joczboxv1alpha1.Workspace) {
			w.Spec.Inference = joczboxv1alpha1.InferenceRemote
		}},
		{
			name:    "local locked, remote declared",
			policy:  InferencePolicy{Allowed: allowed, Required: joczboxv1alpha1.InferenceLocal},
			mutate:  func(w *joczboxv1alpha1.Workspace) { w.Spec.Inference = joczboxv1alpha1.InferenceRemote },
			wantErr: true, reason: joczboxv1alpha1.ReasonInferenceForbidden,
		},
		{
			name:   "local locked, unclassified accepted as local",
			policy: InferencePolicy{Allowed: allowed, Required: joczboxv1alpha1.InferenceLocal},
		},
		{
			name:    "remote locked, unclassified refused",
			policy:  InferencePolicy{Allowed: allowed, Required: joczboxv1alpha1.InferenceRemote},
			wantErr: true, reason: joczboxv1alpha1.ReasonInferenceForbidden,
		},
		{
			name:    "class provider not allowlisted",
			policy:  InferencePolicy{Allowed: []string{ProviderRemoteEnmaas}},
			mutate:  nil,
			wantErr: true, reason: joczboxv1alpha1.ReasonProviderNotAllowed,
		},
		{
			name:   "spec.providers may not name an inference provider",
			policy: InferencePolicy{Allowed: allowed},
			mutate: func(w *joczboxv1alpha1.Workspace) {
				w.Spec.Providers = []string{ProviderRemoteEnmaas}
			},
			wantErr: true, reason: joczboxv1alpha1.ReasonProviderNotAllowed,
		},
		{
			name:   "class immutability",
			policy: InferencePolicy{Allowed: allowed},
			mutate: func(w *joczboxv1alpha1.Workspace) {
				w.Spec.Inference = joczboxv1alpha1.InferenceRemote
				boundLocal := *inferenceWorkspace()
				w.Status.BoundSpec = &boundLocal.Spec
				w.Status.Inference = string(joczboxv1alpha1.InferenceLocal)
			},
			wantErr: true, reason: joczboxv1alpha1.ReasonInferenceImmutable,
		},
		{
			name:   "declaring local on an unclassified bound sandbox is not a change",
			policy: InferencePolicy{Allowed: allowed},
			mutate: func(w *joczboxv1alpha1.Workspace) {
				w.Spec.Inference = joczboxv1alpha1.InferenceLocal
				boundUnclassified := *inferenceWorkspace()
				w.Status.BoundSpec = &boundUnclassified.Spec
				w.Status.Inference = string(joczboxv1alpha1.InferenceLocal)
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			workspace := inferenceWorkspace()
			if tc.mutate != nil {
				tc.mutate(workspace)
			}
			err := tc.policy.ValidateInference(workspace)
			if tc.wantErr && err == nil {
				t.Fatal("expected a validation error")
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tc.reason != "" {
				conditionErr, ok := AsConditionError(err)
				if !ok || conditionErr.ConditionReason() != tc.reason {
					t.Fatalf("reason = %v, want %q", err, tc.reason)
				}
			}
		})
	}
}

// TestDesiredProviders pins the set a sandbox must carry: exactly one inference
// provider, plus the extras, never the other class.
func TestDesiredProviders(t *testing.T) {
	cases := []struct {
		name     string
		declared joczboxv1alpha1.InferenceClass
		defaults []string
		extra    []string
		want     []string
	}{
		{
			name: "unclassified is local and carries only local",
			want: []string{ProviderLocalLLM},
		},
		{
			name:     "remote",
			declared: joczboxv1alpha1.InferenceRemote,
			want:     []string{ProviderRemoteEnmaas},
		},
		{
			name:  "extras are kept",
			extra: []string{"github-ro"},
			want:  []string{"github-ro", ProviderLocalLLM},
		},
		{
			name:     "an inference provider in the defaults is ignored in favour of the class",
			defaults: []string{ProviderRemoteEnmaas, "package-registries"},
			want:     []string{ProviderLocalLLM, "package-registries"},
		},
		{
			name:     "remote with a stale local default",
			declared: joczboxv1alpha1.InferenceRemote,
			defaults: []string{ProviderLocalLLM},
			want:     []string{ProviderRemoteEnmaas},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reconciler := &WorkspaceReconciler{DefaultProviders: tc.defaults}
			workspace := inferenceWorkspace()
			workspace.Spec.Inference = tc.declared
			workspace.Spec.Providers = tc.extra
			got := reconciler.desiredProviders(workspace)
			if strings.Join(got, ",") != strings.Join(tc.want, ",") {
				t.Fatalf("desiredProviders = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestBuildEnvironmentCarriesClass pins the operator -> image channel.
func TestBuildEnvironmentCarriesClass(t *testing.T) {
	for _, tc := range []struct {
		declared joczboxv1alpha1.InferenceClass
		want     string
	}{
		{declared: "", want: "local"},
		{declared: joczboxv1alpha1.InferenceLocal, want: "local"},
		{declared: joczboxv1alpha1.InferenceRemote, want: "remote"},
	} {
		workspace := inferenceWorkspace()
		workspace.Spec.Inference = tc.declared
		if got := ModelClass(Effective(workspace)); got != tc.want {
			t.Fatalf("ModelClass(%q) = %q, want %q", tc.declared, got, tc.want)
		}
	}
}

// TestSandboxNameLimit pins the gateway's 19-character cap.
func TestSandboxNameLimit(t *testing.T) {
	short := inferenceWorkspace()
	if err := ValidateSpec(short); err != nil {
		t.Fatalf("a short name must validate: %v", err)
	}
	long := inferenceWorkspace()
	long.Name = strings.Repeat("a", 20)
	err := ValidateSpec(long)
	if err == nil {
		t.Fatal("a 20-character name must be rejected")
	}
	conditionErr, ok := AsConditionError(err)
	if !ok || conditionErr.ConditionReason() != joczboxv1alpha1.ReasonSandboxNameTooLong {
		t.Fatalf("reason = %v, want %q", err, joczboxv1alpha1.ReasonSandboxNameTooLong)
	}

	// A pinned sandbox name is what the gateway sees, so it is what is checked.
	pinned := inferenceWorkspace()
	pinned.Spec.Sandbox.Name = "short-pin"
	if err := ValidateSpec(pinned); err != nil {
		t.Fatalf("a short pinned name must validate: %v", err)
	}
}

// TestRequireInferenceProvider pins the preflight: a gap is reported, never a
// half-configured sandbox.
func TestRequireInferenceProvider(t *testing.T) {
	workspace := inferenceWorkspace()

	t.Run("present", func(t *testing.T) {
		reconciler := NewWorkspaceReconciler(nil, nil)
		reconciler.UseAdapters(nil, &gateway.Fake{}, gatewayRecord)
		if err := reconciler.requireInferenceProvider(context.Background(), workspace); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("missing", func(t *testing.T) {
		gw := &gateway.Fake{ProviderExistsFn: func(context.Context, string) (bool, error) { return false, nil }}
		reconciler := NewWorkspaceReconciler(nil, nil)
		reconciler.UseAdapters(nil, gw, gatewayRecord)
		err := reconciler.requireInferenceProvider(context.Background(), workspace)
		if err == nil {
			t.Fatal("expected a missing-provider error")
		}
		conditionErr, ok := AsConditionError(err)
		if !ok || conditionErr.ConditionReason() != joczboxv1alpha1.ReasonProviderMissing {
			t.Fatalf("reason = %v, want %q", err, joczboxv1alpha1.ReasonProviderMissing)
		}
		if !strings.Contains(err.Error(), "bootstrap-providers.sh") {
			t.Fatalf("the message must name the remedy: %v", err)
		}
	})

	t.Run("read failure is transient", func(t *testing.T) {
		gw := &gateway.Fake{ProviderExistsFn: func(context.Context, string) (bool, error) {
			return false, gateway.ErrUnavailable
		}}
		reconciler := NewWorkspaceReconciler(nil, nil)
		reconciler.UseAdapters(nil, gw, gatewayRecord)
		err := reconciler.requireInferenceProvider(context.Background(), workspace)
		if err == nil {
			t.Fatal("expected an error")
		}
		conditionErr, ok := AsConditionError(err)
		if !ok || conditionErr.ConditionReason() != joczboxv1alpha1.ReasonGatewayUnreachable {
			t.Fatalf("reason = %v, want %q", err, joczboxv1alpha1.ReasonGatewayUnreachable)
		}
	})
}

// TestOpenShellWorkspacePreflight pins the distinct reason for a missing scope.
func TestOpenShellWorkspacePreflight(t *testing.T) {
	t.Run("default scope", func(t *testing.T) {
		reconciler := &WorkspaceReconciler{}
		if got := reconciler.openshellWorkspace(); got != gateway.DefaultWorkspace {
			t.Fatalf("scope = %q, want %q", got, gateway.DefaultWorkspace)
		}
	})

	t.Run("configured scope", func(t *testing.T) {
		reconciler := &WorkspaceReconciler{OpenShellWorkspace: "dev"}
		if got := reconciler.openshellWorkspace(); got != "dev" {
			t.Fatalf("scope = %q, want dev", got)
		}
	})

	t.Run("missing scope", func(t *testing.T) {
		gw := &gateway.Fake{WorkspaceExistsFn: func(context.Context, string) (bool, error) { return false, nil }}
		reconciler := &WorkspaceReconciler{OpenShellWorkspace: "prod"}
		reconciler.UseAdapters(nil, gw, gatewayRecord)
		err := reconciler.requireOpenShellWorkspace(context.Background())
		if err == nil {
			t.Fatal("expected an error")
		}
		conditionErr, ok := AsConditionError(err)
		if !ok || conditionErr.ConditionReason() != joczboxv1alpha1.ReasonGatewayScopeMissing {
			t.Fatalf("reason = %v, want %q", err, joczboxv1alpha1.ReasonGatewayScopeMissing)
		}
		if !strings.Contains(err.Error(), "prod") {
			t.Fatalf("the message must name the scope: %v", err)
		}
	})

	t.Run("no gateway yet", func(t *testing.T) {
		reconciler := &WorkspaceReconciler{}
		if err := reconciler.requireOpenShellWorkspace(context.Background()); err != nil {
			t.Fatalf("an unresolved gateway must not fail the check: %v", err)
		}
	})
}
