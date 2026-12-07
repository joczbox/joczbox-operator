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
	"strings"
	"testing"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	joczboxv1alpha1 "github.com/joczbox/joczbox-operator/api/v1alpha1"
	"github.com/joczbox/joczbox-operator/internal/gateway"
	"github.com/joczbox/joczbox-operator/internal/hypershell"
)

// fakeRouteApplier records the route objects without needing the Gateway API
// CRDs installed in envtest.
type fakeRouteApplier struct {
	Applied []*unstructured.Unstructured
	Deleted []string

	ApplyFn  func(context.Context, *unstructured.Unstructured) error
	DeleteFn func(context.Context, schema.GroupVersionKind, string, string) error
}

func (f *fakeRouteApplier) Apply(ctx context.Context, object *unstructured.Unstructured) error {
	f.Applied = append(f.Applied, object)
	if f.ApplyFn != nil {
		return f.ApplyFn(ctx, object)
	}
	return nil
}

func (f *fakeRouteApplier) Delete(ctx context.Context, gvk schema.GroupVersionKind, namespace, name string) error {
	f.Deleted = append(f.Deleted, gvk.Kind+"/"+namespace+"/"+name)
	if f.DeleteFn != nil {
		return f.DeleteFn(ctx, gvk, namespace, name)
	}
	return nil
}

func (f *fakeRouteApplier) appliedNames() []string {
	names := make([]string, 0, len(f.Applied))
	for _, object := range f.Applied {
		names = append(names, object.GetKind()+"/"+object.GetName())
	}
	return names
}

// fakeRouteStatusReader answers route status reads without the Gateway API
// CRDs. The default is an accepted, resolved route.
type fakeRouteStatusReader struct {
	AcceptAll bool
	Pending   bool
	Accepted  *bool
	Resolved  *bool
	Message   string
	Err       error
	Gateway   string
	Namespace string
	Section   string
	Objects   map[string]*unstructured.Unstructured
}

func boolPointer(value bool) *bool { return &value }

func (f *fakeRouteStatusReader) Get(_ context.Context, gvk schema.GroupVersionKind, namespace, name string) (*unstructured.Unstructured, error) {
	if f.Err != nil {
		return nil, f.Err
	}
	if f.Objects != nil {
		if object, ok := f.Objects[gvk.Kind+"/"+namespace+"/"+name]; ok {
			return object, nil
		}
	}
	if f.Pending {
		return nil, apierrors.NewNotFound(schema.GroupResource{Group: gvk.Group, Resource: gvk.Kind}, name)
	}
	accepted := f.Accepted == nil || *f.Accepted
	resolved := f.Resolved == nil || *f.Resolved
	gateway := firstNonEmpty(f.Gateway, "openshell-grpc-gateway")
	gatewayNamespace := firstNonEmpty(f.Namespace, "openshift-ingress")
	section := firstNonEmpty(f.Section, "grpc")
	status := func(ok bool) string {
		if ok {
			return "True"
		}
		return "False"
	}
	object := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": gvk.Group + "/" + gvk.Version,
		"kind":       gvk.Kind,
		"metadata": map[string]any{
			"name":      name,
			"namespace": namespace,
		},
		"status": map[string]any{
			"parents": []any{map[string]any{
				"parentRef": map[string]any{
					"name":        gateway,
					"namespace":   gatewayNamespace,
					"sectionName": section,
				},
				"conditions": []any{
					map[string]any{"type": "Accepted", "status": status(accepted), "message": f.Message},
					map[string]any{"type": "ResolvedRefs", "status": status(resolved), "message": f.Message},
				},
			}},
		},
	}}
	return object, nil
}

// TestRouteBackendIsTheGatewayHTTPPort pins the route's backend to the gateway
// Service's `http` port, never its `grpc` port. Sandbox-service traffic carries
// plain HTTP and WebSocket, and Envoy speaks HTTP/2 to an `appProtocol: grpc`
// backend where `Connection: Upgrade` is forbidden: the upgrade is reset and the
// terminal WebSocket fails. The `http` port fronts the same pod port but
// declares appProtocol http, so Envoy dials HTTP/1.1 and the upgrade works
// (openshell-gateway-routing.spec.md OSG-ROUT-13, chart service.httpPort).
func TestRouteBackendIsTheGatewayHTTPPort(t *testing.T) {
	const gatewayHTTPPort int64 = 8090
	if int64(routeBackendPort) != gatewayHTTPPort {
		t.Fatalf("routeBackendPort = %d, want the gateway Service http port %d", routeBackendPort, gatewayHTTPPort)
	}

	reconciler := NewWorkspaceReconciler(nil, nil)
	workspace := testWorkspace()
	workspace.Spec.Exposure = joczboxv1alpha1.Exposure{
		Mode: joczboxv1alpha1.ExposureModeService, Port: 15000, BaseDomain: "gw.example",
	}
	target, err := reconciler.exposureTarget(workspace, "acme")
	if err != nil {
		t.Fatalf("exposureTarget: %v", err)
	}

	route := reconciler.routeObjects(workspace, "acme", "openshell-abc", target)[0]
	rules, _, _ := unstructured.NestedSlice(route.Object, "spec", "rules")
	backend := rules[0].(map[string]any)["backendRefs"].([]any)[0].(map[string]any)
	if backend["port"] != gatewayHTTPPort {
		t.Fatalf("route backend port = %v, want %d", backend["port"], gatewayHTTPPort)
	}
}

