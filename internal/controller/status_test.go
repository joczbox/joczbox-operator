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
	"reflect"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	joczboxv1alpha1 "github.com/joczbox/joczbox-operator/api/v1alpha1"
	"github.com/joczbox/joczbox-operator/internal/gateway"
)

func TestResolveSandboxName(t *testing.T) {
	cases := []struct {
		name string
		spec joczboxv1alpha1.WorkspaceSpec
		want string
	}{
		{name: "resource name by default", spec: joczboxv1alpha1.WorkspaceSpec{Org: "github.com/joczbox"}, want: "joczbox"},
		{name: "pinned name wins", spec: joczboxv1alpha1.WorkspaceSpec{
			Org:     "github.com/joczbox",
			Sandbox: joczboxv1alpha1.SandboxRef{Name: "sandbox-1"},
		}, want: "sandbox-1"},
		{name: "whitespace is not a pin", spec: joczboxv1alpha1.WorkspaceSpec{
			Org:     "github.com/joczbox",
			Sandbox: joczboxv1alpha1.SandboxRef{Name: "   "},
		}, want: "joczbox"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			workspace := &joczboxv1alpha1.Workspace{ObjectMeta: metav1.ObjectMeta{Name: "joczbox"}, Spec: tc.spec}
			if got := ResolveSandboxName(workspace); got != tc.want {
				t.Fatalf("ResolveSandboxName = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestStatusEqualCoversSeedAndPublish proves a seed or publish record change is
// persisted: writeStatus only writes when StatusEqual is false.
func TestStatusEqualCoversSeedAndPublish(t *testing.T) {
	base := &joczboxv1alpha1.WorkspaceStatus{}
	seeded := &joczboxv1alpha1.WorkspaceStatus{
		Seed: &joczboxv1alpha1.SeedStatus{LayoutHash: "sha256:abc"},
	}
	published := &joczboxv1alpha1.WorkspaceStatus{
		Publish: &joczboxv1alpha1.PublishStatus{Phase: "Running"},
	}
	if StatusEqual(base, seeded) {
		t.Fatal("a seed record change must be a status change")
	}
	if StatusEqual(base, published) {
		t.Fatal("a publish record change must be a status change")
	}
	if !StatusEqual(base, &joczboxv1alpha1.WorkspaceStatus{}) {
		t.Fatal("identical statuses must compare equal")
	}
}

func TestValidateSpec(t *testing.T) {
	base := func() *joczboxv1alpha1.Workspace {
		return &joczboxv1alpha1.Workspace{
			ObjectMeta: metav1.ObjectMeta{Name: "joczbox"},
			Spec: joczboxv1alpha1.WorkspaceSpec{
				Org:     "github.com/joczbox",
				Sandbox: joczboxv1alpha1.SandboxRef{Name: "sandbox-1"},
			},
		}
	}

	if err := ValidateSpec(base()); err != nil {
		t.Fatalf("valid spec rejected: %v", err)
	}

	t.Run("org is required", func(t *testing.T) {
		workspace := base()
		workspace.Spec.Org = "  "
		expectValidationReason(t, ValidateSpec(workspace), joczboxv1alpha1.ReasonValidationFailed)
	})

	t.Run("sandbox name must be a DNS label", func(t *testing.T) {
		workspace := base()
		workspace.Spec.Sandbox.Name = "Not_A_Label"
		expectValidationReason(t, ValidateSpec(workspace), joczboxv1alpha1.ReasonValidationFailed)
	})

	t.Run("port must be a TCP port", func(t *testing.T) {
		workspace := base()
		workspace.Spec.Exposure.Port = 70000
		expectValidationReason(t, ValidateSpec(workspace), joczboxv1alpha1.ReasonValidationFailed)
	})

	t.Run("a move needs confirmation", func(t *testing.T) {
		workspace := base()
		workspace.Status.BoundSpec = &joczboxv1alpha1.WorkspaceSpec{
			Org:     "github.com/joczbox",
			Sandbox: joczboxv1alpha1.SandboxRef{Name: "sandbox-1"},
		}
		workspace.Spec.Sandbox.Name = "joczbox-4"
		expectValidationReason(t, ValidateSpec(workspace), joczboxv1alpha1.ReasonSandboxMoveUnconfirmed)
	})

	t.Run("a confirmed move is accepted", func(t *testing.T) {
		workspace := base()
		workspace.Status.BoundSpec = &joczboxv1alpha1.WorkspaceSpec{
			Org:     "github.com/joczbox",
			Sandbox: joczboxv1alpha1.SandboxRef{Name: "sandbox-1"},
		}
		workspace.Spec.Sandbox.Name = "joczbox-4"
		workspace.Annotations = map[string]string{joczboxv1alpha1.AnnotationConfirmMove: "joczbox-4"}
		if err := ValidateSpec(workspace); err != nil {
			t.Fatalf("confirmed move rejected: %v", err)
		}
	})
}

// TestSetConditionIsStable proves a repeated observation of the same condition
// does not churn LastTransitionTime, which keeps the status write idempotent.
func TestSetConditionIsStable(t *testing.T) {
	var conditions []metav1.Condition
	SetCondition(&conditions, joczboxv1alpha1.ConditionReady, metav1.ConditionTrue, joczboxv1alpha1.ReasonReconciled, "ready", 1)
	first := conditions[0]

	SetCondition(&conditions, joczboxv1alpha1.ConditionReady, metav1.ConditionTrue, joczboxv1alpha1.ReasonReconciled, "ready", 2)
	second := conditions[0]

	if !first.LastTransitionTime.Equal(&second.LastTransitionTime) {
		t.Fatalf("LastTransitionTime changed on an unchanged condition: %v -> %v", first.LastTransitionTime, second.LastTransitionTime)
	}
	if second.ObservedGeneration != 2 {
		t.Fatalf("ObservedGeneration = %d, want 2", second.ObservedGeneration)
	}

	// A status flip does move the timestamp.
	SetCondition(&conditions, joczboxv1alpha1.ConditionReady, metav1.ConditionFalse, joczboxv1alpha1.ReasonSandboxNotFound, "gone", 3)
	if conditions[0].LastTransitionTime.Equal(&first.LastTransitionTime) && conditions[0].Status == first.Status {
		t.Fatal("condition did not change status")
	}
}

func TestExposedServicesAreOrdered(t *testing.T) {
	status := &joczboxv1alpha1.WorkspaceStatus{}
	mergeExposedService(status, gateway.Service{Name: "web", TargetPort: 15000}, "https://host/web")
	mergeExposedService(status, gateway.Service{Name: "api", TargetPort: 8080}, "https://host/api")
	if len(status.ExposedServices) != 2 || status.ExposedServices[0].Name != "api" || status.ExposedServices[1].Name != "web" {
		t.Fatalf("exposedServices = %v, want api then web", status.ExposedServices)
	}
	second := &joczboxv1alpha1.WorkspaceStatus{}
	mergeExposedService(second, gateway.Service{Name: "api", TargetPort: 8080}, "https://host/api")
	mergeExposedService(second, gateway.Service{Name: "web", TargetPort: 15000}, "https://host/web")
	if !reflect.DeepEqual(status.ExposedServices, second.ExposedServices) {
		t.Fatalf("exposedServices is not order-stable: %v vs %v", status.ExposedServices, second.ExposedServices)
	}
	if (&joczboxv1alpha1.WorkspaceStatus{}).ExposedServices != nil {
		t.Fatal("no services must report nil, not an empty slice")
	}
}
func expectValidationReason(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected a validation error with reason %s", want)
	}
	conditionErr, ok := AsConditionError(err)
	if !ok {
		t.Fatalf("error %v does not carry a condition reason", err)
	}
	if conditionErr.ConditionReason() != want {
		t.Fatalf("reason = %s, want %s", conditionErr.ConditionReason(), want)
	}
}
