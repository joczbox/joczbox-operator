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
	"sort"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	joczboxv1alpha1 "github.com/joczbox/joczbox-operator/api/v1alpha1"
	"github.com/joczbox/joczbox-operator/internal/gateway"
	"github.com/joczbox/joczbox-operator/internal/hypershell"
)

const (
	// defaultResync is the periodic requeue for remote state.
	defaultResync = 60 * time.Second
	// authRetryDelay bounds how long a rejected credential waits before the
	// next attempt mints a new one.
	authRetryDelay = 30 * time.Second

	// Sandbox phases reported by the gateway that map to a stopped workspace.
	sandboxPhaseReady      = "Ready"
	sandboxPhaseError      = "Error"
	sandboxPhaseDeleting   = "Deleting"
	sandboxPhaseStopped    = "Stopped"
	sandboxPhaseSuspended  = "Suspended"
	sandboxPhaseStopping   = "Stopping"
	sandboxPhaseSuspending = "Suspending"
)

// sandboxGVK is the CRD OpenShell owns. The operator observes it; it never
// writes it.
var sandboxGVK = schema.GroupVersionKind{Group: "agents.x-k8s.io", Version: "v1beta1", Kind: "Sandbox"}

// ErrWriteModeUnsupported is returned when a caller asks an S0 build to run
// with writes enabled. S0 has exactly one write: its own status subresource.
var ErrWriteModeUnsupported = errors.New("S0 is read-only: --read-only=false is not supported")

// CheckReadOnlyMode rejects a request to enable writes. Startup calls it so an
// operator built for S0 can never be reconfigured into a writer.
func CheckReadOnlyMode(readOnly bool) error {
	if !readOnly {
		return ErrWriteModeUnsupported
	}
	return nil
}

// WorkspaceReconciler reports the observed state of a Workspace. It reads the
// platform gateway and the agent-sandbox CR and writes nothing but the status
// subresource of the Workspace itself.
type WorkspaceReconciler struct {
	client.Client
	Scheme *runtime.Scheme

	// Discovery resolves the platform gateway record; Record is the record
	// resolved at startup.
	Discovery hypershell.Discovery
	Record    hypershell.Gateway
	// Gateway is the read-only OpenShell surface.
	Gateway gateway.Gateway

	// ReadOnly must be set. A false value stops the reconciler.
	ReadOnly bool
	// Resync is the periodic requeue for remote state.
	Resync time.Duration
	// CredentialRef names the Secret holding the platform credential. It is
	// used by startup wiring, not by a reconcile.
	CredentialRef types.NamespacedName
}

// NewWorkspaceReconciler builds a reconciler in read-only mode with the
// default resync. Callers add adapters and the resolved gateway record.
func NewWorkspaceReconciler(c client.Client, scheme *runtime.Scheme) *WorkspaceReconciler {
	return &WorkspaceReconciler{
		Client:   c,
		Scheme:   scheme,
		ReadOnly: true,
		Resync:   defaultResync,
	}
}

// resync returns the configured resync interval, defaulting when unset.
func (r *WorkspaceReconciler) resync() time.Duration {
	if r.Resync > 0 {
		return r.Resync
	}
	return defaultResync
}

// S0 RBAC: read-only. The only write is the status subresource.
// +kubebuilder:rbac:groups=joczbox.kieley.io,resources=workspaces,verbs=get;list;watch
// +kubebuilder:rbac:groups=joczbox.kieley.io,resources=workspaces/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=agents.x-k8s.io,resources=sandboxes,verbs=get;list;watch
// +kubebuilder:rbac:groups="",resources=secrets,verbs=get
// +kubebuilder:rbac:groups="",resources=configmaps,verbs=get

