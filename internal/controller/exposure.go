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
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/log"

	joczboxv1alpha1 "github.com/joczbox/joczbox-operator/api/v1alpha1"
	"github.com/joczbox/joczbox-operator/internal/gateway"
	"github.com/joczbox/joczbox-operator/internal/hypershell"
)

const (
	// routeFieldManager is the server-side-apply field owner. It is how a later
	// apply recognises the fields this operator owns.
	routeFieldManager = "joczbox-operator"
	// routeBackendName/-Port are the gateway's own Service. The port is the
	// Service's `http` port (chart service.httpPort, appProtocol http), not its
	// `grpc` port (8080). Sandbox-service traffic carries plain HTTP and
	// WebSocket, and Envoy speaks HTTP/2 to an `appProtocol: grpc` backend where
	// `Connection: Upgrade` is forbidden, so the upgrade is reset. The `http`
	// port fronts the same pod port but makes Envoy dial HTTP/1.1, which carries
	// the upgrade (routing spec OSG-ROUT-13).
	routeBackendName = "openshell-gateway"
	routeBackendPort = 8090
	// gatewayServiceRouteSuffix is the gateway's internal service-routing
	// domain. The gateway's 8090 proxy routes by Host; the public HTTPRoute
	// must rewrite the Host to <scope>--<sandbox>--<service>.<suffix>, or the
	// proxy returns 404 for the public host.
	gatewayServiceRouteSuffix = "openshell.localhost"
	// defaultExposurePort is the OpenCode server port.
	defaultExposurePort = 15000
	// defaultPublicScheme/-Port are the edge defaults for the published URL.
	defaultPublicScheme = "https"
	defaultPublicPort   = 443
	// routeStatusRequeue is how soon an applied-but-unaccepted route is read
	// again, so Exposed becomes true promptly after the Gateway controller
	// programs it.
	routeStatusRequeue = 5 * time.Second
	// labelOpenShellWorkspace is the scope label on exposure objects.
	labelOpenShellWorkspace = "joczbox.kieley.io/openshell-workspace"
	// PairingSecretPrefix names the Secret that holds the one-time link.
	PairingSecretPrefix        = "joczbox-pairing-"
	PairingKeyURL              = "url"
	PairingRefreshedAnnotation = "joczbox.kieley.io/refreshed-at"
	PairingExpiresAnnotation   = "joczbox.kieley.io/expires-at"
	pairingRequestKey          = "joczbox.kieley.io/pair-request"
	// pairCommand prints the one-time link inside the sandbox.
	pairCommand = "/usr/local/bin/k8s-pair"
	// pairingTTL is how long a link stays usable. The service mints links that
	// work once and expire in five minutes; the Secret records the deadline so
	// nobody has to guess.
	pairingTTL = 5 * time.Minute
)

var (
	HTTPRouteGVK = schema.GroupVersionKind{
		Group: "gateway.networking.k8s.io", Version: "v1", Kind: "HTTPRoute",
	}
	BackendTrafficPolicyGVK = schema.GroupVersionKind{
		Group: "gateway.envoyproxy.io", Version: "v1alpha1", Kind: "BackendTrafficPolicy",
	}
	urlPattern = regexp.MustCompile(`https?://[^\s"']+`)
)

// RouteApplier writes the exposure objects. It is an interface so the reconcile
// logic can be tested without the Gateway API CRDs installed, and so the real
// implementation (server-side apply) stays small.
type RouteApplier interface {
	Apply(ctx context.Context, object *unstructured.Unstructured) error
	Delete(ctx context.Context, gvk schema.GroupVersionKind, namespace, name string) error
}

// ClientRouteApplier applies exposure objects with server-side apply.
//
// The objects live in the gateway namespace while the Workspace lives in the
// operator's namespace, so they deliberately carry no owner reference:
// Kubernetes garbage collection does not follow a cross-namespace owner and
// would delete the route as orphaned. They carry ownership labels instead, and
// the Workspace finalizer removes them on delete.
type ClientRouteApplier struct {
	Client client.Client
}

// NewClientRouteApplier builds the applier used by the manager.
func NewClientRouteApplier(c client.Client) *ClientRouteApplier {
	return &ClientRouteApplier{Client: c}
}

