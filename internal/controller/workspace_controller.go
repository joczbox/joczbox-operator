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
	"sync"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/predicate"

	joczboxv1alpha1 "github.com/joczbox/joczbox-operator/api/v1alpha1"
	"github.com/joczbox/joczbox-operator/internal/gateway"
	"github.com/joczbox/joczbox-operator/internal/hypershell"
	"github.com/joczbox/joczbox-operator/internal/publish"
	"github.com/joczbox/joczbox-operator/internal/seed"
	"github.com/joczbox/joczbox-operator/internal/task"
)

// DefaultPublishPolicyProfile is the ConfigMap holding the publish-sandbox
// policy (no L4 forgejo rule; the provider supplies the L7 endpoint).
const DefaultPublishPolicyProfile = "joczbox-publish-policy"

const (
	// defaultResync is the periodic requeue for remote state.
	defaultResync = 60 * time.Second
	// authRetryDelay bounds how long a rejected credential waits before the
	// next attempt mints a new one.
	authRetryDelay = 30 * time.Second
	// defaultResolveInterval is how often the gateway record is re-read even
	// while reads succeed.
	defaultResolveInterval = 5 * time.Minute
	// defaultMinResolveInterval bounds failure-driven re-discovery.
	defaultMinResolveInterval = 5 * time.Second

	// Sandbox phases reported by the gateway that map to a stopped workspace.
	sandboxPhaseReady      = "Ready"
	sandboxPhaseError      = "Error"
	sandboxPhaseDeleting   = "Deleting"
	sandboxPhaseStopped    = "Stopped"
	sandboxPhaseSuspended  = "Suspended"
	sandboxPhaseStopping   = "Stopping"
	sandboxPhaseSuspending = "Suspending"
)

// errNoDiscovery and errNoGatewayName describe an unusable re-discovery setup.
var (
	errNoDiscovery   = errors.New("platform discovery is not configured")
	errNoGatewayName = errors.New("gateway name is not configured")
)

