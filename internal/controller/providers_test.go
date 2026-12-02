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
	"reflect"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	joczboxv1alpha1 "github.com/joczbox/joczbox-operator/api/v1alpha1"
	"github.com/joczbox/joczbox-operator/internal/gateway"
)

func TestResolveProviders(t *testing.T) {
	cases := []struct {
		name     string
		defaults []string
		declared []string
		want     []string
	}{
		{name: "empty", want: []string{}},
		{name: "defaults only", defaults: []string{"enmaas"}, want: []string{"enmaas"}},
		{name: "declared only", declared: []string{"github-ro"}, want: []string{"github-ro"}},
		{
			name:     "union is sorted and deduplicated",
			defaults: []string{"enmaas", "github-ro"},
			declared: []string{"github-ro", "zeta"},
			want:     []string{"enmaas", "github-ro", "zeta"},
		},
		{
			name:     "blank names are dropped",
			defaults: []string{"", "enmaas"},
			declared: []string{""},
			want:     []string{"enmaas"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ResolveProviders(tc.defaults, tc.declared); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("ResolveProviders(%v, %v) = %v, want %v", tc.defaults, tc.declared, got, tc.want)
			}
		})
	}
}

func TestValidateProviders(t *testing.T) {
	cases := []struct {
		name      string
		providers []string
		wantErr   bool
	}{
		{name: "none"},
		{name: "valid", providers: []string{"enmaas", "github-ro"}},
		{name: "empty name", providers: []string{""}, wantErr: true},
		{name: "uppercase", providers: []string{"EnMaaS"}, wantErr: true},
		{name: "underscore", providers: []string{"en_maas"}, wantErr: true},
		{
			name:      "too many",
			providers: make([]string, maxProviders+1),
			wantErr:   true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := validateProviders(tc.providers)
			if tc.wantErr && err == nil {
				t.Fatal("expected a validation error")
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

// readyCondition returns the Ready condition, or nil when absent.
func readyCondition(workspace *joczboxv1alpha1.Workspace) *metav1.Condition {
	for i := range workspace.Status.Conditions {
		if workspace.Status.Conditions[i].Type == joczboxv1alpha1.ConditionReady {
			return &workspace.Status.Conditions[i]
		}
	}
	return nil
}

// providerWorkspace is a workspace that declares one provider of its own.
func providerWorkspace() *joczboxv1alpha1.Workspace {
	return &joczboxv1alpha1.Workspace{
		ObjectMeta: metav1.ObjectMeta{Name: "acme", Namespace: "joczbox"},
		Spec: joczboxv1alpha1.WorkspaceSpec{
			Org:       "github.com/acme",
			Providers: []string{"github-ro"},
		},
	}
}

func TestReconcileProvidersAttachesOnlyMissing(t *testing.T) {
	// The sandbox already carries the class provider and the deployment's extra,
	// so only the workspace's own provider is missing.
	writer := &gateway.FakeWriter{AttachedProviders: map[string][]string{"acme": {ProviderLocalLLM, "package-registries"}}}
	reconciler := NewWorkspaceReconciler(nil, nil)
	reconciler.UseWriter(writer)
	reconciler.DefaultProviders = []string{"package-registries"}

	workspace := providerWorkspace()
	if _, ok := reconciler.reconcileProviders(context.Background(),
		workspace, gateway.Sandbox{Name: "acme", Phase: sandboxPhaseReady}, 1); !ok {
		t.Fatal("reconcileProviders reported a failure")
	}

	attached := writer.Attached
	if len(attached) != 1 || attached[0].Provider != "github-ro" || attached[0].Sandbox != "acme" {
		t.Fatalf("attached = %+v, want only the missing github-ro", attached)
	}
}

func TestReconcileProvidersIsIdempotent(t *testing.T) {
	writer := &gateway.FakeWriter{AttachedProviders: map[string][]string{"acme": {ProviderLocalLLM, "github-ro"}}}
	reconciler := NewWorkspaceReconciler(nil, nil)
	reconciler.UseWriter(writer)

	if _, ok := reconciler.reconcileProviders(context.Background(),
		providerWorkspace(), gateway.Sandbox{Name: "acme", Phase: sandboxPhaseReady}, 1); !ok {
		t.Fatal("reconcileProviders reported a failure")
	}
	if len(writer.Attached) != 0 {
		t.Fatalf("attached = %+v, want no call when everything is attached", writer.Attached)
	}
}

func TestReconcileProvidersFailureIsReported(t *testing.T) {
	writer := &gateway.FakeWriter{
		ProvidersFn: func(context.Context, string) ([]string, error) {
			return nil, gateway.ErrUnavailable
		},
	}
	reconciler := NewWorkspaceReconciler(nil, nil)
	reconciler.UseWriter(writer)

	workspace := providerWorkspace()
	result, ok := reconciler.reconcileProviders(context.Background(),
		workspace, gateway.Sandbox{Name: "acme", Phase: sandboxPhaseReady}, 7)
	if ok {
		t.Fatal("a provider read failure must report a failure")
	}
	if result.RequeueAfter <= 0 {
		t.Fatalf("requeue = %v, want a resync retry", result.RequeueAfter)
	}
	if workspace.Status.Phase != joczboxv1alpha1.WorkspacePhaseDegraded {
		t.Fatalf("phase = %q, want Degraded", workspace.Status.Phase)
	}
	condition := readyCondition(workspace)
	if condition == nil || condition.Reason != joczboxv1alpha1.ReasonProviderAttachFailed {
		t.Fatalf("Ready condition = %+v, want ProviderAttachFailed", condition)
	}
}

func TestReconcileProvidersAttachFailureIsReported(t *testing.T) {
	writer := &gateway.FakeWriter{
		AttachFn: func(context.Context, string, string) error {
			return errors.New("gateway refused the attach")
		},
	}
	reconciler := NewWorkspaceReconciler(nil, nil)
	reconciler.UseWriter(writer)

	workspace := providerWorkspace()
	if _, ok := reconciler.reconcileProviders(context.Background(),
		workspace, gateway.Sandbox{Name: "acme", Phase: sandboxPhaseReady}, 3); ok {
		t.Fatal("an attach failure must report a failure")
	}
	condition := readyCondition(workspace)
	if condition == nil || condition.Reason != joczboxv1alpha1.ReasonProviderAttachFailed {
		t.Fatalf("Ready condition = %+v, want ProviderAttachFailed", condition)
	}
}

// TestReconcileProvidersSkipsWhenNotReady pins that attachment does not run on
// a phase where the gateway cannot accept it, and does nothing when no provider
// is configured, so a deployment without providers keeps its old behaviour.
func TestReconcileProvidersSkipsWhenNotReady(t *testing.T) {
	writer := &gateway.FakeWriter{}
	reconciler := NewWorkspaceReconciler(nil, nil)
	reconciler.UseWriter(writer)

	for _, phase := range []string{"Provisioning", "Stopped", "Deleting"} {
		if _, ok := reconciler.reconcileProviders(context.Background(),
			providerWorkspace(), gateway.Sandbox{Name: "acme", Phase: phase}, 1); !ok {
			t.Fatalf("phase %q must not report a failure", phase)
		}
	}
	if len(writer.Attached) != 0 {
		t.Fatalf("attached = %+v, want no calls", writer.Attached)
	}

	// A workspace that declares nothing still owns its class provider: local
	// inference is the default, so "no providers" is no longer a state.
	undeclared := &joczboxv1alpha1.Workspace{
		ObjectMeta: metav1.ObjectMeta{Name: "plain", Namespace: "joczbox"},
		Spec:       joczboxv1alpha1.WorkspaceSpec{Org: "github.com/plain"},
	}
	empty := NewWorkspaceReconciler(nil, nil)
	empty.UseWriter(writer)
	if _, ok := empty.reconcileProviders(context.Background(),
		undeclared, gateway.Sandbox{Name: "plain", Phase: sandboxPhaseReady}, 1); !ok {
		t.Fatal("an unclassified workspace must reconcile")
	}
	if len(writer.Attached) != 1 || writer.Attached[0].Provider != ProviderLocalLLM {
		t.Fatalf("attached = %+v, want only the local class provider", writer.Attached)
	}
}

// TestReconcileProvidersReadOnlyDeployment writes nothing: the read-only
// operator has no writer and must not report a gap it cannot close.
func TestReconcileProvidersReadOnlyDeployment(t *testing.T) {
	reconciler := NewWorkspaceReconciler(nil, nil)
	if _, ok := reconciler.reconcileProviders(context.Background(),
		providerWorkspace(), gateway.Sandbox{Name: "acme", Phase: sandboxPhaseReady}, 1); !ok {
		t.Fatal("read-only mode must not report a provider failure")
	}
}