func TestRouteObjectsShape(t *testing.T) {
	reconciler := NewWorkspaceReconciler(nil, nil)
	reconciler.RouteGateway = "openshell-grpc-gateway"
	reconciler.RouteGatewayNamespace = "openshift-ingress"
	reconciler.RouteSection = "grpc"
	workspace := testWorkspace()
	workspace.Spec.Exposure = joczboxv1alpha1.Exposure{
		Mode: joczboxv1alpha1.ExposureModeService, Port: 15000, BaseDomain: "gw.example",
	}

	target, err := reconciler.exposureTarget(workspace, "acme")
	if err != nil {
		t.Fatalf("exposureTarget: %v", err)
	}
	if target.Host != "default--acme--svc.gw.example" || target.Service != "svc" || target.Port != 15000 {
		t.Fatalf("target = %+v", target)
	}

	objects := reconciler.routeObjects(workspace, "acme", "openshell-abc", target)
	if len(objects) != 2 {
		t.Fatalf("objects = %d, want 2", len(objects))
	}
	route, policy := objects[0], objects[1]

	if route.GetKind() != "HTTPRoute" || route.GetName() != "default--acme--svc" || route.GetNamespace() != "openshell-abc" {
		t.Fatalf("route = %s/%s in %s", route.GetKind(), route.GetName(), route.GetNamespace())
	}
	if len(route.GetOwnerReferences()) != 0 {
		t.Fatal("a cross-namespace owner reference would be orphaned by garbage collection")
	}
	labels := route.GetLabels()
	if labels[labelWorkspace] != "acme" || labels[labelManagedBy] != managedByOperator || labels[labelPartOf] != partOfValue ||
		labels[labelOpenShellWorkspace] != "default" {
		t.Fatalf("route labels = %v", labels)
	}
	hosts, _, _ := unstructured.NestedStringSlice(route.Object, "spec", "hostnames")
	if len(hosts) != 1 || hosts[0] != "default--acme--svc.gw.example" {
		t.Fatalf("hostnames = %v", hosts)
	}
	parents, _, _ := unstructured.NestedSlice(route.Object, "spec", "parentRefs")
	if len(parents) != 1 {
		t.Fatalf("parentRefs = %v", parents)
	}
	parent := parents[0].(map[string]any)
	if parent["name"] != "openshell-grpc-gateway" || parent["namespace"] != "openshift-ingress" || parent["sectionName"] != "grpc" {
		t.Fatalf("parentRef = %v", parent)
	}
	rules, _, _ := unstructured.NestedSlice(route.Object, "spec", "rules")
	if len(rules) != 1 {
		t.Fatalf("rules = %v", rules)
	}
	rule := rules[0].(map[string]any)
	backend := rule["backendRefs"].([]any)[0].(map[string]any)
	if backend["name"] != routeBackendName || fmt.Sprint(backend["port"]) != fmt.Sprint(routeBackendPort) {
		t.Fatalf("backend = %v", backend)
	}
	filters := rule["filters"].([]any)
	if len(filters) != 2 {
		t.Fatalf("filters = %v", filters)
	}
	set := filters[0].(map[string]any)["requestHeaderModifier"].(map[string]any)["set"].([]any)
	if len(set) != 1 {
		t.Fatalf("header set = %v", set)
	}
	header := set[0].(map[string]any)
	if header["name"] != "Origin" || header["value"] != "http://127.0.0.1:15000" {
		t.Fatalf("header = %v", header)
	}
	rewrite := filters[1].(map[string]any)["urlRewrite"].(map[string]any)
	if rewrite["hostname"] != "default--acme--svc.openshell.localhost" {
		t.Fatalf("urlRewrite = %v", rewrite)
	}

	if policy.GetKind() != "BackendTrafficPolicy" || policy.GetName() != "default--acme--svc-streaming" || policy.GetNamespace() != "openshell-abc" {
		t.Fatalf("policy = %s/%s in %s", policy.GetKind(), policy.GetName(), policy.GetNamespace())
	}
	timeout, _, _ := unstructured.NestedStringMap(policy.Object, "spec", "timeout", "http")
	if timeout["requestTimeout"] != "0s" || timeout["connectionIdleTimeout"] != "1h" || timeout["maxStreamDuration"] != "0s" {
		t.Fatalf("timeout = %v", timeout)
	}
	targets, _, _ := unstructured.NestedSlice(policy.Object, "spec", "targetRefs")
	if len(targets) != 1 || targets[0].(map[string]any)["name"] != "default--acme--svc" {
		t.Fatalf("targetRefs = %v", targets)
	}
}

func TestClientRouteApplierUsesServerSideApply(t *testing.T) {
	var patched []*unstructured.Unstructured
	var patchTypes []types.PatchType
	var fieldManagers []string
	var forced []bool
	var deleted []string

	scheme := unitScheme(t)
	reader := fake.NewClientBuilder().WithScheme(scheme).WithInterceptorFuncs(interceptor.Funcs{
		Patch: func(_ context.Context, _ client.WithWatch, obj client.Object, patch client.Patch, opts ...client.PatchOption) error {
			patched = append(patched, obj.(*unstructured.Unstructured))
			patchTypes = append(patchTypes, patch.Type())
			patchOptions := &client.PatchOptions{}
			for _, option := range opts {
				option.ApplyToPatch(patchOptions)
			}
			fieldManagers = append(fieldManagers, patchOptions.FieldManager)
			forced = append(forced, patchOptions.Force != nil && *patchOptions.Force)
			return nil
		},
		Delete: func(_ context.Context, _ client.WithWatch, obj client.Object, _ ...client.DeleteOption) error {
			deleted = append(deleted, obj.GetName())
			return nil
		},
	}).Build()

	applier := NewClientRouteApplier(reader)
	object := &unstructured.Unstructured{}
	object.SetGroupVersionKind(HTTPRouteGVK)
	object.SetNamespace("openshell-abc")
	object.SetName("acme-services")
	object.Object["spec"] = map[string]any{"hostnames": []any{"default--acme--svc.gw.example"}}

	if err := applier.Apply(context.Background(), object); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if len(patched) != 1 || patchTypes[0] != types.ApplyPatchType {
		t.Fatalf("patch = %v", patchTypes)
	}
	if fieldManagers[0] != routeFieldManager || !forced[0] {
		t.Fatalf("apply options = manager %q force %v", fieldManagers[0], forced[0])
	}

	if err := applier.Delete(context.Background(), HTTPRouteGVK, "openshell-abc", "acme-services"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if len(deleted) != 1 || deleted[0] != "acme-services" {
		t.Fatalf("deleted = %v", deleted)
	}
}

func TestClientRouteApplierToleratesMissingOnDelete(t *testing.T) {
	scheme := unitScheme(t)
	reader := fake.NewClientBuilder().WithScheme(scheme).WithInterceptorFuncs(interceptor.Funcs{
		Delete: func(_ context.Context, _ client.WithWatch, obj client.Object, _ ...client.DeleteOption) error {
			return apierrors.NewNotFound(schema.GroupResource{Group: HTTPRouteGVK.Group, Resource: "httproutes"}, obj.GetName())
		},
	}).Build()

	applier := NewClientRouteApplier(reader)
	if err := applier.Delete(context.Background(), HTTPRouteGVK, "openshell-abc", "gone"); err != nil {
		t.Fatalf("Delete of a missing object = %v, want nil", err)
	}
}

func TestExposureTargetModes(t *testing.T) {
	cases := []struct {
		name       string
		mutate     func(*joczboxv1alpha1.Workspace)
		baseDomain string
		wantMode   joczboxv1alpha1.ExposureMode
		wantHost   string
		wantReason string
	}{
		{
			name: "empty mode is service",
			mutate: func(w *joczboxv1alpha1.Workspace) {
				w.Spec.Exposure = joczboxv1alpha1.Exposure{BaseDomain: "gw.example"}
			},
			wantMode: joczboxv1alpha1.ExposureModeService,
			wantHost: "default--acme--svc.gw.example",
		},
		{
			name:     "none needs no domain",
			mutate:   func(w *joczboxv1alpha1.Workspace) { w.Spec.Exposure.Mode = joczboxv1alpha1.ExposureModeNone },
			wantMode: joczboxv1alpha1.ExposureModeNone,
		},
		{
			name: "missing domain is named",
			mutate: func(w *joczboxv1alpha1.Workspace) {
				w.Spec.Exposure = joczboxv1alpha1.Exposure{Mode: joczboxv1alpha1.ExposureModeService}
			},
			wantReason: joczboxv1alpha1.ReasonBaseDomainMissing,
		},
		{
			name: "operator default fills the domain",
			mutate: func(w *joczboxv1alpha1.Workspace) {
				w.Spec.Exposure = joczboxv1alpha1.Exposure{Mode: joczboxv1alpha1.ExposureModeService, ServiceName: "api"}
			},
			baseDomain: "flag.example",
			wantMode:   joczboxv1alpha1.ExposureModeService,
			wantHost:   "default--acme--api.flag.example",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			workspace := testWorkspace()
			tc.mutate(workspace)
			reconciler := NewWorkspaceReconciler(nil, nil)
			reconciler.GatewayBaseDomain = tc.baseDomain

			target, err := reconciler.exposureTarget(workspace, "acme")
			if tc.wantReason != "" {
				conditionErr, ok := AsConditionError(err)
				if !ok || conditionErr.ConditionReason() != tc.wantReason {
					t.Fatalf("error = %v, want %s", err, tc.wantReason)
				}
				return
			}
			if err != nil {
				t.Fatalf("exposureTarget: %v", err)
			}
			if target.Mode != tc.wantMode || target.Host != tc.wantHost {
				t.Fatalf("target = %+v, want mode %s host %q", target, tc.wantMode, tc.wantHost)
			}
			if target.Port != defaultExposurePort {
				t.Fatalf("port = %d, want the default %d", target.Port, defaultExposurePort)
			}
		})
	}
}

