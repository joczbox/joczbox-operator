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

package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	joczboxv1alpha1 "github.com/joczbox/joczbox-operator/api/v1alpha1"
	"github.com/joczbox/joczbox-operator/internal/controller"
	"github.com/joczbox/joczbox-operator/internal/gateway"
)

func verifyTestScheme(t *testing.T) *runtime.Scheme {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(scheme); err != nil {
		t.Fatalf("client scheme: %v", err)
	}
	if err := joczboxv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatalf("joczbox scheme: %v", err)
	}
	return scheme
}

func healthyWorkspace() *joczboxv1alpha1.Workspace {
	return &joczboxv1alpha1.Workspace{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "demo",
			Namespace:  "joczbox",
			Finalizers: []string{controller.FinalizerName},
		},
		Spec: joczboxv1alpha1.WorkspaceSpec{
			Org: "github.com/demo",
			Exposure: joczboxv1alpha1.Exposure{
				Mode:       joczboxv1alpha1.ExposureModeService,
				Port:       15000,
				BaseDomain: "gw.example",
			},
		},
		Status: joczboxv1alpha1.WorkspaceStatus{
			Phase:           joczboxv1alpha1.WorkspacePhaseReady,
			SandboxName:     "demo",
			ImageDigest:     "quay.io/example/image@sha256:abc",
			PolicyVersion:   1,
			ExposedServices: []joczboxv1alpha1.ExposedService{{Name: "svc", Port: 15000, URL: "https://example.test/"}},
			Gateway:         joczboxv1alpha1.GatewayState{Name: "gw", Namespace: "gw-ns"},
			Conditions: []metav1.Condition{
				{Type: joczboxv1alpha1.ConditionReady, Status: metav1.ConditionTrue, Reason: joczboxv1alpha1.ReasonReconciled},
				{Type: joczboxv1alpha1.ConditionExposed, Status: metav1.ConditionTrue, Reason: joczboxv1alpha1.ReasonExposureReady},
			},
		},
	}
}

func routeObject(host, status string) *unstructured.Unstructured {
	conditions := []any{
		map[string]any{"type": "Accepted", "status": status},
		map[string]any{"type": "ResolvedRefs", "status": status},
	}
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": controller.HTTPRouteGVK.Group + "/" + controller.HTTPRouteGVK.Version,
		"kind":       controller.HTTPRouteGVK.Kind,
		"metadata":   map[string]any{"name": "demo-services", "namespace": "gw-ns"},
		"spec":       map[string]any{"hostnames": []any{host}},
		"status": map[string]any{"parents": []any{
			map[string]any{"conditions": conditions},
		}},
	}}
}

func policyObject() *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": controller.BackendTrafficPolicyGVK.Group + "/" + controller.BackendTrafficPolicyGVK.Version,
		"kind":       controller.BackendTrafficPolicyGVK.Kind,
		"metadata":   map[string]any{"name": "demo-streaming", "namespace": "gw-ns"},
	}}
}

func pairingSecret(expires time.Time, url string) *corev1.Secret {
	annotations := map[string]string{}
	if !expires.IsZero() {
		annotations[controller.PairingExpiresAnnotation] = expires.Format(time.RFC3339)
	}
	return &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name: controller.PairingSecretPrefix + "demo", Namespace: "joczbox", Annotations: annotations,
		},
		Data: map[string][]byte{controller.PairingKeyURL: []byte(url)},
	}
}

// newVerifyReader builds a fake reader whose unstructured reads come from the map,
// so the Gateway API CRDs are not needed.
func newVerifyReader(t *testing.T, objects []client.Object, unstructuredObjects map[string]*unstructured.Unstructured) client.Reader {
	t.Helper()
	return fake.NewClientBuilder().
		WithScheme(verifyTestScheme(t)).
		WithObjects(objects...).
		WithInterceptorFuncs(interceptor.Funcs{
			Get: func(ctx context.Context, underlying client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
				if target, ok := obj.(*unstructured.Unstructured); ok {
					object, found := unstructuredObjects[key.Name]
					if !found {
						return apierrors.NewNotFound(schema.GroupResource{Resource: strings.ToLower(target.GetKind())}, key.Name)
					}
					object.DeepCopyInto(target)
					return nil
				}
				return underlying.Get(ctx, key, obj, opts...)
			},
		}).
		Build()
}