// WorkspaceReconciler reports the observed state of a Workspace. It reads the
// platform gateway and writes nothing but the status subresource of the
// Workspace itself.
type WorkspaceReconciler struct {
	client.Client
	Scheme *runtime.Scheme

	// GatewayName is the platform Gateway name (or namespace) that re-discovery
	// asks for. It is what keeps the operator following a reprovisioned gateway.
	GatewayName string
	// ResolveInterval re-reads the gateway record even while reads succeed
	// (default 5m). A reprovisioned gateway usually surfaces as a read failure
	// first, which triggers an immediate refresh.
	ResolveInterval time.Duration
	// MinResolveInterval bounds how often a failure may trigger re-discovery
	// (default 5s), so an outage cannot hammer the platform API.
	MinResolveInterval time.Duration

	// Resync is the periodic requeue for remote state.
	Resync time.Duration
	// GatewayBaseDomain is the public service domain used when the spec does
	// not set one.
	GatewayBaseDomain string
	// RouteGateway is the Gateway API Gateway name exposed routes attach to.
	// Empty fails closed with RouteNotConfigured.
	RouteGateway string
	// RouteGatewayNamespace is the namespace of that Gateway.
	RouteGatewayNamespace string
	// RouteSection is the listener section exposed routes attach to.
	RouteSection string
	// PublicScheme is the scheme of the published URL (https by default).
	PublicScheme string
	// PublicPort is the edge port of the published URL (443 by default).
	PublicPort int32
	// DefaultImage is used when the spec declares neither a digest nor a stream.
	DefaultImage string
	// OpenShellWorkspace is the gateway scope this installation owns. Empty
	// means the gateway default, so an installation that declares none is
	// unchanged.
	OpenShellWorkspace string
	// AllowedInferenceProviders bounds which inference providers a workspace
	// may end up with. Empty means the built-in pair.
	AllowedInferenceProviders []string
	// RequireInference locks the installation to one class; empty permits both.
	RequireInference joczboxv1alpha1.InferenceClass
	// DefaultProviders are gateway credential providers attached to every
	// sandbox in addition to the workspace's own. They are the platform's
	// credential boundary: a workspace cannot remove one.
	DefaultProviders []string
	// SourceRoot is where seed materialises repositories (default /sandbox/src).
	SourceRoot string
	// WorktreeRoot is the org worktree directory root (default /sandbox/worktrees).
	WorktreeRoot string
	// JobImage is the seed/publish toolchain image (pinned by digest).
	JobImage string
	// PublishProvider enables the stage-3 path: a short-lived sandbox with this
	// provider attached executes the push with a placeholder. Empty keeps the
	// Job as the credential holder.
	PublishProvider string
	// PublishPolicyProfile names the ConfigMap for the publish sandbox. It must
	// omit the L4 forgejo rule that the provider replaces with an L7 rule.
	PublishPolicyProfile string
	// PublishSandboxImage is the image for the publish sandbox; empty uses
	// JobImage.
	PublishSandboxImage string
	// DevcontainerRelayEndpoint is the pre-deployed SSH relay the agent connects
	// to (host:port). Empty disables the devcontainer link.
	DevcontainerRelayEndpoint string
	// DevcontainerRelayTarget is the devcontainer sandbox the relay forwards to.
	// A workspace may link only to this target.
	DevcontainerRelayTarget string
	// SeedRunner overrides the Kubernetes-backed seed runner; nil builds one
	// from Client. Tests set it to drive outcomes deterministically.
	SeedRunner seed.Runner
	// TaskRunner delivers task payloads and collects results. It is nil when
	// writes are disabled, which refuses task workspaces rather than half-runs.
	TaskRunner task.Runner

	// PublishRunner overrides the Kubernetes-backed publish runner; nil builds
	// one from Client. Tests set it to drive outcomes deterministically.
	PublishRunner publish.Runner
	// APIReader reads objects uncached (ImageStreams and the policy profile).
	APIReader client.Reader
	// Routes applies the exposure objects in the gateway namespace. Nil
	// reports RouteNotApplied: a deployment without it cannot publish.
	Routes RouteApplier
	// RouteStatus reads an exposure object's acceptance status. It must be
	// uncached: the object lives in the gateway namespace, outside the
	// manager's installation-scoped cache.
	RouteStatus RouteStatusReader
	// CredentialRef names the Secret holding the platform credential. It is
	// used by startup wiring, not by a reconcile.
	CredentialRef types.NamespacedName

	// platformMu guards the adapters: they may arrive after startup, and the
	// gateway record changes when the gateway is reprovisioned.
	platformMu  sync.RWMutex
	discovery   hypershell.Discovery
	gateway     gateway.Gateway
	writer      gateway.Writer
	record      hypershell.Gateway
	resolvedAt  time.Time
	lastResolve time.Time
	refresh     bool
}

// NewWorkspaceReconciler builds a reconciler in read-only mode with the
// default resync. Callers install the platform adapters with UseAdapters.
func NewWorkspaceReconciler(c client.Client, scheme *runtime.Scheme) *WorkspaceReconciler {
	return &WorkspaceReconciler{
		Client:               c,
		Scheme:               scheme,
		Resync:               defaultResync,
		ResolveInterval:      defaultResolveInterval,
		MinResolveInterval:   defaultMinResolveInterval,
		SourceRoot:           seed.DefaultSrcRoot,
		WorktreeRoot:         seed.DefaultWorktreeRoot,
		PublishPolicyProfile: DefaultPublishPolicyProfile,
	}
}

// UseAdapters installs the platform clients and the record they resolve. Startup
// calls it from a background resolver, so the manager never waits for the
// platform.
func (r *WorkspaceReconciler) UseAdapters(discovery hypershell.Discovery, gw gateway.Gateway, record hypershell.Gateway) {
	r.platformMu.Lock()
	defer r.platformMu.Unlock()
	if discovery != nil {
		r.discovery = discovery
	}
	if gw != nil {
		r.gateway = gw
	}
	r.record = record
	r.resolvedAt = time.Now()
	r.refresh = false
}

// UseWriter installs the write adapter. It is nil unless writes are enabled.
func (r *WorkspaceReconciler) UseWriter(writer gateway.Writer) {
	r.platformMu.Lock()
	defer r.platformMu.Unlock()
	r.writer = writer
}