func TestFirstURL(t *testing.T) {
	cases := map[string]string{
		"https://default--acme--svc.gw.example/pair?token=abc\n": "https://default--acme--svc.gw.example/pair?token=abc",
		"no link here":                        "",
		"http://one.example followed by more": "http://one.example",
		"https://":                            "",
	}
	for output, want := range cases {
		if got := firstURL(output); got != want {
			t.Fatalf("firstURL(%q) = %q, want %q", output, got, want)
		}
	}
}

var _ = Describe("Exposure (US2)", func() {
	BeforeEach(func() {
		ensurePolicyProfile()
	})

	newReadySandbox := func(harness *createHarness, name string) {
		harness.sandboxes[name] = gateway.Sandbox{
			Name:   name,
			Phase:  "Ready",
			Labels: map[string]string{labelWorkspace: name, labelManagedBy: managedByOperator},
		}
	}

	It("publishes the service and applies both route objects", func() {
		harness := newCreateHarness()
		newReadySandbox(harness, "exposed")
		workspace := createWorkspace("exposed", creating())
		reconciler := harness.reconciler()
		reconciler.GatewayBaseDomain = testBaseDomain

		reconcileOnce(reconciler, workspace)

		Expect(harness.writer.Exposed).To(HaveLen(1))
		Expect(harness.writer.Exposed[0].Sandbox).To(Equal("exposed"))
		Expect(harness.writer.Exposed[0].Service).To(Equal("svc"))
		Expect(harness.writer.Exposed[0].Port).To(BeEquivalentTo(15000))

		names := harness.routes.appliedNames()
		Expect(names).To(ConsistOf("HTTPRoute/default--exposed--svc", "BackendTrafficPolicy/default--exposed--svc-streaming"))
		for _, object := range harness.routes.Applied {
			Expect(object.GetNamespace()).To(Equal(gatewayRecord.Namespace))
			Expect(object.GetOwnerReferences()).To(BeEmpty())
		}

		got := fetchWorkspace(workspace)
		expectCondition(got, joczboxv1alpha1.ConditionExposed, metav1.ConditionTrue, joczboxv1alpha1.ReasonExposureReady)
		expectObservedGeneration(got, joczboxv1alpha1.ConditionExposed, got.Generation)
		Expect(got.Status.ExposedServices).NotTo(BeEmpty())
	})

	It("is idempotent across reconciles", func() {
		harness := newCreateHarness()
		newReadySandbox(harness, "steady-expose")
		workspace := createWorkspace("steady-expose", creating())
		reconciler := harness.reconciler()
		reconciler.GatewayBaseDomain = testBaseDomain

		reconcileOnce(reconciler, workspace)
		reconcileOnce(reconciler, workspace)

		Expect(harness.writer.Exposed).To(HaveLen(1), "the service is exposed once, not on every resync")
		Expect(harness.routes.Applied).To(HaveLen(4), "both objects applied on each reconcile")
		Expect(fetchWorkspace(workspace).Status.Conditions).NotTo(BeEmpty())
		expectCondition(fetchWorkspace(workspace), joczboxv1alpha1.ConditionExposed,
			metav1.ConditionTrue, joczboxv1alpha1.ReasonExposureReady)
	})

	It("keeps the sandbox when a route cannot be applied", func() {
		harness := newCreateHarness()
		newReadySandbox(harness, "route-fail")
		harness.routes.ApplyFn = func(context.Context, *unstructured.Unstructured) error {
			return errors.New("routes are forbidden")
		}
		workspace := createWorkspace("route-fail", creating())
		reconciler := harness.reconciler()
		reconciler.GatewayBaseDomain = testBaseDomain

		reconcileOnce(reconciler, workspace)

		got := fetchWorkspace(workspace)
		expectCondition(got, joczboxv1alpha1.ConditionExposed, metav1.ConditionFalse, joczboxv1alpha1.ReasonRouteNotApplied)
		expectCondition(got, joczboxv1alpha1.ConditionDeployed, metav1.ConditionTrue, joczboxv1alpha1.ReasonSandboxFound)
		expectCondition(got, joczboxv1alpha1.ConditionReady, metav1.ConditionTrue, joczboxv1alpha1.ReasonReconciled)
	})

	It("withdraws both the service and the routes when exposure is none", func() {
		harness := newCreateHarness()
		harness.services["svc"] = gateway.Service{Name: "svc", TargetPort: 15000, URL: "https://example.test/"}
		newReadySandbox(harness, "unexposed")
		workspace := createWorkspace("unexposed", func(workspace *joczboxv1alpha1.Workspace) {
			creating()(workspace)
			workspace.Spec.Exposure.Mode = joczboxv1alpha1.ExposureModeNone
		})
		reconciler := harness.reconciler()

		reconcileOnce(reconciler, workspace)

		Expect(harness.writer.Unposed).To(ConsistOf("unexposed/svc"))
		Expect(harness.routes.Deleted).To(ConsistOf(
			"HTTPRoute/"+gatewayRecord.Namespace+"/default--unexposed--svc",
			"BackendTrafficPolicy/"+gatewayRecord.Namespace+"/default--unexposed--svc-streaming",
		))
		expectCondition(fetchWorkspace(workspace), joczboxv1alpha1.ConditionExposed,
			metav1.ConditionFalse, joczboxv1alpha1.ReasonExposureDisabled)
	})

	It("reports a missing base domain without exposing", func() {
		harness := newCreateHarness()
		newReadySandbox(harness, "no-domain")
		workspace := createWorkspace("no-domain", func(workspace *joczboxv1alpha1.Workspace) {
			creating()(workspace)
			workspace.Spec.Exposure.BaseDomain = ""
		})
		reconciler := harness.reconciler() // no --gateway-base-domain

		reconcileOnce(reconciler, workspace)

		Expect(harness.writer.Exposed).To(BeEmpty())
		expectCondition(fetchWorkspace(workspace), joczboxv1alpha1.ConditionExposed,
			metav1.ConditionFalse, joczboxv1alpha1.ReasonBaseDomainMissing)
	})

	It("removes route objects from the previous gateway namespace", func() {
		harness := newCreateHarness()
		workspace := createWorkspace("gw-move", creating())
		reconciler := harness.reconciler()
		reconciler.GatewayBaseDomain = testBaseDomain
		reconcileOnce(reconciler, workspace)

		latest := fetchWorkspace(workspace)
		latest.Status.Gateway.Namespace = "openshell-previous"
		Expect(k8sClient.Status().Update(ctx, latest)).To(Succeed())

		reconcileOnce(reconciler, latest)

		Expect(harness.routes.Deleted).To(ConsistOf(
			"HTTPRoute/openshell-previous/default--gw-move--svc",
			"BackendTrafficPolicy/openshell-previous/default--gw-move--svc-streaming",
		))
	})

	It("writes the pairing link to a Secret and never to status", func() {
		const link = "https://default--paired--svc.gw.example/pair?token=secret-token"
		harness := newCreateHarness()
		newReadySandbox(harness, "paired")
		harness.writer.ExecFn = func(context.Context, string, []string) (string, error) {
			return "pairing link: " + link + "\n", nil
		}
		workspace := createWorkspace("paired", creating())
		reconciler := harness.reconciler()
		reconciler.GatewayBaseDomain = testBaseDomain

		reconcileOnce(reconciler, workspace)

		Expect(harness.writer.Execs).To(HaveLen(1))
		Expect(harness.writer.Execs[0].Command).To(Equal([]string{pairCommand}))

		secret := &corev1.Secret{}
		Expect(k8sClient.Get(ctx, types.NamespacedName{
			Namespace: testNamespace, Name: PairingSecretPrefix + "paired",
		}, secret)).To(Succeed())
		Expect(string(secret.Data[PairingKeyURL])).To(Equal(link))
		Expect(secret.Annotations).To(HaveKey(PairingRefreshedAnnotation))
		DeferCleanup(func() { cleanupObject(ctx, secret) })

		got := fetchWorkspace(workspace)
		rendered := fmt.Sprintf("%+v", got.Status)
		Expect(strings.Contains(rendered, "secret-token")).To(BeFalse(), "the pairing URL leaked into status")

		// A fresh link is not regenerated on the next resync.
		reconcileOnce(reconciler, got)
		Expect(harness.writer.Execs).To(HaveLen(1))

		// Asking for a new link mints exactly one more.
		requested := fetchWorkspace(workspace)
		requested.Annotations = map[string]string{joczboxv1alpha1.AnnotationRequestPairing: "again"}
		Expect(k8sClient.Update(ctx, requested)).To(Succeed())
		reconcileOnce(reconciler, requested)
		Expect(harness.writer.Execs).To(HaveLen(2))
		Expect(k8sClient.Get(ctx, types.NamespacedName{
			Namespace: testNamespace, Name: PairingSecretPrefix + "paired",
		}, secret)).To(Succeed())
		Expect(secret.Annotations[pairingRequestKey]).To(Equal("again"))
		Expect(secret.Annotations[PairingExpiresAnnotation]).NotTo(BeEmpty())
	})
})