// Apply writes the desired object and takes ownership of its fields.
//
// The patch type is used rather than Client.Apply because Apply needs a
// generated ApplyConfiguration type per kind, and these objects are
// unstructured on purpose: depending on the Gateway API module for two kinds
// would add a version-coupled dependency to the operator.
//
//nolint:staticcheck // see above
func (a *ClientRouteApplier) Apply(ctx context.Context, object *unstructured.Unstructured) error {
	return a.Client.Patch(ctx, object, client.Apply,
		client.FieldOwner(routeFieldManager), client.ForceOwnership)
}

// Delete removes an object, tolerating one that is already gone.
func (a *ClientRouteApplier) Delete(ctx context.Context, gvk schema.GroupVersionKind, namespace, name string) error {
	object := &unstructured.Unstructured{}
	object.SetGroupVersionKind(gvk)
	object.SetNamespace(namespace)
	object.SetName(name)
	if err := a.Client.Delete(ctx, object); err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	return nil
}

// RouteStatusReader reads an exposure object's status. The manager cache is
// scoped to the installation namespace, so this must be an uncached reader.
type RouteStatusReader interface {
	Get(ctx context.Context, gvk schema.GroupVersionKind, namespace, name string) (*unstructured.Unstructured, error)
}

// ClientRouteStatusReader is the uncached implementation used by the manager.
type ClientRouteStatusReader struct {
	Reader client.Reader
}

// NewClientRouteStatusReader builds the reader used by the manager. The caller
// passes mgr.GetAPIReader().
func NewClientRouteStatusReader(reader client.Reader) *ClientRouteStatusReader {
	return &ClientRouteStatusReader{Reader: reader}
}

// Get returns the object or a NotFound error.
func (r *ClientRouteStatusReader) Get(ctx context.Context, gvk schema.GroupVersionKind, namespace, name string) (*unstructured.Unstructured, error) {
	object := &unstructured.Unstructured{}
	object.SetGroupVersionKind(gvk)
	if err := r.Reader.Get(ctx, types.NamespacedName{Namespace: namespace, Name: name}, object); err != nil {
		return nil, err
	}
	return object, nil
}

// exposureTarget is the resolved intent: where one service is published.
type exposureTarget struct {
	// Mode is the normalised exposure mode.
	Mode joczboxv1alpha1.ExposureMode
	// BaseDomain is the public domain the host lives under.
	BaseDomain string
	// Service is the gateway service name (default svc).
	Service string
	// Port is the port the sandbox listens on.
	Port int32
	// Host is the public hostname without scheme.
	Host string
	// PairURL is the derived public URL (the browser URL).
	PairURL string
	// Origin is the Origin header the gateway sends to the service.
	Origin string
	// AuthorizationMode is passed to the gateway expose call.
	AuthorizationMode string
	// Streaming keeps the SSE/WebSocket timeouts.
	Streaming bool
}

// exposureMode normalises the mode, applying the CRD default in memory.
func exposureMode(workspace *joczboxv1alpha1.Workspace) joczboxv1alpha1.ExposureMode {
	if workspace.Spec.Exposure.Mode == "" {
		return joczboxv1alpha1.ExposureModeService
	}
	return workspace.Spec.Exposure.Mode
}

// exposureServices returns the declared services, or the single-service sugar
// when the list is empty. Port/ServiceName are ignored when Services is set.
func exposureServices(workspace *joczboxv1alpha1.Workspace) []joczboxv1alpha1.ExposureService {
	if len(workspace.Spec.Exposure.Services) > 0 {
		out := make([]joczboxv1alpha1.ExposureService, len(workspace.Spec.Exposure.Services))
		copy(out, workspace.Spec.Exposure.Services)
		return out
	}
	return []joczboxv1alpha1.ExposureService{{
		Name: firstNonEmpty(workspace.Spec.Exposure.ServiceName, defaultServiceName),
		Port: firstNonZero(workspace.Spec.Exposure.Port, defaultExposurePort),
	}}
}

// streamingEnabled applies the default true for an omitted streaming flag.
func streamingEnabled(service joczboxv1alpha1.ExposureService) bool {
	return service.Streaming == nil || *service.Streaming
}

// exposureTarget resolves the default (first) service's target.
func (r *WorkspaceReconciler) exposureTarget(workspace *joczboxv1alpha1.Workspace, sandboxName string) (exposureTarget, error) {
	return r.exposureTargetFor(workspace, sandboxName, exposureServices(workspace)[0])
}

// exposureTargets resolves every declared service's target.
func (r *WorkspaceReconciler) exposureTargets(workspace *joczboxv1alpha1.Workspace, sandboxName string) ([]exposureTarget, error) {
	declared := exposureServices(workspace)
	out := make([]exposureTarget, 0, len(declared))
	for _, service := range declared {
		target, err := r.exposureTargetFor(workspace, sandboxName, service)
		if err != nil {
			return nil, err
		}
		out = append(out, target)
	}
	return out, nil
}

