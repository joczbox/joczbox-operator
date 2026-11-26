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
	"time"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	joczboxv1alpha1 "github.com/joczbox/joczbox-operator/api/v1alpha1"
	"github.com/joczbox/joczbox-operator/internal/gateway"
	"github.com/joczbox/joczbox-operator/internal/hypershell"
)

func TestClassifyOwnership(t *testing.T) {
	workspace := testWorkspace()
	cases := []struct {
		name   string
		labels map[string]string
		want   ownership
	}{
		{name: "ours", labels: map[string]string{labelWorkspace: "acme"}, want: ownershipOurs},
		{name: "another workspace", labels: map[string]string{labelWorkspace: "other"}, want: ownershipForeign},
		{name: "another operator", labels: map[string]string{labelManagedBy: "helm"}, want: ownershipForeign},
		{name: "ours without a workspace marker", labels: map[string]string{labelManagedBy: managedByOperator}, want: ownershipForeign},
		{name: "unmarked", labels: nil, want: ownershipUnmarked},
		{name: "unrelated labels", labels: map[string]string{"team": "a"}, want: ownershipUnmarked},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := classifyOwnership(workspace, gateway.Sandbox{Labels: tc.labels}); got != tc.want {
				t.Fatalf("classifyOwnership = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestOwnershipLabels(t *testing.T) {
	labels := ownershipLabels(testWorkspace())
	if labels[labelWorkspace] != "acme" || labels[labelManagedBy] != managedByOperator || labels[labelPartOf] != partOfValue {
		t.Fatalf("ownership labels = %v", labels)
	}
}

func TestExposureEnvironment(t *testing.T) {
	cases := []struct {
		name       string
		mutate     func(*joczboxv1alpha1.Workspace)
		baseDomain string
		wantPair   string
		wantWeb    string
		wantReason string
	}{
		{
			name:   "mode none asks for nothing",
			mutate: func(w *joczboxv1alpha1.Workspace) { w.Spec.Exposure.Mode = joczboxv1alpha1.ExposureModeNone },
		},
		{
			name:       "missing base domain is named",
			mutate:     func(w *joczboxv1alpha1.Workspace) { w.Spec.Exposure.Mode = joczboxv1alpha1.ExposureModeService },
			wantReason: joczboxv1alpha1.ReasonBaseDomainMissing,
		},
		{
			name: "spec base domain wins",
			mutate: func(w *joczboxv1alpha1.Workspace) {
				w.Spec.Exposure = joczboxv1alpha1.Exposure{
					Mode:       joczboxv1alpha1.ExposureModeService,
					BaseDomain: "spec.example",
				}
			},
			baseDomain: "flag.example",
			wantPair:   "https://default--acme--svc.spec.example/",
			wantWeb:    "https://default--acme--web.spec.example",
		},
		{
			name: "operator default is the fallback",
			mutate: func(w *joczboxv1alpha1.Workspace) {
				w.Spec.Exposure = joczboxv1alpha1.Exposure{
					Mode:        joczboxv1alpha1.ExposureModeService,
					ServiceName: "api",
				}
			},
			baseDomain: "flag.example",
			wantPair:   "https://default--acme--api.flag.example/",
			wantWeb:    "https://default--acme--web.flag.example",
		},
		{
			name: "empty mode behaves like the CRD default",
			mutate: func(w *joczboxv1alpha1.Workspace) {
				w.Spec.Exposure = joczboxv1alpha1.Exposure{BaseDomain: "gw.example"}
			},
			wantPair: "https://default--acme--svc.gw.example/",
			wantWeb:  "https://default--acme--web.gw.example",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			workspace := testWorkspace()
			tc.mutate(workspace)
			reconciler := NewWorkspaceReconciler(nil, nil)
			reconciler.GatewayBaseDomain = tc.baseDomain

			pair, web, err := reconciler.exposureEnvironment(workspace, "acme")
			if tc.wantReason != "" {
				conditionErr, ok := AsConditionError(err)
				if !ok || conditionErr.ConditionReason() != tc.wantReason {
					t.Fatalf("error = %v, want reason %s", err, tc.wantReason)
				}
				return
			}
			if err != nil {
				t.Fatalf("exposureEnvironment: %v", err)
			}
			if pair != tc.wantPair || web != tc.wantWeb {
				t.Fatalf("pair/web = %q/%q, want %q/%q", pair, web, tc.wantPair, tc.wantWeb)
			}
		})
	}
}

func policyConfigMap(name, document string) *corev1.ConfigMap {
	return &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "joczbox"},
		Data:       map[string]string{policyKey: document},
	}
}