// Reconcile derives the workspace status from reads. The single status write is
// skipped when the derived status is unchanged, so a steady workspace produces
// no API traffic beyond the reads.
func (r *WorkspaceReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	if !r.ReadOnly {
		return ctrl.Result{}, ErrWriteModeUnsupported
	}

	workspace := &joczboxv1alpha1.Workspace{}
	if err := r.Get(ctx, req.NamespacedName, workspace); err != nil {
		// No finalizer exists in S0: a deleted workspace leaves everything
		// behind, so nothing to clean up.
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if !workspace.DeletionTimestamp.IsZero() {
		return ctrl.Result{}, nil
	}

	start := time.Now()
	before := workspace.Status.DeepCopy()
	result, err := r.reconcile(ctx, workspace)
	if statusErr := r.writeStatus(ctx, workspace, before); statusErr != nil {
		observeReconcile("", time.Since(start).Seconds(), true)
		return ctrl.Result{}, statusErr
	}
	observeReconcile(string(workspace.Status.Phase), time.Since(start).Seconds(), err != nil)
	return result, err
}

// writeStatus persists the derived status only when it changed.
func (r *WorkspaceReconciler) writeStatus(ctx context.Context, workspace *joczboxv1alpha1.Workspace, before *joczboxv1alpha1.WorkspaceStatus) error {
	if StatusEqual(before, &workspace.Status) {
		return nil
	}
	if err := r.Status().Update(ctx, workspace); err != nil {
		if apierrors.IsConflict(err) {
			// A newer generation is in flight; reconcile it next.
			return nil
		}
		return fmt.Errorf("update workspace status: %w", err)
	}
	logf.FromContext(ctx).V(1).Info("workspace status updated", "phase", workspace.Status.Phase)
	return nil
}

// reconcile mutates only workspace.Status.
func (r *WorkspaceReconciler) reconcile(ctx context.Context, workspace *joczboxv1alpha1.Workspace) (ctrl.Result, error) {
	generation := workspace.Generation
	workspace.Status.SandboxName = ResolveSandboxName(workspace)

	if err := ValidateSpec(workspace); err != nil {
		reason := joczboxv1alpha1.ReasonValidationFailed
		if conditionErr, ok := AsConditionError(err); ok {
			reason = conditionErr.ConditionReason()
		}
		// The running workspace is described by the last validated spec, so
		// Deployed, Ready, phase and boundSpec are deliberately untouched.
		SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionValid,
			metav1.ConditionFalse, reason, err.Error(), generation)
		workspace.Status.ObservedGeneration = workspace.Status.BoundGeneration
		logf.FromContext(ctx).Info("workspace spec rejected", "reason", reason, "message", err.Error())
		return ctrl.Result{}, nil
	}

	SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionValid,
		metav1.ConditionTrue, joczboxv1alpha1.ReasonValidationSucceeded, "spec accepted", generation)
	workspace.Status.BoundSpec = SnapshotBoundSpec(workspace.Spec)
	workspace.Status.BoundGeneration = generation
	workspace.Status.ObservedGeneration = generation

	if r.Gateway == nil {
		return r.reportGatewayFailure(workspace, generation,
			NewTransientError(joczboxv1alpha1.ReasonGatewayUnreachable, "no gateway client is configured")), nil
	}

	status, err := r.Gateway.Status(ctx)
	if err != nil {
		return r.reportGatewayFailure(workspace, generation, err), nil
	}

	workspace.Status.Gateway = joczboxv1alpha1.GatewayState{
		Name:      r.Record.Name,
		Namespace: r.Record.Namespace,
		Endpoint:  r.Record.Endpoint,
		Version:   firstNonEmpty(status.Version, r.Record.Version),
		Reachable: true,
	}
	SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionGatewayReachable,
		metav1.ConditionTrue, joczboxv1alpha1.ReasonGatewayReady, "gateway responded", generation)

	conflicts, err := r.duplicateClaims(ctx, workspace)
	if err != nil {
		return ctrl.Result{}, NewTransientErrorWithCause(joczboxv1alpha1.ReasonReadFailed, err,
			"cannot list workspaces for claim detection")
	}

	sandboxName := workspace.Status.SandboxName
	sandbox, err := r.Gateway.GetSandbox(ctx, sandboxName)
	if err != nil {
		if errors.Is(err, gateway.ErrNotFound) {
			message := fmt.Sprintf("sandbox %q was not found; a pinned sandbox is never created", sandboxName)
			SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionDeployed,
				metav1.ConditionFalse, joczboxv1alpha1.ReasonSandboxNotFound, message, generation)
			SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionReady,
				metav1.ConditionFalse, joczboxv1alpha1.ReasonSandboxNotFound, message, generation)
			workspace.Status.Phase = joczboxv1alpha1.WorkspacePhaseDegraded
			workspace.Status.ExposedServices = nil
			workspace.Status.PolicyVersion = 0
			return ctrl.Result{RequeueAfter: r.resync()}, nil
		}
		return r.reportGatewayFailure(workspace, generation, err), nil
	}

	services, err := r.Gateway.ListServices(ctx, sandbox.Name)
	if err != nil {
		return r.reportGatewayFailure(workspace, generation, err), nil
	}
	workspace.Status.ExposedServices = exposedServices(services)

	workspace.Status.PolicyVersion = sandbox.PolicyVersion
	if policy, err := r.Gateway.PolicyStatus(ctx, sandbox.Name); err == nil && policy.Version > workspace.Status.PolicyVersion {
		workspace.Status.PolicyVersion = policy.Version
	}

	SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionDeployed,
		metav1.ConditionTrue, joczboxv1alpha1.ReasonSandboxFound,
		fmt.Sprintf("sandbox %q observed", sandbox.Name), generation)

	applySandboxReadiness(workspace, generation, sandbox.Phase)

	if len(conflicts) > 0 {
		SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionReady,
			metav1.ConditionFalse, joczboxv1alpha1.ReasonDuplicateClaim,
			fmt.Sprintf("sandbox %q is also claimed by workspace(s) %s", sandboxName, strings.Join(conflicts, ", ")),
			generation)
		workspace.Status.Phase = joczboxv1alpha1.WorkspacePhaseDegraded
	}

	return ctrl.Result{RequeueAfter: r.resync()}, nil
}