func healthyGateway() *gateway.Fake {
	return &gateway.Fake{
		GetSandboxFn: func(_ context.Context, name string) (gateway.Sandbox, error) {
			return gateway.Sandbox{Name: name, Phase: "Ready", PolicyVersion: 1}, nil
		},
		PolicyStatusFn: func(context.Context, string) (gateway.PolicyStatus, error) {
			return gateway.PolicyStatus{Version: 1, Loaded: true}, nil
		},
	}
}

func TestVerifyWorkspaceHealthy(t *testing.T) {
	workspace := healthyWorkspace()
	reader := newVerifyReader(t, []client.Object{workspace, pairingSecret(time.Now().Add(time.Minute), "https://example.test/pair")},
		map[string]*unstructured.Unstructured{
			"demo-services":  routeObject("default--demo--svc.gw.example", "True"),
			"demo-streaming": policyObject(),
		})

	reports := verifyWorkspaces(context.Background(), reader, healthyGateway(), "joczbox", verifyChecks{all: true})
	if len(reports) != 1 {
		t.Fatalf("reports = %d, want 1", len(reports))
	}
	report := reports[0]
	if len(report.failures) != 0 || len(report.warnings) != 0 {
		t.Fatalf("failures=%v warnings=%v", report.failures, report.warnings)
	}
	if !strings.Contains(report.summary, "exposure=exposed") || !strings.Contains(report.summary, "route=ok") {
		t.Fatalf("summary = %q", report.summary)
	}
}

func TestVerifyWorkspaceFailures(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*joczboxv1alpha1.Workspace, map[string]*unstructured.Unstructured, []client.Object) ([]client.Object, map[string]*unstructured.Unstructured)
		want   string
	}{
		{
			name: "created workspace without a finalizer",
			mutate: func(ws *joczboxv1alpha1.Workspace, routes map[string]*unstructured.Unstructured, objects []client.Object) ([]client.Object, map[string]*unstructured.Unstructured) {
				ws.Finalizers = nil
				objects[0] = ws
				return objects, routes
			},
			want: "no deletion finalizer",
		},
		{
			name: "exposed port mismatch",
			mutate: func(ws *joczboxv1alpha1.Workspace, routes map[string]*unstructured.Unstructured, objects []client.Object) ([]client.Object, map[string]*unstructured.Unstructured) {
				ws.Status.ExposedServices[0].Port = 8080
				objects[0] = ws
				return objects, routes
			},
			want: "reports port 8080",
		},
		{
			name: "route not accepted",
			mutate: func(_ *joczboxv1alpha1.Workspace, routes map[string]*unstructured.Unstructured, objects []client.Object) ([]client.Object, map[string]*unstructured.Unstructured) {
				routes["demo-services"] = routeObject("host.example", "False")
				return objects, routes
			},
			want: "is not Accepted",
		},
		{
			name: "missing streaming policy",
			mutate: func(_ *joczboxv1alpha1.Workspace, routes map[string]*unstructured.Unstructured, objects []client.Object) ([]client.Object, map[string]*unstructured.Unstructured) {
				delete(routes, "demo-streaming")
				return objects, routes
			},
			want: "streaming is missing",
		},
		{
			name: "policy not reported",
			mutate: func(ws *joczboxv1alpha1.Workspace, routes map[string]*unstructured.Unstructured, objects []client.Object) ([]client.Object, map[string]*unstructured.Unstructured) {
				ws.Status.PolicyVersion = 0
				objects[0] = ws
				return objects, routes
			},
			want: "policy version is not reported",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			workspace := healthyWorkspace()
			objects := []client.Object{workspace, pairingSecret(time.Now().Add(time.Minute), "https://example.test/pair")}
			routes := map[string]*unstructured.Unstructured{
				"demo-services":  routeObject("default--demo--svc.gw.example", "True"),
				"demo-streaming": policyObject(),
			}
			objects, routes = tc.mutate(workspace, routes, objects)
			reader := newVerifyReader(t, objects, routes)

			reports := verifyWorkspaces(context.Background(), reader, healthyGateway(), "joczbox", verifyChecks{all: true})
			joined := strings.Join(reports[0].failures, "\n")
			if !strings.Contains(joined, tc.want) {
				t.Fatalf("failures = %v, want %q", reports[0].failures, tc.want)
			}
		})
	}
}