// exposureTargetFor resolves one service's public host and create-time values.
// The host shapes come from the published contract: the gateway serves
// <scope>--<sandbox>--<service> under the base domain.
func (r *WorkspaceReconciler) exposureTargetFor(workspace *joczboxv1alpha1.Workspace, sandboxName string, service joczboxv1alpha1.ExposureService) (exposureTarget, error) {
	mode := exposureMode(workspace)
	port := firstNonZero(service.Port, defaultExposurePort)
	target := exposureTarget{
		Mode:              mode,
		Service:           firstNonEmpty(service.Name, defaultServiceName),
		Port:              port,
		Origin:            firstNonEmpty(service.Origin, fmt.Sprintf("http://127.0.0.1:%d", port)),
		AuthorizationMode: firstNonEmpty(service.AuthorizationMode, "strip"),
		Streaming:         streamingEnabled(service),
	}
	if mode != joczboxv1alpha1.ExposureModeService {
		return target, nil
	}

	baseDomain := strings.TrimSpace(firstNonEmpty(workspace.Spec.Exposure.BaseDomain, r.GatewayBaseDomain))
	if baseDomain == "" {
		return target, NewValidationError(joczboxv1alpha1.ReasonBaseDomainMissing,
			"spec.exposure.baseDomain is required when exposure mode is %q (or set --gateway-base-domain)",
			joczboxv1alpha1.ExposureModeService)
	}
	label := fmt.Sprintf("%s--%s--%s", r.openshellWorkspace(), sandboxName, target.Service)
	if len(label) > maxDNSLabel {
		return target, NewValidationError(joczboxv1alpha1.ReasonValidationFailed,
			"exposed host label %q is %d characters; the DNS label limit is %d",
			label, len(label), maxDNSLabel)
	}
	target.BaseDomain = baseDomain
	target.Host = label + "." + baseDomain
	target.PairURL = r.publicURL(target.Host)
	return target, nil
}

// publicURL is the single source of truth for the browser-visible URL.
func (r *WorkspaceReconciler) publicURL(host string) string {
	scheme := firstNonEmpty(r.PublicScheme, defaultPublicScheme)
	port := r.PublicPort
	if port == 0 {
		port = defaultPublicPort
	}
	if (scheme == "https" && port == 443) || (scheme == "http" && port == 80) {
		return scheme + "://" + host + "/"
	}
	return fmt.Sprintf("%s://%s:%d/", scheme, host, port)
}

// exposureEnvironment is the create-time view of the default service. The web
// origin is deliberately empty: 4096 is not exposed, and the operator must not
// name a host it does not publish.
func (r *WorkspaceReconciler) exposureEnvironment(workspace *joczboxv1alpha1.Workspace, sandboxName string) (string, error) {
	target, err := r.exposureTarget(workspace, sandboxName)
	if err != nil {
		return "", err
	}
	return target.PairURL, nil
}

// routeObjectName is the scope-qualified exposure object name.
func routeObjectName(scope, sandboxName, service string) string {
	return scope + "--" + sandboxName + "--" + service
}