// adapters returns a consistent snapshot of the gateway client and record.
func (r *WorkspaceReconciler) adapters() (gateway.Gateway, hypershell.Gateway) {
	r.platformMu.RLock()
	defer r.platformMu.RUnlock()
	return r.gateway, r.record
}

// writerAdapter returns the current write adapter, if any.
func (r *WorkspaceReconciler) writerAdapter() gateway.Writer {
	r.platformMu.RLock()
	defer r.platformMu.RUnlock()
	return r.writer
}

// requestRefresh asks the next reconcile to re-resolve the gateway record.
func (r *WorkspaceReconciler) requestRefresh() {
	r.platformMu.Lock()
	defer r.platformMu.Unlock()
	r.refresh = true
}

// shouldRefresh reports whether the record is missing, stale, or was marked
// dirty by a failed read.
func (r *WorkspaceReconciler) shouldRefresh() bool {
	r.platformMu.RLock()
	defer r.platformMu.RUnlock()
	if r.gateway == nil || r.record.Endpoint == "" || r.refresh {
		return true
	}
	interval := r.ResolveInterval
	if interval <= 0 {
		interval = defaultResolveInterval
	}
	return !r.resolvedAt.IsZero() && time.Since(r.resolvedAt) >= interval
}

// refreshGateway re-resolves the gateway record and retargets the client when
// the endpoint moved. It is best effort: a failure leaves the previous record in
// place and is reported by the next read.
func (r *WorkspaceReconciler) refreshGateway(ctx context.Context) error {
	minInterval := r.MinResolveInterval
	if minInterval <= 0 {
		minInterval = defaultMinResolveInterval
	}

	r.platformMu.Lock()
	if !r.lastResolve.IsZero() && time.Since(r.lastResolve) < minInterval {
		r.platformMu.Unlock()
		return nil
	}
	r.lastResolve = time.Now()
	discovery, gw, previous := r.discovery, r.gateway, r.record
	r.platformMu.Unlock()

	if discovery == nil {
		return errNoDiscovery
	}
	name := firstNonEmpty(r.GatewayName, previous.Name)
	if name == "" {
		return errNoGatewayName
	}

	record, err := discovery.FindGateway(ctx, name)
	if err != nil {
		// A rejected platform token must not be replayed: drop it so the next
		// attempt mints a new one.
		if errors.Is(err, hypershell.ErrUnauthenticated) {
			if invalidator, ok := discovery.(interface{ Invalidate() }); ok {
				invalidator.Invalidate()
			}
		}
		return err
	}

	// Dial the derived address, exactly as startup does. Passing the published
	// URL here makes the SDK append its own port ("too many colons").
	if gw != nil && record.Address != "" {
		if retargeter, ok := gw.(gateway.Retargeter); ok {
			if err := retargeter.Retarget(record.Address); err != nil {
				return err
			}
		}
	}
	if writer := r.writerAdapter(); writer != nil && record.Address != "" {
		if retargeter, ok := writer.(gateway.Retargeter); ok {
			if err := retargeter.Retarget(record.Address); err != nil {
				return err
			}
		}
	}

	r.platformMu.Lock()
	r.record = record
	r.resolvedAt = time.Now()
	r.refresh = false
	r.platformMu.Unlock()
	return nil
}

// maybeRefresh re-resolves the gateway record when it is missing, stale, or a
// previous read failed.
func (r *WorkspaceReconciler) maybeRefresh(ctx context.Context) {
	if !r.shouldRefresh() {
		return
	}
	if err := r.refreshGateway(ctx); err != nil {
		logf.FromContext(ctx).V(1).Info("gateway re-discovery failed", "error", err)
	}
}

// resync returns the configured resync interval, defaulting when unset.
func (r *WorkspaceReconciler) resync() time.Duration {
	if r.Resync > 0 {
		return r.Resync
	}
	return defaultResync
}