func TestLoadPolicyProfile(t *testing.T) {
	t.Run("missing ConfigMap is transient", func(t *testing.T) {
		reconciler, _ := unitReconciler(t)
		_, err := reconciler.loadPolicyProfile(context.Background(), testWorkspace())
		conditionErr, ok := AsConditionError(err)
		if !ok || conditionErr.ConditionReason() != joczboxv1alpha1.ReasonReadFailed {
			t.Fatalf("error = %v, want %s", err, joczboxv1alpha1.ReasonReadFailed)
		}
		var validation *ValidationError
		if errors.As(err, &validation) {
			t.Fatal("a missing profile must retry, not wait for a new generation")
		}
	})

	t.Run("empty document is invalid", func(t *testing.T) {
		reconciler, _ := unitReconciler(t, policyConfigMap(DefaultPolicyProfile, "   "))
		_, err := reconciler.loadPolicyProfile(context.Background(), testWorkspace())
		conditionErr, ok := AsConditionError(err)
		if !ok || conditionErr.ConditionReason() != joczboxv1alpha1.ReasonValidationFailed {
			t.Fatalf("error = %v, want %s", err, joczboxv1alpha1.ReasonValidationFailed)
		}
	})

	t.Run("unparsable document is invalid", func(t *testing.T) {
		reconciler, _ := unitReconciler(t, policyConfigMap(DefaultPolicyProfile, "version: 1\nnetwork_policies:\n  x:\n    endpoints:\n      - host: example.com\n        port: 443\n"))
		_, err := reconciler.loadPolicyProfile(context.Background(), testWorkspace())
		conditionErr, ok := AsConditionError(err)
		if !ok || conditionErr.ConditionReason() != joczboxv1alpha1.ReasonValidationFailed {
			t.Fatalf("error = %v, want %s", err, joczboxv1alpha1.ReasonValidationFailed)
		}
	})

	t.Run("spec profile name is honoured", func(t *testing.T) {
		reconciler, _ := unitReconciler(t, policyConfigMap("custom-policy", testPolicyDoc))
		workspace := testWorkspace()
		workspace.Spec.PolicyProfile = "custom-policy"
		policy, err := reconciler.loadPolicyProfile(context.Background(), workspace)
		if err != nil {
			t.Fatalf("loadPolicyProfile: %v", err)
		}
		if policy.Version != 1 || policy.Filesystem == nil {
			t.Fatalf("policy = %+v", policy)
		}
	})
}

func TestCredentialsWarning(t *testing.T) {
	reconciler, _ := unitReconciler(t,
		&corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: "with-token", Namespace: "joczbox"},
			Data:       map[string][]byte{keyGitHubToken: []byte("token")},
		},
		&corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: "without-token", Namespace: "joczbox"},
			Data:       map[string][]byte{"OTHER": []byte("x")},
		},
	)

	workspace := testWorkspace()
	if warning := reconciler.credentialsWarning(context.Background(), workspace); warning != "" {
		t.Fatalf("an unreferenced Secret produced a warning: %q", warning)
	}

	workspace.Spec.Secrets.GitHub = "missing"
	if warning := reconciler.credentialsWarning(context.Background(), workspace); warning == "" {
		t.Fatal("a missing referenced Secret must warn")
	}

	workspace.Spec.Secrets.GitHub = "without-token"
	if warning := reconciler.credentialsWarning(context.Background(), workspace); warning == "" {
		t.Fatal("a Secret without the token key must warn")
	}

	workspace.Spec.Secrets.GitHub = "with-token"
	if warning := reconciler.credentialsWarning(context.Background(), workspace); warning != "" {
		t.Fatalf("a complete Secret warned: %q", warning)
	}
}