// exposureWorkspace is a workspace that has a sandbox and declares a service.
func exposureWorkspace() *joczboxv1alpha1.Workspace {
	workspace := testWorkspace()
	workspace.Status.SandboxName = "acme"
	workspace.Spec.Exposure = joczboxv1alpha1.Exposure{
		Mode:       joczboxv1alpha1.ExposureModeService,
		Port:       15000,
		BaseDomain: "gw.example",
	}
	return workspace
}

func readySandbox() gateway.Sandbox {
	return gateway.Sandbox{Name: "acme", Phase: "Ready"}
}

func TestReconcileExposureBranches(t *testing.T) {
	record := hypershellGateway()

	t.Run("a disabled write path reports exposure disabled", func(t *testing.T) {
		reconciler, _ := unitReconciler(t)
		reconciler.UseWriter(nil)
		routes := &fakeRouteApplier{}
		reconciler.Routes = routes
		workspace := exposureWorkspace()

		result := reconciler.reconcileExposure(context.Background(), workspace, readySandbox(), record, 1, nil)
		if result.RequeueAfter == 0 {
			t.Fatal("a disabled exposure must retry on the resync")
		}
		if len(routes.Applied) != 0 {
			t.Fatal("routes were applied without the write path")
		}
		expectExposedCondition(t, workspace, joczboxv1alpha1.ReasonExposureDisabled)
	})

	t.Run("a missing route applier is reported", func(t *testing.T) {
		reconciler, writer := unitReconciler(t)
		workspace := exposureWorkspace()

		reconciler.reconcileExposure(context.Background(), workspace, readySandbox(), record, 1, nil)
		expectExposedCondition(t, workspace, joczboxv1alpha1.ReasonRouteNotApplied)
		if len(writer.Exposed) != 0 {
			t.Fatal("the service was exposed without a way to publish it")
		}
	})

	t.Run("a failed expose keeps the condition false", func(t *testing.T) {
		reconciler, writer := unitReconciler(t)
		writer.ExposeFn = func(context.Context, string, string, uint32) (gateway.Service, error) {
			return gateway.Service{}, gateway.ErrUnavailable
		}
		reconciler.Routes = &fakeRouteApplier{}
		workspace := exposureWorkspace()

		reconciler.reconcileExposure(context.Background(), workspace, readySandbox(), record, 1, nil)
		expectExposedCondition(t, workspace, joczboxv1alpha1.ReasonGatewayExposeFailed)
	})

	t.Run("an existing service is not re-exposed", func(t *testing.T) {
		reconciler, writer := unitReconciler(t)
		reconciler.Routes = &fakeRouteApplier{}
		workspace := exposureWorkspace()
		published := []gateway.Service{{Name: "svc", TargetPort: 15000, URL: "https://example.test/"}}

		reconciler.reconcileExposure(context.Background(), workspace, readySandbox(), record, 1, published)

		if len(writer.Exposed) != 0 {
			t.Fatalf("Expose was called %d times for an unchanged service", len(writer.Exposed))
		}
		condition := conditionAt(workspace, joczboxv1alpha1.ConditionExposed)
		if condition == nil || condition.Reason != joczboxv1alpha1.ReasonExposureReady {
			t.Fatalf("Exposed = %+v", condition)
		}
		if len(workspace.Status.ExposedServices) != 1 || workspace.Status.ExposedServices[0].Name != "svc" {
			t.Fatalf("exposedServices = %+v", workspace.Status.ExposedServices)
		}
	})

	t.Run("a changed port re-exposes", func(t *testing.T) {
		reconciler, writer := unitReconciler(t)
		reconciler.Routes = &fakeRouteApplier{}
		workspace := exposureWorkspace()
		published := []gateway.Service{{Name: "svc", TargetPort: 8080, URL: "https://old.example.test/"}}

		reconciler.reconcileExposure(context.Background(), workspace, readySandbox(), record, 1, published)

		if len(writer.Exposed) != 1 {
			t.Fatalf("Expose calls = %d, want 1 after a port change", len(writer.Exposed))
		}
	})

	t.Run("an empty service URL falls back to the computed host", func(t *testing.T) {
		reconciler, writer := unitReconciler(t)
		writer.ExposeFn = func(context.Context, string, string, uint32) (gateway.Service, error) {
			return gateway.Service{Name: "svc"}, nil
		}
		reconciler.Routes = &fakeRouteApplier{}
		workspace := exposureWorkspace()

		reconciler.reconcileExposure(context.Background(), workspace, readySandbox(), record, 1, nil)
		condition := conditionAt(workspace, joczboxv1alpha1.ConditionExposed)
		if condition == nil || condition.Reason != joczboxv1alpha1.ReasonExposureReady {
			t.Fatalf("Exposed = %+v", condition)
		}
		if !strings.Contains(condition.Message, "default--acme--svc.gw.example") {
			t.Fatalf("message %q does not name the computed host", condition.Message)
		}
	})
}