// routeObjects builds the exposure objects for one service in their desired
// state. A service with streaming disabled gets only the route.
func (r *WorkspaceReconciler) routeObjects(workspace *joczboxv1alpha1.Workspace, sandboxName, namespace string, target exposureTarget) []*unstructured.Unstructured {
	labels := map[string]any{
		labelPartOf:                 partOfValue,
		labelManagedBy:              managedByOperator,
		labelWorkspace:              workspace.Name,
		labelOpenShellWorkspace:     r.openshellWorkspace(),
		"joczbox.kieley.io/sandbox": sandboxName,
	}
	name := routeObjectName(r.openshellWorkspace(), sandboxName, target.Service)

	route := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": HTTPRouteGVK.Group + "/" + HTTPRouteGVK.Version,
		"kind":       HTTPRouteGVK.Kind,
		"metadata": map[string]any{
			"name":      name,
			"namespace": namespace,
			"labels":    labels,
		},
		"spec": map[string]any{
			"parentRefs": []any{map[string]any{
				"group":       "gateway.networking.k8s.io",
				"kind":        "Gateway",
				"name":        r.RouteGateway,
				"namespace":   r.RouteGatewayNamespace,
				"sectionName": r.RouteSection,
			}},
			"hostnames": []any{target.Host},
			"rules": []any{map[string]any{
				"filters": []any{
					map[string]any{
						"type": "RequestHeaderModifier",
						"requestHeaderModifier": map[string]any{
							"set": []any{map[string]any{
								"name":  "Origin",
								"value": target.Origin,
							}},
						},
					},
					// The gateway's service proxy routes by Host; rewrite the
					// public host to the internal service-routing host.
					map[string]any{
						"type": "URLRewrite",
						"urlRewrite": map[string]any{
							"hostname": name + "." + gatewayServiceRouteSuffix,
						},
					},
				},
				"backendRefs": []any{map[string]any{
					"name": routeBackendName,
					// Unstructured content must be JSON-compatible, so the
					// port is an int64, never an int.
					"port": int64(routeBackendPort),
				}},
			}},
		},
	}}

	objects := []*unstructured.Unstructured{route}
	if target.Streaming {
		policy := &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": BackendTrafficPolicyGVK.Group + "/" + BackendTrafficPolicyGVK.Version,
			"kind":       BackendTrafficPolicyGVK.Kind,
			"metadata": map[string]any{
				"name":      name + "-streaming",
				"namespace": namespace,
				"labels":    labels,
			},
			"spec": map[string]any{
				"targetRefs": []any{map[string]any{
					"group": HTTPRouteGVK.Group,
					"kind":  HTTPRouteGVK.Kind,
					"name":  name,
				}},
				"timeout": map[string]any{
					"http": map[string]any{
						"requestTimeout":        "0s",
						"connectionIdleTimeout": "1h",
						"maxStreamDuration":     "0s",
					},
				},
			},
		}}
		objects = append(objects, policy)
	}
	return objects
}

// exposureFailure is one service's acceptance failure.
type exposureFailure struct {
	reason  string
	message string
}

// reconcileExposure makes the declared exposure true. It never fails the
// reconcile: a route problem leaves the sandbox running and reports Exposed.
func (r *WorkspaceReconciler) reconcileExposure(ctx context.Context, workspace *joczboxv1alpha1.Workspace, sandbox gateway.Sandbox, record hypershell.Gateway, generation int64, services []gateway.Service) ctrl.Result {
	sandboxName := sandbox.Name
	targets, err := r.exposureTargets(workspace, sandboxName)
	if err != nil {
		return r.reportExposure(workspace, generation, err)
	}

	if len(targets) == 0 || targets[0].Mode != joczboxv1alpha1.ExposureModeService {
		r.removeExposure(ctx, workspace, sandboxName, record, generation, services)
		return ctrl.Result{RequeueAfter: r.resync()}
	}

	// Report the services the gateway already carries, even when this
	// deployment cannot write or verify them. The condition still says why the
	// exposure is not ready.
	for _, target := range targets {
		if service, found := findExposedService(services, target.Service); found && service.TargetPort == uint32(target.Port) {
			mergeExposedService(&workspace.Status, service, target.PairURL)
		}
	}

	if r.RouteGateway == "" {
		SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionExposed,
			metav1.ConditionFalse, joczboxv1alpha1.ReasonRouteNotConfigured,
			"no --route-gateway is configured; the route cannot attach to a Gateway", generation)
		return ctrl.Result{RequeueAfter: r.resync()}
	}

	writer := r.writerAdapter()
	if writer == nil {
		message := "exposure needs the write path; enable --enable-writes"
		SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionExposed,
			metav1.ConditionFalse, joczboxv1alpha1.ReasonExposureDisabled, message, generation)
		return ctrl.Result{RequeueAfter: r.resync()}
	}
	if r.Routes == nil {
		message := "no route applier is configured; the service cannot be published"
		SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionExposed,
			metav1.ConditionFalse, joczboxv1alpha1.ReasonRouteNotApplied, message, generation)
		return ctrl.Result{RequeueAfter: r.resync()}
	}
	if r.RouteStatus == nil {
		message := "no route status reader is configured; exposure cannot be verified"
		SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionExposed,
			metav1.ConditionFalse, joczboxv1alpha1.ReasonRouteNotApplied, message, generation)
		return ctrl.Result{RequeueAfter: r.resync()}
	}

	desired := make(map[string]exposureTarget, len(targets))
	for _, target := range targets {
		desired[target.Service] = target
	}
	if result, done := r.withdrawUndeclared(ctx, workspace, sandboxName, desired, record, generation, services); done {
		return result
	}

	for _, target := range targets {
		// Expose only when the service is absent or its port differs. A steady
		// workspace must not issue gateway writes, and Expose is a write
		// request even when the gateway treats it as a no-op.
		service, found := findExposedService(services, target.Service)
		if !found || service.TargetPort != uint32(target.Port) {
			service, err = writer.ExposeWithOptions(ctx, sandboxName, target.Service, uint32(target.Port), gateway.ExposeOptions{AuthorizationMode: target.AuthorizationMode})
			if err != nil {
				SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionExposed,
					metav1.ConditionFalse, joczboxv1alpha1.ReasonGatewayExposeFailed,
					fmt.Sprintf("expose service %q: %v", target.Service, err), generation)
				return ctrl.Result{RequeueAfter: r.resync()}
			}
		}
		mergeExposedService(&workspace.Status, service, target.PairURL)

		for _, object := range r.routeObjects(workspace, sandboxName, record.Namespace, target) {
			if err := r.Routes.Apply(ctx, object); err != nil {
				SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionExposed,
					metav1.ConditionFalse, joczboxv1alpha1.ReasonRouteNotApplied,
					fmt.Sprintf("apply %s %s: %v", object.GetKind(), object.GetName(), err), generation)
				return ctrl.Result{RequeueAfter: r.resync()}
			}
		}
	}

	if failure := r.exposureAcceptance(ctx, record.Namespace, sandboxName, targets); failure != nil {
		SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionExposed,
			metav1.ConditionFalse, failure.reason, failure.message, generation)
		requeue := r.resync()
		if failure.reason == joczboxv1alpha1.ReasonRoutePending {
			requeue = routeStatusRequeue
		}
		return ctrl.Result{RequeueAfter: requeue}
	}

	urls := make([]string, 0, len(targets))
	for _, target := range targets {
		urls = append(urls, target.PairURL)
	}
	SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionExposed,
		metav1.ConditionTrue, joczboxv1alpha1.ReasonExposureReady,
		fmt.Sprintf("services exposed at %s", strings.Join(urls, ", ")), generation)

	r.ensurePairingLink(ctx, workspace, sandbox)
	return ctrl.Result{RequeueAfter: r.resync()}
}