// RBAC. Reads are namespaced; writes are limited to the status subresource, the
// credential Secrets, the image-pull RoleBindings and the gateway-route Role
// installed separately (config/bootstrap).
// +kubebuilder:rbac:groups=joczbox.kieley.io,resources=workspaces,verbs=get;list;watch;update
// +kubebuilder:rbac:groups=joczbox.kieley.io,resources=workspaces/status,verbs=get;update;patch
// +kubebuilder:rbac:groups="",resources=secrets,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups="",resources=configmaps,verbs=get
// +kubebuilder:rbac:groups=batch,resources=jobs,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups="",resources=pods,verbs=get;list;watch
// +kubebuilder:rbac:groups=rbac.authorization.k8s.io,resources=rolebindings,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=image.openshift.io,resources=imagestreams;imagestreamtags,verbs=get

// Reconcile derives the workspace status from reads. The single status write is
// skipped when the derived status is unchanged, so a steady workspace produces
// no API traffic beyond the reads.
func (r *WorkspaceReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	workspace := &joczboxv1alpha1.Workspace{}
	if err := r.Get(ctx, req.NamespacedName, workspace); err != nil {
		if apierrors.IsNotFound(err) {
			// No finalizer exists in S0: a deleted workspace leaves everything
			// behind, so only the metric series needs clearing.
			clearSandboxReady(req.Namespace, req.Name)
			clearWorkspaceExposed(req.Namespace, req.Name)
			return ctrl.Result{}, nil
		}
		return ctrl.Result{}, err
	}
	if !workspace.DeletionTimestamp.IsZero() {
		start := time.Now()
		before := workspace.Status.DeepCopy()
		result, err := r.reconcileDelete(ctx, workspace)
		if statusErr := r.writeStatus(ctx, workspace, before); statusErr != nil {
			observeReconcile("", time.Since(start).Seconds(), true)
			return ctrl.Result{}, statusErr
		}
		observeReconcile(string(workspace.Status.Phase), time.Since(start).Seconds(), err != nil)
		return result, err
	}

	start := time.Now()
	before := workspace.Status.DeepCopy()
	result, err := r.reconcile(ctx, workspace)
	if statusErr := r.writeStatus(ctx, workspace, before); statusErr != nil {
		observeReconcile("", time.Since(start).Seconds(), true)
		return ctrl.Result{}, statusErr
	}
	observeReconcile(string(workspace.Status.Phase), time.Since(start).Seconds(), err != nil)
	setSandboxReady(workspace.Namespace, workspace.Name,
		ConditionTrue(workspace.Status.Conditions, joczboxv1alpha1.ConditionReady))
	setWorkspaceExposed(workspace.Namespace, workspace.Name,
		ConditionTrue(workspace.Status.Conditions, joczboxv1alpha1.ConditionExposed))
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
		if apierrors.IsNotFound(err) {
			// The resource was released by this reconcile (finalizer removed).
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
	previousGatewayNamespace := workspace.Status.Gateway.Namespace
	previousOpenShellWorkspace := workspace.Status.OpenShellWorkspace
	workspace.Status.SandboxName = ResolveSandboxName(workspace)
	// The scope is configuration, not an observation: it is known before any
	// gateway call, so every path (including the create path that returns early)
	// reports it.
	workspace.Status.OpenShellWorkspace = r.openshellWorkspace()

	if err := r.requireOpenShellWorkspace(ctx); err != nil {
		reason := joczboxv1alpha1.ReasonGatewayUnreachable
		if conditionErr, ok := AsConditionError(err); ok {
			reason = conditionErr.ConditionReason()
		}
		SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionReady,
			metav1.ConditionFalse, reason, err.Error(), generation)
		return ctrl.Result{RequeueAfter: r.resync()}, nil
	}

	if err := r.inferencePolicy().ValidateInference(workspace); err != nil {
		reason := joczboxv1alpha1.ReasonValidationFailed
		if conditionErr, ok := AsConditionError(err); ok {
			reason = conditionErr.ConditionReason()
		}
		SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionValid,
			metav1.ConditionFalse, reason, err.Error(), generation)
		workspace.Status.ObservedGeneration = workspace.Status.BoundGeneration
		logf.FromContext(ctx).Info("workspace inference rejected", "reason", reason, "message", err.Error())
		return ctrl.Result{}, nil
	}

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

	// A new generation must name a readable, valid policy profile. It is read
	// once per generation, not per resync: the profile is a create input, and a
	// running workspace is left untouched by a bad reference.
	if workspace.Generation != workspace.Status.BoundGeneration {
		if err := r.validatePolicyProfile(ctx, workspace); err != nil {
			return r.reportSpecBlocked(ctx, workspace, generation, err), nil
		}
		// The site ConfigMap is a create input for the same reason: a bad one
		// must fail before create, not after the finalizer exists.
		if _, err := r.loadSiteConfig(ctx, workspace); err != nil {
			return r.reportSpecBlocked(ctx, workspace, generation, err), nil
		}
	}

	SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionValid,
		metav1.ConditionTrue, joczboxv1alpha1.ReasonValidationSucceeded, "spec accepted", generation)
	workspace.Status.BoundSpec = SnapshotBoundSpec(workspace.Spec)
	workspace.Status.BoundGeneration = generation
	workspace.Status.ObservedGeneration = generation

	r.maybeRefresh(ctx)
	gw, record := r.adapters()
	if gw == nil {
		return r.reportGatewayFailure(ctx, workspace, generation, record,
			NewTransientError(joczboxv1alpha1.ReasonGatewayUnreachable, "no gateway client is configured")), nil
	}

	status, err := gw.Status(ctx)
	if err != nil {
		return r.reportGatewayFailure(ctx, workspace, generation, record, err), nil
	}

	workspace.Status.Gateway = joczboxv1alpha1.GatewayState{
		Name:      record.Name,
		Namespace: record.Namespace,
		Endpoint:  record.Endpoint,
		Address:   record.Address,
		Version:   firstNonEmpty(status.Version, record.Version),
		Reachable: true,
	}
	SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionGatewayReachable,
		metav1.ConditionTrue, joczboxv1alpha1.ReasonGatewayReady, "gateway responded", generation)

	if result, done := r.cleanupPreviousRoutes(ctx, workspace, previousGatewayNamespace, previousOpenShellWorkspace, record, generation); done {
		return result, nil
	}

	conflicts, err := r.duplicateClaims(ctx, workspace)
	if err != nil {
		return ctrl.Result{}, NewTransientErrorWithCause(joczboxv1alpha1.ReasonReadFailed, err,
			"cannot list workspaces for claim detection")
	}

	sandboxName := workspace.Status.SandboxName
	pinned := strings.TrimSpace(workspace.Spec.Sandbox.Name) != ""
	sandbox, err := gw.GetSandbox(ctx, sandboxName)
	if err != nil {
		if !errors.Is(err, gateway.ErrNotFound) {
			return r.reportGatewayFailure(ctx, workspace, generation, record, err), nil
		}
		// A set pin is adoption-only: a missing sandbox is an error, never a
		// create. An empty pin asks the operator to create the sandbox.
		if pinned {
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
		return r.createSandbox(ctx, workspace, record, generation)
	}

	// A sandbox that exists must be ours before it is used. An unmarked sandbox
	// is adoptable only through an explicit pin; a create never adopts by
	// accident.
	deployedReason := joczboxv1alpha1.ReasonSandboxFound
	switch classifyOwnership(workspace, sandbox) {
	case ownershipForeign:
		message := fmt.Sprintf("sandbox %q exists but is not owned by this workspace; refusing to create or adopt over it", sandboxName)
		return r.reportCollision(workspace, generation, message), nil
	case ownershipUnmarked:
		message := fmt.Sprintf("sandbox %q has no ownership markers; annotate %s=true on the workspace to adopt it",
			sandboxName, joczboxv1alpha1.AnnotationAdoptUnmarked)
		if !pinned || !adoptUnmarked(workspace) {
			return r.reportCollision(workspace, generation, message), nil
		}
		deployedReason = joczboxv1alpha1.ReasonSandboxAdopted
	case ownershipOurs:
		// A sandbox we own must be guarded, including one created before the
		// finalizer existed. This is a no-op once it is present.
		//
		// Only with the write path: a read-only deployment must not write, and
		// a finalizer it cannot honour would wedge deletion. This also keeps
		// FR-012's "every write behind enablement" true for metadata.
		if r.writerAdapter() != nil {
			if err := r.ensureFinalizer(ctx, workspace); err != nil {
				return reportBlocked(workspace, generation, err, r.resync()), nil
			}
		}
	}

	workspace.Status.SandboxID = sandbox.ID

	services, err := gw.ListServices(ctx, sandbox.Name)
	if err != nil {
		return r.reportGatewayFailure(ctx, workspace, generation, record, err), nil
	}

	workspace.Status.PolicyVersion = sandbox.PolicyVersion
	if policy, err := gw.PolicyStatus(ctx, sandbox.Name); err == nil && policy.Version > workspace.Status.PolicyVersion {
		workspace.Status.PolicyVersion = policy.Version
	}

	SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionDeployed,
		metav1.ConditionTrue, deployedReason,
		fmt.Sprintf("sandbox %q observed", sandbox.Name), generation)

	applySandboxReadiness(workspace, generation, sandbox.Phase)

	// The effective class and the providers the sandbox actually carries. The
	// class is what the spec asks for (or local when it asks for nothing); the
	// list is what the gateway reports, which is what a credential or egress
	// problem is diagnosed from.
	providers, err := gw.ListProviders(ctx, sandbox.Name)
	if err != nil {
		// Informational: a stale list is better than a failed reconcile, and the
		// next pass refreshes it.
		logf.FromContext(ctx).Error(err, "list sandbox providers", "sandbox", sandbox.Name)
		providers = nil
	}
	applyInferenceStatus(workspace, generation, providers)

	// The devcontainer SSH link is a separate decision from readiness and
	// exposure. It reports on Linked only and never blocks the rest of the pass.
	r.reconcileLink(ctx, workspace, sandbox, generation)

	// Seeding materialises the declared repositories once the sandbox is ready.
	// It reports on Seeded only; a seed failure never blocks exposure.
	r.reconcileSeed(ctx, workspace, sandbox, record, generation)

	// A task workspace runs one bounded agent invocation, then may publish. It
	// reports on its own conditions and never blocks exposure.
	r.reconcileTask(ctx, workspace, sandbox, generation)

	// Publishing turns the annotation into at most one Job per request. It
	// reports on Published only and never blocks exposure.
	r.reconcilePublish(ctx, workspace, sandbox, record, generation)

	// Credential providers are a prerequisite for a usable sandbox. A failure
	// is reported on Ready and retried; exposure is evaluated regardless so a
	// credential gap never takes a published route away.
	providersResult, providersOK := r.reconcileProviders(ctx, workspace, sandbox, generation)

	// The app service starts at container boot, before the provider placeholder
	// exists. Deliver the placeholder through an exec session before exposing or
	// pairing, so the service that calls the model carries only the gateway
	// handle, never the real credential.
	if ready, result := r.ensureProviderEnvironment(ctx, workspace, sandbox, generation); !ready {
		return result, nil
	}

	// Exposure is a separate decision from readiness: a route can be published
	// before the sandbox is usable, and a route failure must never disturb the
	// sandbox or its status.
	exposureResult := r.reconcileExposure(ctx, workspace, sandbox, record, generation, services)

	if len(conflicts) > 0 {
		SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionReady,
			metav1.ConditionFalse, joczboxv1alpha1.ReasonDuplicateClaim,
			fmt.Sprintf("sandbox %q is also claimed by workspace(s) %s", sandboxName, strings.Join(conflicts, ", ")),
			generation)
		workspace.Status.Phase = joczboxv1alpha1.WorkspacePhaseDegraded
	}

	result := exposureResult
	if !providersOK {
		result = providersResult
	}
	// A running task needs a prompt observation and its deadline honoured even
	// when nothing else changes; take the sooner of the two waits.
	if wait := taskRequeueDelay(workspace); wait > 0 && (result.RequeueAfter == 0 || wait < result.RequeueAfter) {
		result.RequeueAfter = wait
	}
	return result, nil
}