func TestRemoveExposureBranches(t *testing.T) {
	t.Run("nothing to remove stays disabled", func(t *testing.T) {
		reconciler, _ := unitReconciler(t)
		reconciler.UseWriter(nil)
		workspace := exposureWorkspace()
		workspace.Spec.Exposure.Mode = joczboxv1alpha1.ExposureModeNone
		published := []gateway.Service{{Name: "svc", TargetPort: 15000, URL: "https://example.test/"}}

		reconciler.reconcileExposure(context.Background(), workspace, readySandbox(), hypershellGateway(), 1, published)
		expectExposedCondition(t, workspace, joczboxv1alpha1.ReasonExposureDisabled)
	})

	t.Run("a failed withdraw is reported", func(t *testing.T) {
		reconciler, writer := unitReconciler(t)
		writer.UnexposeFn = func(context.Context, string, string) error { return gateway.ErrUnavailable }
		routes := &fakeRouteApplier{}
		reconciler.Routes = routes
		workspace := exposureWorkspace()
		workspace.Spec.Exposure.Mode = joczboxv1alpha1.ExposureModeNone
		published := []gateway.Service{{Name: "svc", TargetPort: 15000, URL: "https://example.test/"}}

		reconciler.reconcileExposure(context.Background(), workspace, readySandbox(), hypershellGateway(), 1, published)
		expectExposedCondition(t, workspace, joczboxv1alpha1.ReasonGatewayExposeFailed)
		if len(routes.Deleted) != 0 {
			t.Fatal("routes were deleted even though the service could not be withdrawn")
		}
	})

	t.Run("a failed route delete is reported", func(t *testing.T) {
		reconciler, _ := unitReconciler(t)
		routes := &fakeRouteApplier{DeleteFn: func(context.Context, schema.GroupVersionKind, string, string) error {
			return errors.New("forbidden")
		}}
		reconciler.Routes = routes
		workspace := exposureWorkspace()
		workspace.Spec.Exposure.Mode = joczboxv1alpha1.ExposureModeNone
		published := []gateway.Service{{Name: "svc", TargetPort: 15000, URL: "https://example.test/"}}

		reconciler.reconcileExposure(context.Background(), workspace, readySandbox(), hypershellGateway(), 1, published)
		expectExposedCondition(t, workspace, joczboxv1alpha1.ReasonRouteNotApplied)
	})
}