// withdrawUndeclared removes gateway services and route objects that are no
// longer declared. It uses the gateway's service list as well as status, so a
// lost status entry still withdraws the service.
func (r *WorkspaceReconciler) withdrawUndeclared(ctx context.Context, workspace *joczboxv1alpha1.Workspace, sandboxName string, desired map[string]exposureTarget, record hypershell.Gateway, generation int64, services []gateway.Service) (ctrl.Result, bool) {
	names := make(map[string]struct{})
	for _, service := range services {
		names[service.Name] = struct{}{}
	}
	for _, service := range workspace.Status.ExposedServices {
		names[service.Name] = struct{}{}
	}
	writer := r.writerAdapter()
	for name := range names {
		if _, keep := desired[name]; keep {
			continue
		}
		if writer != nil {
			if _, found := findExposedService(services, name); found {
				if err := writer.Unexpose(ctx, sandboxName, name); err != nil {
					SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionExposed,
						metav1.ConditionFalse, joczboxv1alpha1.ReasonGatewayExposeFailed,
						fmt.Sprintf("withdraw service %q: %v", name, err), generation)
					return ctrl.Result{RequeueAfter: r.resync()}, true
				}
			}
		}
		removeExposedService(&workspace.Status, name)
		if r.Routes != nil && record.Namespace != "" {
			for _, ref := range routeRefs(r.openshellWorkspace(), sandboxName, name) {
				if err := r.Routes.Delete(ctx, ref.gvk, record.Namespace, ref.name); err != nil {
					SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionExposed,
						metav1.ConditionFalse, joczboxv1alpha1.ReasonRouteNotApplied,
						fmt.Sprintf("delete %s %s: %v", ref.gvk.Kind, ref.name, err), generation)
					return ctrl.Result{RequeueAfter: r.resync()}, true
				}
			}
		}
	}
	return ctrl.Result{}, false
}