func TestReportBlocked(t *testing.T) {
	t.Run("validation waits for a new generation", func(t *testing.T) {
		workspace := testWorkspace()
		result := reportBlocked(workspace, 4, NewValidationError(joczboxv1alpha1.ReasonValidationFailed, "bad spec"), time.Minute)
		if !result.IsZero() {
			t.Fatalf("validation requeued: %+v", result)
		}
		expectConditionForTest(t, workspace, joczboxv1alpha1.ReasonValidationFailed)
	})

	t.Run("transient retries on the resync", func(t *testing.T) {
		workspace := testWorkspace()
		result := reportBlocked(workspace, 4,
			NewTransientError(joczboxv1alpha1.ReasonReadFailed, "gateway said maybe"), time.Minute)
		if result.RequeueAfter != time.Minute {
			t.Fatalf("requeue = %v, want 1m", result.RequeueAfter)
		}
		expectConditionForTest(t, workspace, joczboxv1alpha1.ReasonReadFailed)
	})

	t.Run("an unclassified error uses the create reason", func(t *testing.T) {
		workspace := testWorkspace()
		reportBlocked(workspace, 4, errors.New("boom"), time.Minute)
		expectConditionForTest(t, workspace, joczboxv1alpha1.ReasonCreateFailed)
	})
}

func expectConditionForTest(t *testing.T, workspace *joczboxv1alpha1.Workspace, reason string) {
	t.Helper()
	for _, conditionType := range []string{joczboxv1alpha1.ConditionDeployed, joczboxv1alpha1.ConditionReady} {
		condition := conditionAt(workspace, conditionType)
		if condition == nil {
			t.Fatalf("condition %s missing", conditionType)
		}
		if condition.Status != metav1.ConditionFalse || condition.Reason != reason {
			t.Fatalf("condition %s = %s/%s, want False/%s", conditionType, condition.Status, condition.Reason, reason)
		}
	}
	if workspace.Status.Phase != joczboxv1alpha1.WorkspacePhaseDegraded {
		t.Fatalf("phase = %s, want Degraded", workspace.Status.Phase)
	}
}

func TestCreateSandboxFailureBranches(t *testing.T) {
	record := hypershell.Gateway{Name: "openshell", Namespace: "openshell-abc"}

	newWorkspace := func() *joczboxv1alpha1.Workspace {
		workspace := testWorkspace()
		workspace.Status.SandboxName = "acme"
		workspace.Spec.Image.Digest = testDigest
		workspace.Spec.Exposure = joczboxv1alpha1.Exposure{
			Mode:       joczboxv1alpha1.ExposureModeService,
			BaseDomain: "gw.example",
		}
		return workspace
	}

	t.Run("no writer reports writes disabled", func(t *testing.T) {
		workspace := newWorkspace()
		reconciler, _ := unitCreateReconciler(t, workspace, interceptor.Funcs{})
		reconciler.UseWriter(nil)
		result, err := reconciler.createSandbox(context.Background(), workspace, record, 1)
		if err != nil {
			t.Fatalf("createSandbox: %v", err)
		}
		if result.RequeueAfter == 0 {
			t.Fatal("a disabled write path must retry on the resync")
		}
		condition := conditionAt(workspace, joczboxv1alpha1.ConditionDeployed)
		if condition == nil || condition.Reason != joczboxv1alpha1.ReasonWritesDisabled {
			t.Fatalf("Deployed = %+v", condition)
		}
	})

	t.Run("an unresolved image blocks the create", func(t *testing.T) {
		workspace := newWorkspace()
		workspace.Spec.Image = joczboxv1alpha1.ImageSpec{}
		reconciler, writer := unitCreateReconciler(t, workspace, interceptor.Funcs{})
		result, err := reconciler.createSandbox(context.Background(), workspace, record, 1)
		if err != nil {
			t.Fatalf("createSandbox: %v", err)
		}
		if !result.IsZero() {
			t.Fatalf("a validation failure must not requeue: %+v", result)
		}
		expectConditionForTest(t, workspace, joczboxv1alpha1.ReasonValidationFailed)
		if created, _ := writer.Snapshot(); len(created) != 0 {
			t.Fatalf("created %d sandboxes without an image", len(created))
		}
	})

	t.Run("a missing policy profile blocks the create", func(t *testing.T) {
		workspace := newWorkspace()
		reconciler, writer := unitReconcilerWith(t, interceptor.Funcs{}, workspace)
		_, err := reconciler.createSandbox(context.Background(), workspace, record, 1)
		if err != nil {
			t.Fatalf("createSandbox: %v", err)
		}
		if created, _ := writer.Snapshot(); len(created) != 0 {
			t.Fatalf("created %d sandboxes without a policy", len(created))
		}
	})

	t.Run("a missing base domain blocks the create", func(t *testing.T) {
		workspace := newWorkspace()
		workspace.Spec.Exposure.BaseDomain = ""
		reconciler, _ := unitCreateReconciler(t, workspace, interceptor.Funcs{})
		_, err := reconciler.createSandbox(context.Background(), workspace, record, 1)
		if err != nil {
			t.Fatalf("createSandbox: %v", err)
		}
		expectConditionForTest(t, workspace, joczboxv1alpha1.ReasonBaseDomainMissing)
	})

	t.Run("a concurrent create is not retried immediately", func(t *testing.T) {
		workspace := newWorkspace()
		reconciler, writer := unitCreateReconciler(t, workspace, interceptor.Funcs{})
		writer.CreateFn = func(context.Context, string, gateway.CreateSpec) (gateway.Sandbox, error) {
			return gateway.Sandbox{}, gateway.ErrAlreadyExists
		}
		result, err := reconciler.createSandbox(context.Background(), workspace, record, 1)
		if err != nil {
			t.Fatalf("createSandbox: %v", err)
		}
		if result.RequeueAfter == 0 {
			t.Fatal("a collision must be re-read, not created again")
		}
		if created, _ := writer.Snapshot(); len(created) != 1 {
			t.Fatalf("create calls = %d, want 1", len(created))
		}
	})

	t.Run("a rejected credential is reported as reachability", func(t *testing.T) {
		workspace := newWorkspace()
		reconciler, writer := unitCreateReconciler(t, workspace, interceptor.Funcs{})
		writer.CreateFn = func(context.Context, string, gateway.CreateSpec) (gateway.Sandbox, error) {
			return gateway.Sandbox{}, gateway.ErrUnauthenticated
		}
		if _, err := reconciler.createSandbox(context.Background(), workspace, record, 1); err != nil {
			t.Fatalf("createSandbox: %v", err)
		}
		condition := conditionAt(workspace, joczboxv1alpha1.ConditionGatewayReachable)
		if condition == nil || condition.Reason != joczboxv1alpha1.ReasonGatewayUnauthenticated {
			t.Fatalf("GatewayReachable = %+v", condition)
		}
	})

	t.Run("a gateway-side failure is a create failure", func(t *testing.T) {
		workspace := newWorkspace()
		reconciler, writer := unitCreateReconciler(t, workspace, interceptor.Funcs{})
		writer.CreateFn = func(context.Context, string, gateway.CreateSpec) (gateway.Sandbox, error) {
			return gateway.Sandbox{}, gateway.ErrInvalid
		}
		result, err := reconciler.createSandbox(context.Background(), workspace, record, 1)
		if err != nil {
			t.Fatalf("createSandbox: %v", err)
		}
		if result.RequeueAfter == 0 {
			t.Fatal("a create failure must retry on the resync")
		}
		expectConditionForTest(t, workspace, joczboxv1alpha1.ReasonCreateFailed)
	})
}