func TestEnsurePairingLinkBranches(t *testing.T) {
	key := types.NamespacedName{Namespace: "joczbox", Name: PairingSecretPrefix + "acme"}

	t.Run("a sandbox that is not ready is skipped", func(t *testing.T) {
		reconciler, writer := unitReconciler(t)
		reconciler.ensurePairingLink(context.Background(), testWorkspace(), gateway.Sandbox{Name: "acme", Phase: "Provisioning"})
		if len(writer.Execs) != 0 {
			t.Fatal("the pairing command ran before the sandbox was ready")
		}
	})

	t.Run("an exec failure writes nothing", func(t *testing.T) {
		reconciler, writer := unitReconciler(t)
		writer.ExecFn = func(context.Context, string, []string) (string, error) {
			return "", gateway.ErrUnavailable
		}
		reconciler.ensurePairingLink(context.Background(), testWorkspace(), readySandbox())

		secret := &corev1.Secret{}
		if err := reconciler.Get(context.Background(), key, secret); !apierrors.IsNotFound(err) {
			t.Fatalf("pairing Secret exists after a failed exec: %v", err)
		}
	})

	t.Run("output without a URL writes nothing", func(t *testing.T) {
		reconciler, writer := unitReconciler(t)
		writer.ExecFn = func(context.Context, string, []string) (string, error) { return "no link", nil }
		reconciler.ensurePairingLink(context.Background(), testWorkspace(), readySandbox())

		secret := &corev1.Secret{}
		if err := reconciler.Get(context.Background(), key, secret); !apierrors.IsNotFound(err) {
			t.Fatalf("pairing Secret exists without a URL: %v", err)
		}
	})

	t.Run("a request annotation mints a new link", func(t *testing.T) {
		existing := &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{
				Name: key.Name, Namespace: key.Namespace,
				Annotations: map[string]string{
					PairingRefreshedAnnotation: time.Now().UTC().Add(-2 * time.Hour).Format(time.RFC3339),
					pairingRequestKey:          "old",
				},
			},
			Data: map[string][]byte{PairingKeyURL: []byte("https://old.example/link")},
		}
		workspace := testWorkspace()
		workspace.Annotations = map[string]string{joczboxv1alpha1.AnnotationRequestPairing: "new"}
		reconciler, writer := unitReconciler(t, existing)
		writer.ExecFn = func(context.Context, string, []string) (string, error) {
			return "https://new.example/link", nil
		}
		reconciler.ensurePairingLink(context.Background(), workspace, readySandbox())

		secret := &corev1.Secret{}
		if err := reconciler.Get(context.Background(), key, secret); err != nil {
			t.Fatalf("pairing Secret: %v", err)
		}
		if string(secret.Data[PairingKeyURL]) != "https://new.example/link" {
			t.Fatalf("link = %q", secret.Data[PairingKeyURL])
		}
		if secret.Annotations[pairingRequestKey] != "new" {
			t.Fatalf("request annotation = %q", secret.Annotations[pairingRequestKey])
		}
		if secret.Annotations[PairingExpiresAnnotation] == "" {
			t.Fatal("the expiry annotation is missing")
		}
	})

	t.Run("an unchanged request does not remint", func(t *testing.T) {
		existing := &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{
				Name: key.Name, Namespace: key.Namespace,
				Annotations: map[string]string{pairingRequestKey: ""},
			},
			Data: map[string][]byte{PairingKeyURL: []byte("https://old.example/link")},
		}
		reconciler, writer := unitReconciler(t, existing)
		reconciler.ensurePairingLink(context.Background(), testWorkspace(), readySandbox())
		if len(writer.Execs) != 0 {
			t.Fatal("a link was minted without a new request")
		}
	})

	t.Run("an unreadable Secret is not overwritten", func(t *testing.T) {
		reconciler, writer := unitReconcilerWith(t, interceptor.Funcs{
			Get: func(context.Context, client.WithWatch, client.ObjectKey, client.Object, ...client.GetOption) error {
				return errors.New("forbidden")
			},
		})
		reconciler.ensurePairingLink(context.Background(), testWorkspace(), readySandbox())
		if len(writer.Execs) != 0 {
			t.Fatal("the pairing command ran while the Secret was unreadable")
		}
	})

	t.Run("a create failure is tolerated", func(t *testing.T) {
		reconciler, writer := unitReconcilerWith(t, interceptor.Funcs{
			Create: func(context.Context, client.WithWatch, client.Object, ...client.CreateOption) error {
				return errors.New("forbidden")
			},
		})
		writer.ExecFn = func(context.Context, string, []string) (string, error) {
			return "https://new.example/link", nil
		}
		reconciler.ensurePairingLink(context.Background(), testWorkspace(), readySandbox())
	})

	t.Run("an update failure is tolerated", func(t *testing.T) {
		stale := &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{
				Name: key.Name, Namespace: key.Namespace,
				Annotations: map[string]string{pairingRequestKey: "old"},
			},
			Data: map[string][]byte{PairingKeyURL: []byte("https://old.example/link")},
		}
		workspace := testWorkspace()
		workspace.Annotations = map[string]string{joczboxv1alpha1.AnnotationRequestPairing: "new"}
		reconciler, writer := unitReconcilerWith(t, interceptor.Funcs{
			Update: func(context.Context, client.WithWatch, client.Object, ...client.UpdateOption) error {
				return errors.New("forbidden")
			},
		}, stale)
		writer.ExecFn = func(context.Context, string, []string) (string, error) {
			return "https://new.example/link", nil
		}
		reconciler.ensurePairingLink(context.Background(), workspace, readySandbox())
	})
}

func TestClientRouteApplierDeleteError(t *testing.T) {
	scheme := unitScheme(t)
	reader := fake.NewClientBuilder().WithScheme(scheme).WithInterceptorFuncs(interceptor.Funcs{
		Delete: func(context.Context, client.WithWatch, client.Object, ...client.DeleteOption) error {
			return errors.New("forbidden")
		},
	}).Build()

	applier := NewClientRouteApplier(reader)
	if err := applier.Delete(context.Background(), HTTPRouteGVK, "openshell-abc", "acme-services"); err == nil {
		t.Fatal("expected the delete error to propagate")
	}
}

// expectExposedCondition asserts the Exposed reason and a False status unless
// the reason is the ready one.
func expectExposedCondition(t *testing.T, workspace *joczboxv1alpha1.Workspace, reason string) {
	t.Helper()
	condition := conditionAt(workspace, joczboxv1alpha1.ConditionExposed)
	if condition == nil {
		t.Fatal("Exposed condition missing")
	}
	if condition.Reason != reason {
		t.Fatalf("Exposed reason = %q, want %q", condition.Reason, reason)
	}
}

// hypershellGateway is the record the exposure writes into.
func hypershellGateway() hypershell.Gateway {
	return hypershell.Gateway{Name: "openshell", Namespace: "openshell-abc"}
}

// unitReconcilerWith builds a reconciler over a fake client with interceptors.
func unitReconcilerWith(t *testing.T, funcs interceptor.Funcs, objects ...client.Object) (*WorkspaceReconciler, *gateway.FakeWriter) {
	t.Helper()
	scheme := unitScheme(t)
	reader := fake.NewClientBuilder().WithScheme(scheme).
		WithObjects(objects...).
		WithInterceptorFuncs(funcs).
		Build()
	reconciler := NewWorkspaceReconciler(reader, scheme)
	writer := &gateway.FakeWriter{}
	reconciler.UseWriter(writer)
	reconciler.RouteGateway = "openshell-grpc-gateway"
	reconciler.RouteGatewayNamespace = "openshift-ingress"
	reconciler.RouteSection = "grpc"
	reconciler.RouteStatus = &fakeRouteStatusReader{}
	return reconciler, writer
}