// applySandboxReadiness maps the sandbox phase onto Deployed/Ready and the
// workspace phase. A sandbox that is present is deployed even while starting or
// stopped; Ready answers whether the workspace is usable.
func applySandboxReadiness(workspace *joczboxv1alpha1.Workspace, generation int64, phase string) {
	switch phase {
	case sandboxPhaseReady:
		SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionReady,
			metav1.ConditionTrue, joczboxv1alpha1.ReasonReconciled, "sandbox is ready", generation)
		workspace.Status.Phase = joczboxv1alpha1.WorkspacePhaseReady
	case sandboxPhaseStopped, sandboxPhaseSuspended, sandboxPhaseStopping, sandboxPhaseSuspending:
		SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionReady,
			metav1.ConditionFalse, joczboxv1alpha1.ReasonSandboxStopped,
			fmt.Sprintf("sandbox is %s", strings.ToLower(phase)), generation)
		workspace.Status.Phase = joczboxv1alpha1.WorkspacePhaseStopped
	case sandboxPhaseDeleting:
		// Terminating is progress, not failure.
		SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionReady,
			metav1.ConditionFalse, joczboxv1alpha1.ReasonSandboxTerminating,
			"sandbox is terminating", generation)
		workspace.Status.Phase = joczboxv1alpha1.WorkspacePhasePending
	case sandboxPhaseError:
		SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionReady,
			metav1.ConditionFalse, joczboxv1alpha1.ReasonSandboxNotReady,
			"sandbox reports an error", generation)
		workspace.Status.Phase = joczboxv1alpha1.WorkspacePhaseDegraded
	default:
		SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionReady,
			metav1.ConditionFalse, joczboxv1alpha1.ReasonSandboxNotReady,
			fmt.Sprintf("sandbox is %s", strings.ToLower(firstNonEmpty(phase, "unknown"))), generation)
		workspace.Status.Phase = joczboxv1alpha1.WorkspacePhasePending
	}
}

// reportGatewayFailure records GatewayReachable=False and preserves the last
// known phase, so an outage does not flap the reported state or crash-loop.
func (r *WorkspaceReconciler) reportGatewayFailure(workspace *joczboxv1alpha1.Workspace, generation int64, err error) ctrl.Result {
	state := workspace.Status.Gateway
	if state.Name == "" {
		state = joczboxv1alpha1.GatewayState{
			Name:      r.Record.Name,
			Namespace: r.Record.Namespace,
			Endpoint:  r.Record.Endpoint,
			Version:   r.Record.Version,
		}
	}
	state.Reachable = false
	workspace.Status.Gateway = state

	if workspace.Status.Phase == "" {
		workspace.Status.Phase = joczboxv1alpha1.WorkspacePhasePending
	}

	reason := joczboxv1alpha1.ReasonGatewayUnreachable
	message := "gateway is unreachable"
	requeue := r.resync()
	if errors.Is(err, gateway.ErrUnauthenticated) {
		reason = joczboxv1alpha1.ReasonGatewayUnauthenticated
		message = "gateway rejected the operator credential; the next attempt mints a new one"
		if requeue > authRetryDelay {
			requeue = authRetryDelay
		}
	}
	SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionGatewayReachable,
		metav1.ConditionFalse, reason, message, generation)
	return ctrl.Result{RequeueAfter: requeue}
}