func TestVerifyWorkspacePairingWarningsAndFailures(t *testing.T) {
	cases := []struct {
		name     string
		secret   *corev1.Secret
		wantFail string
		wantWarn string
	}{
		{
			name:     "stale link is a warning",
			secret:   pairingSecret(time.Now().Add(-time.Minute), "https://example.test/pair"),
			wantWarn: "expired",
		},
		{
			name:     "missing Secret is a warning",
			secret:   nil,
			wantWarn: "absent",
		},
		{
			name:     "missing expiry is drift",
			secret:   pairingSecret(time.Time{}, "https://example.test/pair"),
			wantFail: "invalid",
		},
		{
			name:     "empty url is drift",
			secret:   pairingSecret(time.Now().Add(time.Minute), ""),
			wantFail: "invalid",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			workspace := healthyWorkspace()
			objects := []client.Object{workspace}
			if tc.secret != nil {
				objects = append(objects, tc.secret)
			}
			reader := newVerifyReader(t, objects, map[string]*unstructured.Unstructured{
				"demo-services":  routeObject("default--demo--svc.gw.example", "True"),
				"demo-streaming": policyObject(),
			})

			reports := verifyWorkspaces(context.Background(), reader, healthyGateway(), "joczbox", verifyChecks{all: true})
			if tc.wantFail != "" {
				if !strings.Contains(strings.Join(reports[0].failures, "\n"), tc.wantFail) {
					t.Fatalf("failures = %v, want %q", reports[0].failures, tc.wantFail)
				}
				return
			}
			if len(reports[0].failures) != 0 {
				t.Fatalf("failures = %v, want none", reports[0].failures)
			}
			if !strings.Contains(strings.Join(reports[0].warnings, "\n"), tc.wantWarn) {
				t.Fatalf("warnings = %v, want %q", reports[0].warnings, tc.wantWarn)
			}
		})
	}
}

func TestVerifyWorkspaceAdoptedCarriesNoFinalizer(t *testing.T) {
	workspace := healthyWorkspace()
	workspace.Finalizers = []string{controller.FinalizerName}
	workspace.Status.ImageDigest = ""
	workspace.Spec.Sandbox.Name = "legacy"
	workspace.Annotations = map[string]string{joczboxv1alpha1.AnnotationAdoptUnmarked: "true"}
	reader := newVerifyReader(t, []client.Object{workspace, pairingSecret(time.Now().Add(time.Minute), "https://example.test/pair")},
		map[string]*unstructured.Unstructured{
			"demo-services":  routeObject("default--demo--svc.gw.example", "True"),
			"demo-streaming": policyObject(),
		})

	reports := verifyWorkspaces(context.Background(), reader, healthyGateway(), "joczbox", verifyChecks{all: true})
	if !strings.Contains(strings.Join(reports[0].failures, "\n"), "adopted workspace carries") {
		t.Fatalf("failures = %v", reports[0].failures)
	}
}

func TestVerifyWorkspaceHostProbe(t *testing.T) {
	status := http.StatusOK
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
	}))
	defer server.Close()
	host := strings.TrimPrefix(server.URL, "https://")

	workspace := healthyWorkspace()
	reader := newVerifyReader(t, []client.Object{workspace, pairingSecret(time.Now().Add(time.Minute), "https://example.test/pair")},
		map[string]*unstructured.Unstructured{
			"demo-services":  routeObject(host, "True"),
			"demo-streaming": policyObject(),
		})

	checks := verifyChecks{all: true, checkHost: true, httpClient: server.Client()}
	reports := verifyWorkspaces(context.Background(), reader, healthyGateway(), "joczbox", checks)
	if len(reports[0].failures) != 0 {
		t.Fatalf("failures = %v", reports[0].failures)
	}

	status = http.StatusServiceUnavailable
	reports = verifyWorkspaces(context.Background(), reader, healthyGateway(), "joczbox", checks)
	if !strings.Contains(strings.Join(reports[0].failures, "\n"), "returned 503") {
		t.Fatalf("failures = %v", reports[0].failures)
	}
}

func TestVerifySelection(t *testing.T) {
	workspace := healthyWorkspace()
	reader := newVerifyReader(t, []client.Object{workspace},
		map[string]*unstructured.Unstructured{
			"demo-services":  routeObject("host.example", "True"),
			"demo-streaming": policyObject(),
		})

	reports := verifyWorkspaces(context.Background(), reader, healthyGateway(), "joczbox",
		verifyChecks{workspace: "missing"})
	if len(reports) != 1 || !strings.Contains(strings.Join(reports[0].failures, "\n"), "cannot read workspace") {
		t.Fatalf("reports = %+v", reports)
	}

	reports = verifyWorkspaces(context.Background(), reader, healthyGateway(), "joczbox",
		verifyChecks{all: false})
	if len(reports) != 1 || !strings.Contains(strings.Join(reports[0].failures, "\n"), "no workspace selected") {
		t.Fatalf("reports = %+v", reports)
	}
}