// removeExposure withdraws every service and route object. It is idempotent.
func (r *WorkspaceReconciler) removeExposure(ctx context.Context, workspace *joczboxv1alpha1.Workspace, sandboxName string, record hypershell.Gateway, generation int64, services []gateway.Service) {
	names := make(map[string]struct{})
	for _, service := range services {
		names[service.Name] = struct{}{}
	}
	for _, service := range workspace.Status.ExposedServices {
		names[service.Name] = struct{}{}
	}
	for _, service := range exposureServices(workspace) {
		names[service.Name] = struct{}{}
	}
	writer := r.writerAdapter()
	for name := range names {
		if writer != nil {
			if _, found := findExposedService(services, name); found {
				if err := writer.Unexpose(ctx, sandboxName, name); err != nil {
					SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionExposed,
						metav1.ConditionFalse, joczboxv1alpha1.ReasonGatewayExposeFailed,
						fmt.Sprintf("withdraw service %q: %v", name, err), generation)
					return
				}
			}
		}
		removeExposedService(&workspace.Status, name)
		if r.Routes != nil && record.Namespace != "" {
			for _, ref := range routeRefs(r.openshellWorkspace(), sandboxName, name) {
				if err := r.Routes.Delete(ctx, ref.gvk, record.Namespace, ref.name); err != nil {
					SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionExposed,
						metav1.ConditionFalse, joczboxv1alpha1.ReasonRouteNotApplied,
						fmt.Sprintf("delete %s %s: %v", ref.gvk.Kind, ref.name, err), generation)
					return
				}
			}
		}
	}
	SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionExposed,
		metav1.ConditionFalse, joczboxv1alpha1.ReasonExposureDisabled, "exposure mode is none", generation)
}

// routeRef identifies one exposure object in the gateway namespace.
type routeRef struct {
	gvk  schema.GroupVersionKind
	name string
}

// routeRefs are the two objects that make up one service's exposure.
func routeRefs(scope, sandboxName, service string) []routeRef {
	name := routeObjectName(scope, sandboxName, service)
	return []routeRef{
		{HTTPRouteGVK, name},
		{BackendTrafficPolicyGVK, name + "-streaming"},
	}
}

// exposureAcceptance reads every declared service's route and returns the first
// failure. A missing status is pending, not a terminal failure.
func (r *WorkspaceReconciler) exposureAcceptance(ctx context.Context, namespace, sandboxName string, targets []exposureTarget) *exposureFailure {
	for _, target := range targets {
		name := routeObjectName(r.openshellWorkspace(), sandboxName, target.Service)
		route, err := r.RouteStatus.Get(ctx, HTTPRouteGVK, namespace, name)
		if apierrors.IsNotFound(err) {
			return &exposureFailure{
				reason:  joczboxv1alpha1.ReasonRoutePending,
				message: fmt.Sprintf("service %q: HTTPRoute %s has not been created yet", target.Service, name),
			}
		}
		if err != nil {
			return &exposureFailure{
				reason:  joczboxv1alpha1.ReasonRouteNotApplied,
				message: fmt.Sprintf("service %q: read HTTPRoute %s: %v", target.Service, name, err),
			}
		}
		if failure := routeAcceptanceFailure(route, r.RouteGateway, r.RouteGatewayNamespace, r.RouteSection); failure != nil {
			failure.message = fmt.Sprintf("service %q: %s", target.Service, failure.message)
			return failure
		}
	}
	return nil
}

// routeAcceptanceFailure interprets one HTTPRoute's status for the configured
// parent.
func routeAcceptanceFailure(route *unstructured.Unstructured, gateway, namespace, section string) *exposureFailure {
	parents, found, _ := unstructured.NestedSlice(route.Object, "status", "parents")
	if !found || len(parents) == 0 {
		return &exposureFailure{
			reason:  joczboxv1alpha1.ReasonRoutePending,
			message: fmt.Sprintf("HTTPRoute %s has no parent status yet", route.GetName()),
		}
	}
	for _, raw := range parents {
		parent, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		ref, _ := parent["parentRef"].(map[string]any)
		if name, _ := ref["name"].(string); name != gateway {
			continue
		}
		if ns, _ := ref["namespace"].(string); ns != "" && ns != namespace {
			continue
		}
		if sec, _ := ref["sectionName"].(string); sec != "" && sec != section {
			continue
		}
		conditions, _ := parent["conditions"].([]any)
		accepted, acceptedMessage := routeCondition(conditions, "Accepted")
		resolved, resolvedMessage := routeCondition(conditions, "ResolvedRefs")
		if accepted == "" {
			return &exposureFailure{
				reason:  joczboxv1alpha1.ReasonRoutePending,
				message: fmt.Sprintf("HTTPRoute %s has no Accepted condition yet", route.GetName()),
			}
		}
		if accepted != "True" {
			return &exposureFailure{
				reason:  joczboxv1alpha1.ReasonRouteNotAccepted,
				message: fmt.Sprintf("Gateway %s/%s rejected the route: %s", namespace, gateway, firstNonEmpty(acceptedMessage, accepted)),
			}
		}
		if resolved == "" {
			return &exposureFailure{
				reason:  joczboxv1alpha1.ReasonRoutePending,
				message: fmt.Sprintf("HTTPRoute %s has no ResolvedRefs condition yet", route.GetName()),
			}
		}
		if resolved != "True" {
			return &exposureFailure{
				reason:  joczboxv1alpha1.ReasonRouteBackendUnresolved,
				message: fmt.Sprintf("Gateway %s/%s did not resolve the route's backend: %s", namespace, gateway, firstNonEmpty(resolvedMessage, resolved)),
			}
		}
		return nil
	}
	if len(parents) > 0 {
		return &exposureFailure{
			reason: joczboxv1alpha1.ReasonRouteNotAccepted,
			message: fmt.Sprintf("HTTPRoute %s is not accepted by Gateway %s/%s (section %s); its status names a different parent",
				route.GetName(), namespace, gateway, section),
		}
	}
	return &exposureFailure{
		reason:  joczboxv1alpha1.ReasonRoutePending,
		message: fmt.Sprintf("HTTPRoute %s has not been accepted by Gateway %s/%s (section %s)", route.GetName(), namespace, gateway, section),
	}
}

