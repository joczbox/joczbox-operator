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
	// routeParentNamespace/-Section identify the Gateway listener the route
	// attaches to.
	routeParentNamespace = "openshift-ingress"
	routeParentSection   = "grpc"
	// routeBackendName/-Port are the gateway's own Service. The port is the
	// Service's `http` port (chart service.httpPort, appProtocol http), not its
	// `grpc` port (8080). Sandbox-service traffic carries plain HTTP and
	// WebSocket, and Envoy speaks HTTP/2 to an `appProtocol: grpc` backend where
	// `Connection: Upgrade` is forbidden, so the upgrade is reset. The `http`
	// port fronts the same pod port but makes Envoy dial HTTP/1.1, which carries
	// the upgrade (routing spec OSG-ROUT-13).
	routeBackendName = "openshell-gateway"
	routeBackendPort = 8090
	// defaultExposurePort is the OpenCode server port.
	defaultExposurePort = 15000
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

// exposureTarget is the resolved intent: where the service is published.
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
	// PairURL and WebOrigin are the values the sandbox receives at create.
	PairURL   string
	WebOrigin string
}

// exposureMode normalises the mode, applying the CRD default in memory.
func exposureMode(workspace *joczboxv1alpha1.Workspace) joczboxv1alpha1.ExposureMode {
	if workspace.Spec.Exposure.Mode == "" {
		return joczboxv1alpha1.ExposureModeService
	}
	return workspace.Spec.Exposure.Mode
}

// exposureTarget resolves the public host and the create-time environment
// values. The host shapes come from the published contract: the gateway serves
// <workspace>--<sandbox>--<service> under the base domain.
func (r *WorkspaceReconciler) exposureTarget(workspace *joczboxv1alpha1.Workspace, sandboxName string) (exposureTarget, error) {
	mode := exposureMode(workspace)
	port := workspace.Spec.Exposure.Port
	if port == 0 {
		port = defaultExposurePort
	}
	target := exposureTarget{
		Mode:    mode,
		Service: firstNonEmpty(workspace.Spec.Exposure.ServiceName, defaultServiceName),
		Port:    port,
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
	target.BaseDomain = baseDomain
	target.Host = fmt.Sprintf("%s--%s--%s.%s", r.openshellWorkspace(), sandboxName, target.Service, baseDomain)
	target.PairURL = "https://" + target.Host + "/"
	target.WebOrigin = fmt.Sprintf("https://%s--%s--web.%s", r.openshellWorkspace(), sandboxName, baseDomain)
	return target, nil
}

// exposureEnvironment is the create-time view of the target.
func (r *WorkspaceReconciler) exposureEnvironment(workspace *joczboxv1alpha1.Workspace, sandboxName string) (pairURL, webOrigin string, err error) {
	target, err := r.exposureTarget(workspace, sandboxName)
	if err != nil {
		return "", "", err
	}
	return target.PairURL, target.WebOrigin, nil
}

// routeObjects builds both exposure objects in their desired state.
func (r *WorkspaceReconciler) routeObjects(workspace *joczboxv1alpha1.Workspace, sandboxName, namespace string, target exposureTarget) []*unstructured.Unstructured {
	labels := map[string]any{
		labelPartOf:                 partOfValue,
		labelManagedBy:              managedByOperator,
		labelWorkspace:              workspace.Name,
		"joczbox.kieley.io/sandbox": sandboxName,
	}
	listener := firstNonEmpty(r.GatewayListener, "example-gateway-listener")

	route := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": HTTPRouteGVK.Group + "/" + HTTPRouteGVK.Version,
		"kind":       HTTPRouteGVK.Kind,
		"metadata": map[string]any{
			"name":      sandboxName + "-services",
			"namespace": namespace,
			"labels":    labels,
		},
		"spec": map[string]any{
			"parentRefs": []any{map[string]any{
				"name":        listener,
				"namespace":   routeParentNamespace,
				"sectionName": routeParentSection,
			}},
			"hostnames": []any{target.Host},
			"rules": []any{map[string]any{
				"filters": []any{map[string]any{
					"type": "RequestHeaderModifier",
					"requestHeaderModifier": map[string]any{
						"set": []any{map[string]any{
							"name":  "Origin",
							"value": fmt.Sprintf("http://127.0.0.1:%d", target.Port),
						}},
					},
				}},
				"backendRefs": []any{map[string]any{
					"name": routeBackendName,
					// Unstructured content must be JSON-compatible, so the
					// port is an int64, never an int.
					"port": int64(routeBackendPort),
				}},
			}},
		},
	}}

	policy := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": BackendTrafficPolicyGVK.Group + "/" + BackendTrafficPolicyGVK.Version,
		"kind":       BackendTrafficPolicyGVK.Kind,
		"metadata": map[string]any{
			"name":      sandboxName + "-streaming",
			"namespace": namespace,
			"labels":    labels,
		},
		"spec": map[string]any{
			"targetRefs": []any{map[string]any{
				"group": HTTPRouteGVK.Group,
				"kind":  HTTPRouteGVK.Kind,
				"name":  sandboxName + "-services",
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
	return []*unstructured.Unstructured{route, policy}
}

// reconcileExposure makes the declared exposure true. It never fails the
// reconcile: a route problem leaves the sandbox running and reports Exposed.
func (r *WorkspaceReconciler) reconcileExposure(ctx context.Context, workspace *joczboxv1alpha1.Workspace, sandbox gateway.Sandbox, record hypershell.Gateway, generation int64, services []gateway.Service) ctrl.Result {
	sandboxName := sandbox.Name
	target, err := r.exposureTarget(workspace, sandboxName)
	if err != nil {
		return r.reportExposure(workspace, generation, err)
	}

	if target.Mode != joczboxv1alpha1.ExposureModeService {
		r.removeExposure(ctx, workspace, sandboxName, record, generation, services)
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

	// Expose only when the service is absent or its port differs. A steady
	// workspace must not issue gateway writes (SC-002), and Expose is a write
	// request even when the gateway treats it as a no-op.
	service, found := findExposedService(services, target.Service)
	if !found || service.TargetPort != uint32(target.Port) {
		var err error
		service, err = writer.Expose(ctx, sandboxName, target.Service, uint32(target.Port))
		if err != nil {
			SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionExposed,
				metav1.ConditionFalse, joczboxv1alpha1.ReasonGatewayExposeFailed,
				fmt.Sprintf("expose service %q: %v", target.Service, err), generation)
			return ctrl.Result{RequeueAfter: r.resync()}
		}
	}
	// Report what is published, whether it was just created or already there.
	mergeExposedService(&workspace.Status, service)

	for _, object := range r.routeObjects(workspace, sandboxName, record.Namespace, target) {
		if err := r.Routes.Apply(ctx, object); err != nil {
			SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionExposed,
				metav1.ConditionFalse, joczboxv1alpha1.ReasonRouteNotApplied,
				fmt.Sprintf("apply %s %s: %v", object.GetKind(), object.GetName(), err), generation)
			return ctrl.Result{RequeueAfter: r.resync()}
		}
	}

	SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionExposed,
		metav1.ConditionTrue, joczboxv1alpha1.ReasonExposureReady,
		fmt.Sprintf("service exposed at %s", firstNonEmpty(service.URL, "https://"+target.Host)), generation)

	r.ensurePairingLink(ctx, workspace, sandbox)
	return ctrl.Result{RequeueAfter: r.resync()}
}