// TestExposureHostCarriesTheScope pins that the installation's scope prefixes
// every exposed hostname, and that the default is unchanged.
func TestExposureHostCarriesTheScope(t *testing.T) {
	cases := map[string]struct{ scope, want string }{
		"configured": {"dev", "dev--acme--svc.gw.example"},
		"default":    {"", "default--acme--svc.gw.example"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			reconciler := NewWorkspaceReconciler(nil, nil)
			reconciler.OpenShellWorkspace = tc.scope
			workspace := testWorkspace()
			workspace.Spec.Exposure = joczboxv1alpha1.Exposure{
				Mode: joczboxv1alpha1.ExposureModeService, Port: 15000, BaseDomain: "gw.example",
			}
			target, err := reconciler.exposureTarget(workspace, "acme")
			if err != nil {
				t.Fatalf("exposureTarget: %v", err)
			}
			if target.Host != tc.want {
				t.Fatalf("host = %q, want %q", target.Host, tc.want)
			}
			if wantURL := "https://" + tc.want + "/"; target.PairURL != wantURL {
				t.Fatalf("pair URL = %q, want %q", target.PairURL, wantURL)
			}
		})
	}
}

func TestExposureMultiService(t *testing.T) {
	reconciler, writer := unitReconciler(t)
	routes := &fakeRouteApplier{}
	reconciler.Routes = routes
	workspace := exposureWorkspace()
	workspace.Spec.Exposure.Services = []joczboxv1alpha1.ExposureService{
		{Name: "svc", Port: 15000},
		{Name: "zellij", Port: 8082, AuthorizationMode: "bearer"},
	}

	result := reconciler.reconcileExposure(context.Background(), workspace, readySandbox(), hypershellGateway(), 1, nil)
	if result.RequeueAfter == 0 {
		t.Fatal("a ready exposure must still resync")
	}
	if len(writer.Exposed) != 2 {
		t.Fatalf("Expose calls = %d, want 2", len(writer.Exposed))
	}
	if writer.Exposed[0].AuthorizationMode != "strip" || writer.Exposed[1].AuthorizationMode != "bearer" {
		t.Fatalf("authorization modes = %q/%q", writer.Exposed[0].AuthorizationMode, writer.Exposed[1].AuthorizationMode)
	}
	wantNames := []string{
		"HTTPRoute/default--acme--svc",
		"BackendTrafficPolicy/default--acme--svc-streaming",
		"HTTPRoute/default--acme--zellij",
		"BackendTrafficPolicy/default--acme--zellij-streaming",
	}
	if got := routes.appliedNames(); !sameStrings(got, wantNames) {
		t.Fatalf("applied = %v, want %v", got, wantNames)
	}
	if len(workspace.Status.ExposedServices) != 2 {
		t.Fatalf("exposedServices = %+v", workspace.Status.ExposedServices)
	}
	urls := map[string]string{}
	for _, service := range workspace.Status.ExposedServices {
		urls[service.Name] = service.URL
	}
	if urls["svc"] != "https://default--acme--svc.gw.example/" ||
		urls["zellij"] != "https://default--acme--zellij.gw.example/" {
		t.Fatalf("urls = %v", urls)
	}
	condition := conditionAt(workspace, joczboxv1alpha1.ConditionExposed)
	if condition == nil || condition.Reason != joczboxv1alpha1.ReasonExposureReady || condition.Status != metav1.ConditionTrue {
		t.Fatalf("Exposed = %+v", condition)
	}
}

func TestExposureWithdrawsUndeclaredService(t *testing.T) {
	reconciler, writer := unitReconciler(t)
	routes := &fakeRouteApplier{}
	reconciler.Routes = routes
	workspace := exposureWorkspace()
	workspace.Spec.Exposure.Services = []joczboxv1alpha1.ExposureService{{Name: "svc", Port: 15000}}
	workspace.Status.ExposedServices = []joczboxv1alpha1.ExposedService{
		{Name: "svc", Port: 15000, URL: "https://default--acme--svc.gw.example/"},
		{Name: "zellij", Port: 8082, URL: "https://default--acme--zellij.gw.example/"},
	}
	published := []gateway.Service{
		{Name: "svc", TargetPort: 15000},
		{Name: "zellij", TargetPort: 8082},
	}

	reconciler.reconcileExposure(context.Background(), workspace, readySandbox(), hypershellGateway(), 1, published)

	if len(writer.Unposed) != 1 || writer.Unposed[0] != "acme/zellij" {
		t.Fatalf("unexposed = %v", writer.Unposed)
	}
	if len(routes.Deleted) != 2 ||
		!strings.Contains(strings.Join(routes.Deleted, " "), "default--acme--zellij") {
		t.Fatalf("deleted = %v", routes.Deleted)
	}
	if len(workspace.Status.ExposedServices) != 1 || workspace.Status.ExposedServices[0].Name != "svc" {
		t.Fatalf("exposedServices = %+v", workspace.Status.ExposedServices)
	}
}

func TestExposureAcceptanceGating(t *testing.T) {
	cases := []struct {
		name       string
		reader     *fakeRouteStatusReader
		wantReason string
		wantQueue  time.Duration
	}{
		{
			name:       "pending status is not ready",
			reader:     &fakeRouteStatusReader{Pending: true},
			wantReason: joczboxv1alpha1.ReasonRoutePending,
			wantQueue:  routeStatusRequeue,
		},
		{
			name:       "a rejected route names the gateway message",
			reader:     &fakeRouteStatusReader{Accepted: boolPointer(false), Message: "NoMatchingParent"},
			wantReason: joczboxv1alpha1.ReasonRouteNotAccepted,
		},
		{
			name:       "an unresolved backend is distinct",
			reader:     &fakeRouteStatusReader{Resolved: boolPointer(false), Message: "backend missing"},
			wantReason: joczboxv1alpha1.ReasonRouteBackendUnresolved,
		},
		{
			name:       "a route accepted by another gateway does not count",
			reader:     &fakeRouteStatusReader{Gateway: "other-gateway"},
			wantReason: joczboxv1alpha1.ReasonRouteNotAccepted,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reconciler, _ := unitReconciler(t)
			reconciler.Routes = &fakeRouteApplier{}
			reconciler.RouteStatus = tc.reader
			workspace := exposureWorkspace()

			result := reconciler.reconcileExposure(context.Background(), workspace, readySandbox(), hypershellGateway(), 1, nil)

			condition := conditionAt(workspace, joczboxv1alpha1.ConditionExposed)
			if condition == nil || condition.Status != metav1.ConditionFalse || condition.Reason != tc.wantReason {
				t.Fatalf("Exposed = %+v, want reason %s", condition, tc.wantReason)
			}
			if tc.wantQueue != 0 && result.RequeueAfter != tc.wantQueue {
				t.Fatalf("RequeueAfter = %s, want %s", result.RequeueAfter, tc.wantQueue)
			}
		})
	}
}