// duplicateClaims names the other workspaces in this namespace that resolve to
// the same sandbox. Claim detection is namespace-scoped because the CR is
// namespaced and one installation owns one namespace; a claim outside it is not
// visible to a least-privilege install.
func (r *WorkspaceReconciler) duplicateClaims(ctx context.Context, workspace *joczboxv1alpha1.Workspace) ([]string, error) {
	list := &joczboxv1alpha1.WorkspaceList{}
	if err := r.List(ctx, list, client.InNamespace(workspace.Namespace)); err != nil {
		return nil, err
	}
	claimed := ResolveSandboxName(workspace)
	var conflicts []string
	for i := range list.Items {
		other := &list.Items[i]
		if other.Name == workspace.Name || !other.DeletionTimestamp.IsZero() {
			continue
		}
		if ResolveSandboxName(other) == claimed {
			conflicts = append(conflicts, other.Name)
		}
	}
	sort.Strings(conflicts)
	return conflicts, nil
}

// mapSandboxToWorkspaces enqueues the workspaces that report this sandbox.
func (r *WorkspaceReconciler) mapSandboxToWorkspaces(ctx context.Context, obj client.Object) []reconcile.Request {
	list := &joczboxv1alpha1.WorkspaceList{}
	if err := r.List(ctx, list, client.InNamespace(obj.GetNamespace())); err != nil {
		logf.FromContext(ctx).Error(err, "cannot map sandbox to workspaces", "sandbox", obj.GetName())
		return nil
	}
	var requests []reconcile.Request
	for i := range list.Items {
		workspace := &list.Items[i]
		if workspace.Status.SandboxName == obj.GetName() || ResolveSandboxName(workspace) == obj.GetName() {
			requests = append(requests, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(workspace)})
		}
	}
	return requests
}

// SetupWithManager watches workspaces and, when the CRD is installed, the
// agent-sandbox Sandbox instances they report.
//
// The Sandbox watch is mapped by name because OpenShell owns those objects and
// sets no owner reference to our workspace. It is skipped when the CRD is
// absent so the operator still starts on a cluster without OpenShell.
func (r *WorkspaceReconciler) SetupWithManager(mgr ctrl.Manager) error {
	builderFor := func() *builder.Builder {
		return ctrl.NewControllerManagedBy(mgr).
			For(&joczboxv1alpha1.Workspace{}, builder.WithPredicates(predicate.Or(
				predicate.GenerationChangedPredicate{},
				predicate.AnnotationChangedPredicate{},
			)))
	}

	if _, err := mgr.GetRESTMapper().RESTMapping(sandboxGVK.GroupKind(), sandboxGVK.Version); err != nil {
		ctrl.Log.WithName("setup").Info("agent-sandbox CRD not installed; Sandbox watch disabled",
			"sandbox", sandboxGVK.String())
		return builderFor().Named("workspace").Complete(r)
	}

	sandbox := &unstructured.Unstructured{}
	sandbox.SetGroupVersionKind(sandboxGVK)
	return builderFor().
		Watches(sandbox, handler.EnqueueRequestsFromMapFunc(r.mapSandboxToWorkspaces)).
		Named("workspace").
		Complete(r)
}

// firstNonEmpty returns the first non-empty string.
func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// exposedServices converts gateway services into reported endpoints, ordered by
// name so repeated reads produce identical status.
func exposedServices(services []gateway.Service) []joczboxv1alpha1.ExposedService {
	if len(services) == 0 {
		return nil
	}
	out := make([]joczboxv1alpha1.ExposedService, 0, len(services))
	for _, service := range services {
		out = append(out, joczboxv1alpha1.ExposedService{
			Name: service.Name,
			Port: int32(service.TargetPort), //nolint:gosec // a TCP port is validated at the CRD and in ValidateSpec
			URL:  service.URL,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