// routeCondition returns a condition's status and message.
func routeCondition(conditions []any, kind string) (status, message string) {
	for _, raw := range conditions {
		condition, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if condition["type"] != kind {
			continue
		}
		status, _ = condition["status"].(string)
		message, _ = condition["message"].(string)
		return status, message
	}
	return "", ""
}

// cleanupPreviousRoutes removes exposure objects from the gateway namespace and
// scope this workspace used before the gateway or scope changed. The routes
// live beside the gateway, not with the Workspace, so they cannot move
// themselves.
func (r *WorkspaceReconciler) cleanupPreviousRoutes(ctx context.Context, workspace *joczboxv1alpha1.Workspace, previousNamespace, previousScope string, record hypershell.Gateway, generation int64) (ctrl.Result, bool) {
	sandboxName := workspace.Status.SandboxName
	if sandboxName == "" || r.Routes == nil {
		return ctrl.Result{}, false
	}
	currentScope := r.openshellWorkspace()
	previousScope = firstNonEmpty(previousScope, currentScope)
	namespaceChanged := previousNamespace != "" && previousNamespace != record.Namespace
	scopeChanged := previousScope != currentScope
	if !namespaceChanged && !scopeChanged {
		return ctrl.Result{}, false
	}

	names := make(map[string]struct{})
	for _, service := range workspace.Status.ExposedServices {
		names[service.Name] = struct{}{}
	}
	for _, service := range exposureServices(workspace) {
		names[service.Name] = struct{}{}
	}
	if len(names) == 0 {
		names[defaultServiceName] = struct{}{}
	}

	remove := func(namespace, scope string) error {
		if namespace == "" {
			return nil
		}
		for name := range names {
			for _, ref := range routeRefs(scope, sandboxName, name) {
				if err := r.Routes.Delete(ctx, ref.gvk, namespace, ref.name); err != nil {
					return fmt.Errorf("delete %s %s from %s: %w", ref.gvk.Kind, ref.name, namespace, err)
				}
			}
		}
		return nil
	}

	if namespaceChanged {
		if err := remove(previousNamespace, previousScope); err != nil {
			SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionExposed,
				metav1.ConditionFalse, joczboxv1alpha1.ReasonRouteNotApplied,
				fmt.Sprintf("clean previous gateway namespace: %v", err), generation)
			return ctrl.Result{RequeueAfter: r.resync()}, true
		}
	}
	if scopeChanged && record.Namespace != "" {
		if err := remove(record.Namespace, previousScope); err != nil {
			SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionExposed,
				metav1.ConditionFalse, joczboxv1alpha1.ReasonRouteNotApplied,
				fmt.Sprintf("clean previous OpenShell scope: %v", err), generation)
			return ctrl.Result{RequeueAfter: r.resync()}, true
		}
	}
	log.FromContext(ctx).Info("removed exposure objects from the previous location",
		"namespace", previousNamespace, "scope", previousScope, "sandbox", sandboxName)
	return ctrl.Result{}, false
}

// findExposedService returns the gateway service with the given name.
func findExposedService(services []gateway.Service, name string) (gateway.Service, bool) {
	for _, service := range services {
		if service.Name == name {
			return service, true
		}
	}
	return gateway.Service{}, false
}