// removeExposure withdraws the service and the route objects. It is idempotent.
func (r *WorkspaceReconciler) removeExposure(ctx context.Context, workspace *joczboxv1alpha1.Workspace, sandboxName string, record hypershell.Gateway, generation int64, services []gateway.Service) {
	serviceName := firstNonEmpty(workspace.Spec.Exposure.ServiceName, defaultServiceName)
	if writer := r.writerAdapter(); writer != nil {
		// Withdraw only when something is published; a steady `none` workspace
		// must not issue a gateway write per resync.
		if _, found := findExposedService(services, serviceName); found {
			if err := writer.Unexpose(ctx, sandboxName, serviceName); err != nil {
				SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionExposed,
					metav1.ConditionFalse, joczboxv1alpha1.ReasonGatewayExposeFailed,
					fmt.Sprintf("withdraw service: %v", err), generation)
				return
			}
			removeExposedService(&workspace.Status, serviceName)
		}
	}
	if r.Routes != nil && record.Namespace != "" {
		for _, ref := range routeRefs(sandboxName) {
			if err := r.Routes.Delete(ctx, ref.gvk, record.Namespace, ref.name); err != nil {
				SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionExposed,
					metav1.ConditionFalse, joczboxv1alpha1.ReasonRouteNotApplied,
					fmt.Sprintf("delete %s %s: %v", ref.gvk.Kind, ref.name, err), generation)
				return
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

// routeRefs are the two objects that make up an exposure for one sandbox.
func routeRefs(sandboxName string) []routeRef {
	return []routeRef{
		{HTTPRouteGVK, sandboxName + "-services"},
		{BackendTrafficPolicyGVK, sandboxName + "-streaming"},
	}
}

// cleanupPreviousRoutes removes the exposure objects from the gateway namespace
// this workspace used before the gateway was reprovisioned. The routes live
// beside the gateway, not with the Workspace, so they cannot move themselves.
func (r *WorkspaceReconciler) cleanupPreviousRoutes(ctx context.Context, workspace *joczboxv1alpha1.Workspace, previousNamespace string, record hypershell.Gateway, generation int64) (ctrl.Result, bool) {
	sandboxName := workspace.Status.SandboxName
	if previousNamespace == "" || previousNamespace == record.Namespace || sandboxName == "" || r.Routes == nil {
		return ctrl.Result{}, false
	}
	for _, ref := range routeRefs(sandboxName) {
		if err := r.Routes.Delete(ctx, ref.gvk, previousNamespace, ref.name); err != nil {
			SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionExposed,
				metav1.ConditionFalse, joczboxv1alpha1.ReasonRouteNotApplied,
				fmt.Sprintf("delete %s %s from the previous gateway namespace %s: %v",
					ref.gvk.Kind, ref.name, previousNamespace, err), generation)
			return ctrl.Result{RequeueAfter: r.resync()}, true
		}
	}
	log.FromContext(ctx).Info("removed exposure objects from the previous gateway namespace",
		"namespace", previousNamespace, "sandbox", sandboxName)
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