// unitCreateReconciler seeds the workspace and the policy profile, then builds a
// reconciler with a recording writer.
func unitCreateReconciler(t *testing.T, workspace *joczboxv1alpha1.Workspace, funcs interceptor.Funcs) (*WorkspaceReconciler, *gateway.FakeWriter) {
	t.Helper()
	return unitReconcilerWith(t, funcs, workspace, policyConfigMap(DefaultPolicyProfile, testPolicyDoc))
}

// unitReconciler builds a reconciler over a fake client with a recording writer.
func unitReconciler(t *testing.T, objects ...client.Object) (*WorkspaceReconciler, *gateway.FakeWriter) {
	t.Helper()
	scheme := unitScheme(t)
	reader := fake.NewClientBuilder().WithScheme(scheme).WithObjects(objects...).Build()
	reconciler := NewWorkspaceReconciler(reader, scheme)
	writer := &gateway.FakeWriter{}
	reconciler.UseWriter(writer)
	return reconciler, writer
}

func unitScheme(t *testing.T) *runtime.Scheme {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatalf("core scheme: %v", err)
	}
	if err := rbacv1.AddToScheme(scheme); err != nil {
		t.Fatalf("rbac scheme: %v", err)
	}
	if err := joczboxv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatalf("joczbox scheme: %v", err)
	}
	return scheme
}

// conditionAt returns a condition without failing the test when it is absent.
func conditionAt(workspace *joczboxv1alpha1.Workspace, conditionType string) *metav1.Condition {
	for i := range workspace.Status.Conditions {
		if workspace.Status.Conditions[i].Type == conditionType {
			return &workspace.Status.Conditions[i]
		}
	}
	return nil
}