// validatePolicyProfile reads and parses the profile a create would use.
func (r *WorkspaceReconciler) validatePolicyProfile(ctx context.Context, workspace *joczboxv1alpha1.Workspace) error {
	_, err := r.loadPolicyProfile(ctx, workspace)
	return err
}

// reportSpecBlocked records a spec that cannot proceed without touching the
// running workspace: a validation failure waits for a new generation, a
// transient read retries on the resync.
func (r *WorkspaceReconciler) reportSpecBlocked(ctx context.Context, workspace *joczboxv1alpha1.Workspace, generation int64, err error) ctrl.Result {
	reason := joczboxv1alpha1.ReasonValidationFailed
	if conditionErr, ok := AsConditionError(err); ok {
		reason = conditionErr.ConditionReason()
	}
	SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionValid,
		metav1.ConditionFalse, reason, err.Error(), generation)
	workspace.Status.ObservedGeneration = workspace.Status.BoundGeneration
	logf.FromContext(ctx).Info("workspace spec rejected", "reason", reason, "message", err.Error())

	var validation *ValidationError
	if errors.As(err, &validation) {
		return ctrl.Result{}
	}
	return ctrl.Result{RequeueAfter: r.resync()}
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
func (r *WorkspaceReconciler) reportGatewayFailure(ctx context.Context, workspace *joczboxv1alpha1.Workspace, generation int64, record hypershell.Gateway, err error) ctrl.Result {
	if errors.Is(err, gateway.ErrUnauthenticated) || errors.Is(err, gateway.ErrUnavailable) {
		// The endpoint or the credential may have changed under us; ask the next
		// reconcile to re-resolve before it reads again.
		r.requestRefresh()
	}
	state := workspace.Status.Gateway
	if state.Name == "" {
		state = joczboxv1alpha1.GatewayState{
			Name:      record.Name,
			Namespace: record.Namespace,
			Endpoint:  record.Endpoint,
			Address:   record.Address,
			Version:   record.Version,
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
	logf.FromContext(ctx).Info("gateway read failed", "reason", reason, "error", err.Error())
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

// SetupWithManager watches workspaces in this operator's namespace.
//
// The agent-sandbox Sandbox CR is deliberately not watched: it lives in the
// gateway's namespace, which a namespaced Role cannot read. The gateway API is
// the source of truth for sandbox state and the 60s resync bounds staleness, so
// the CR would add permission surface without adding correctness.
func (r *WorkspaceReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&joczboxv1alpha1.Workspace{}, builder.WithPredicates(predicate.Or(
			predicate.GenerationChangedPredicate{},
			predicate.AnnotationChangedPredicate{},
		))).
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

// firstNonZero returns the first non-zero value, or the fallback.
func firstNonZero(values ...int32) int32 {
	for _, v := range values {
		if v != 0 {
			return v
		}
	}
	return 0
}

// exposedServices converts gateway services into reported endpoints, ordered by
// name so repeated reads produce identical status.
// mergeExposedService reports a service the operator just observed, so the
// endpoint appears in the same reconcile that exposed it.
func mergeExposedService(status *joczboxv1alpha1.WorkspaceStatus, service gateway.Service, url string) {
	entry := joczboxv1alpha1.ExposedService{
		Name: service.Name,
		Port: int32(service.TargetPort), //nolint:gosec // a TCP port is validated at the CRD and in ValidateSpec
		URL:  url,
	}
	for i := range status.ExposedServices {
		if status.ExposedServices[i].Name == entry.Name {
			status.ExposedServices[i] = entry
			return
		}
	}
	status.ExposedServices = append(status.ExposedServices, entry)
	sort.Slice(status.ExposedServices, func(i, j int) bool {
		return status.ExposedServices[i].Name < status.ExposedServices[j].Name
	})
}

// removeExposedService drops a service from the reported set after withdrawal.
func removeExposedService(status *joczboxv1alpha1.WorkspaceStatus, name string) {
	kept := status.ExposedServices[:0]
	for _, service := range status.ExposedServices {
		if service.Name != name {
			kept = append(kept, service)
		}
	}
	if len(kept) == 0 {
		status.ExposedServices = nil
		return
	}
	status.ExposedServices = kept
}