// reportExposure records a target-resolution failure.
func (r *WorkspaceReconciler) reportExposure(workspace *joczboxv1alpha1.Workspace, generation int64, err error) ctrl.Result {
	reason := joczboxv1alpha1.ReasonRouteNotApplied
	if conditionErr, ok := AsConditionError(err); ok {
		reason = conditionErr.ConditionReason()
	}
	SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionExposed,
		metav1.ConditionFalse, reason, err.Error(), generation)
	return ctrl.Result{RequeueAfter: r.resync()}
}

// ensurePairingLink mints a one-time link when the sandbox is usable and either
// no link exists or the workspace asks for a new one with
// AnnotationRequestPairing. It does not refresh on a timer: a link is
// single-use and expires in five minutes, so a periodically rewritten Secret
// would almost always hold a dead link. The link is written to a Secret and
// never to status or logs.
func (r *WorkspaceReconciler) ensurePairingLink(ctx context.Context, workspace *joczboxv1alpha1.Workspace, sandbox gateway.Sandbox) {
	writer := r.writerAdapter()
	if writer == nil || sandbox.Phase != sandboxPhaseReady {
		return
	}

	key := types.NamespacedName{Namespace: workspace.Namespace, Name: PairingSecretPrefix + workspace.Name}
	existing := &corev1.Secret{}
	getErr := r.Get(ctx, key, existing)
	if getErr != nil && !apierrors.IsNotFound(getErr) {
		log.FromContext(ctx).V(1).Info("pairing Secret is unreadable", "secret", key.Name)
		return
	}

	request := workspace.Annotations[joczboxv1alpha1.AnnotationRequestPairing]
	if getErr == nil && existing.Annotations[pairingRequestKey] == request && len(existing.Data[PairingKeyURL]) > 0 {
		// Already minted for this request. A link is not refreshed speculatively.
		return
	}

	output, err := writer.Exec(ctx, sandbox.Name, []string{pairCommand})
	if err != nil {
		// The existing link stays as it is; the next request retries.
		log.FromContext(ctx).V(1).Info("pairing command failed", "sandbox", sandbox.Name)
		return
	}
	link := firstURL(output)
	if link == "" {
		log.FromContext(ctx).V(1).Info("pairing command returned no URL", "sandbox", sandbox.Name)
		return
	}

	now := time.Now().UTC()
	annotations := map[string]string{
		PairingRefreshedAnnotation: now.Format(time.RFC3339),
		PairingExpiresAnnotation:   now.Add(pairingTTL).Format(time.RFC3339),
		pairingRequestKey:          request,
	}
	if apierrors.IsNotFound(getErr) {
		secret := &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{
				Name:        key.Name,
				Namespace:   key.Namespace,
				Labels:      pairingLabels(workspace),
				Annotations: annotations,
			},
			Type: corev1.SecretTypeOpaque,
			Data: map[string][]byte{PairingKeyURL: []byte(link)},
		}
		if err := r.Create(ctx, secret); err != nil {
			log.FromContext(ctx).V(1).Info("pairing Secret was not created", "secret", key.Name)
			return
		}
		log.FromContext(ctx).V(1).Info("pairing link created", "secret", key.Name)
		return
	}

	if existing.Data == nil {
		existing.Data = map[string][]byte{}
	}
	existing.Data[PairingKeyURL] = []byte(link)
	if existing.Annotations == nil {
		existing.Annotations = map[string]string{}
	}
	for name, value := range annotations {
		existing.Annotations[name] = value
	}
	if err := r.Update(ctx, existing); err != nil {
		log.FromContext(ctx).V(1).Info("pairing Secret was not updated", "secret", key.Name)
		return
	}
	log.FromContext(ctx).V(1).Info("pairing link refreshed", "secret", key.Name)
}

// pairingLabels are the ownership markers on the pairing Secret.
func pairingLabels(workspace *joczboxv1alpha1.Workspace) map[string]string {
	return map[string]string{
		labelManagedBy: managedByOperator,
		labelPartOf:    partOfValue,
		labelWorkspace: workspace.Name,
	}
}

// firstURL extracts the first http(s) URL from command output without logging
// the output itself.
func firstURL(output string) string {
	match := urlPattern.FindString(output)
	if match == "" {
		return ""
	}
	parsed, err := url.Parse(match)
	if err != nil || parsed.Host == "" {
		return ""
	}
	return match
}