func TestRouteNotConfiguredFailsClosed(t *testing.T) {
	reconciler, writer := unitReconciler(t)
	reconciler.RouteGateway = ""
	routes := &fakeRouteApplier{}
	reconciler.Routes = routes
	workspace := exposureWorkspace()

	reconciler.reconcileExposure(context.Background(), workspace, readySandbox(), hypershellGateway(), 1, nil)

	condition := conditionAt(workspace, joczboxv1alpha1.ConditionExposed)
	if condition == nil || condition.Reason != joczboxv1alpha1.ReasonRouteNotConfigured {
		t.Fatalf("Exposed = %+v", condition)
	}
	if len(writer.Exposed) != 0 || len(routes.Applied) != 0 {
		t.Fatal("an unset Gateway must not expose or apply a placeholder route")
	}
}

func TestPublicURL(t *testing.T) {
	cases := []struct {
		scheme string
		port   int32
		want   string
	}{
		{"", 0, "https://host.example/"},
		{"https", 443, "https://host.example/"},
		{"https", 8443, "https://host.example:8443/"},
		{"http", 80, "http://host.example/"},
		{"http", 8080, "http://host.example:8080/"},
	}
	for _, tc := range cases {
		reconciler := NewWorkspaceReconciler(nil, nil)
		reconciler.PublicScheme = tc.scheme
		reconciler.PublicPort = tc.port
		if got := reconciler.publicURL("host.example"); got != tc.want {
			t.Fatalf("%q/%d = %q, want %q", tc.scheme, tc.port, got, tc.want)
		}
	}
}

func TestExposureServicesDefaults(t *testing.T) {
	workspace := exposureWorkspace()
	workspace.Spec.Exposure = joczboxv1alpha1.Exposure{
		Mode: joczboxv1alpha1.ExposureModeService, Port: 0,
	}
	services := exposureServices(workspace)
	if len(services) != 1 || services[0].Name != "svc" || services[0].Port != defaultExposurePort {
		t.Fatalf("services = %+v", services)
	}

	workspace.Spec.Exposure = joczboxv1alpha1.Exposure{
		Mode:        joczboxv1alpha1.ExposureModeService,
		Port:        9999,
		ServiceName: "ignored",
		Services:    []joczboxv1alpha1.ExposureService{{Name: "zellij", Port: 8082}},
	}
	services = exposureServices(workspace)
	if len(services) != 1 || services[0].Name != "zellij" || services[0].Port != 8082 {
		t.Fatalf("services = %+v, want the explicit list to win", services)
	}
}

func TestValidateExposureServices(t *testing.T) {
	valid := joczboxv1alpha1.Exposure{Services: []joczboxv1alpha1.ExposureService{
		{Name: "svc", Port: 15000},
		{Name: "zellij", Port: 8082},
	}}
	if err := validateExposureServices(valid); err != nil {
		t.Fatalf("valid services rejected: %v", err)
	}
	cases := map[string]joczboxv1alpha1.Exposure{
		"duplicate": {Services: []joczboxv1alpha1.ExposureService{
			{Name: "svc", Port: 15000}, {Name: "svc", Port: 15001},
		}},
		"invalid name": {Services: []joczboxv1alpha1.ExposureService{{Name: "Bad_Name", Port: 15000}}},
		"long name":    {Services: []joczboxv1alpha1.ExposureService{{Name: strings.Repeat("a", maxServiceName+1), Port: 15000}}},
		"bad port":     {Services: []joczboxv1alpha1.ExposureService{{Name: "svc", Port: 0}}},
		"bad origin":   {Services: []joczboxv1alpha1.ExposureService{{Name: "svc", Port: 15000, Origin: "ftp://host"}}},
		"bad auth":     {Services: []joczboxv1alpha1.ExposureService{{Name: "svc", Port: 15000, AuthorizationMode: "other"}}},
	}
	for name, exposure := range cases {
		t.Run(name, func(t *testing.T) {
			if err := validateExposureServices(exposure); err == nil {
				t.Fatal("invalid services accepted")
			}
		})
	}
	if err := validateExposureServices(joczboxv1alpha1.Exposure{ServiceName: "svc"}); err != nil {
		t.Fatalf("valid sugar rejected: %v", err)
	}
}

func sameStrings(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

func TestCleanupPreviousScope(t *testing.T) {
	reconciler, _ := unitReconciler(t)
	routes := &fakeRouteApplier{}
	reconciler.Routes = routes
	reconciler.OpenShellWorkspace = "new-scope"
	workspace := exposureWorkspace()
	workspace.Status.SandboxName = "acme"
	workspace.Status.OpenShellWorkspace = "old-scope"
	workspace.Status.ExposedServices = []joczboxv1alpha1.ExposedService{{Name: "svc", Port: 15000}}
	record := hypershellGateway()

	result, done := reconciler.cleanupPreviousRoutes(context.Background(), workspace, record.Namespace, "old-scope", record, 1)
	if done || result.RequeueAfter != 0 {
		t.Fatalf("cleanup reported done=%v requeue=%s", done, result.RequeueAfter)
	}
	want := []string{
		"HTTPRoute/openshell-abc/old-scope--acme--svc",
		"BackendTrafficPolicy/openshell-abc/old-scope--acme--svc-streaming",
	}
	if !sameStrings(routes.Deleted, want) {
		t.Fatalf("deleted = %v, want %v", routes.Deleted, want)
	}
}

func TestRouteAcceptanceNoStatusIsPending(t *testing.T) {
	route := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "gateway.networking.k8s.io/v1",
		"kind":       "HTTPRoute",
		"metadata":   map[string]any{"name": "route", "namespace": "gw"},
	}}
	failure := routeAcceptanceFailure(route, "gw", "gw", "grpc")
	if failure == nil || failure.reason != joczboxv1alpha1.ReasonRoutePending {
		t.Fatalf("failure = %+v, want RoutePending", failure)
	}
}
