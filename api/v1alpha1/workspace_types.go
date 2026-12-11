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

package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

// Condition types reported by the operator (reference-operator convention:
// Valid / Deployed / Ready, plus gateway reachability).
const (
	ConditionValid            = "Valid"
	ConditionDeployed         = "Deployed"
	ConditionReady            = "Ready"
	ConditionGatewayReachable = "GatewayReachable"
	// ConditionExposed reports whether the declared service exposure exists and
	// its public route is applied.
	ConditionExposed = "Exposed"
	// ConditionSeeded reports whether the declared repositories, layout and
	// context are present at the declared revisions.
	ConditionSeeded = "Seeded"
	// ConditionInference reports the effective inference class and whether it
	// was declared or inferred as the privacy-preserving default.
	ConditionInference = "Inference"
	// ConditionProviderEnv reports whether the app service was started with the
	// provider's credential placeholder. The placeholder is a gateway handle;
	// the real credential never enters the sandbox.
	ConditionProviderEnv = "ProviderEnv"
	// ConditionPublished reports the outcome of the latest publish request.
	ConditionPublished = "Published"
	// ConditionTaskRunning reports an attempt in flight.
	ConditionTaskRunning = "TaskRunning"
	// ConditionTaskSucceeded reports a finished run with a commit.
	ConditionTaskSucceeded = "TaskSucceeded"
	// ConditionTaskFailed reports a terminal failure with a reason.
	ConditionTaskFailed = "TaskFailed"
	// ConditionNoChanges reports a clean run that changed nothing.
	ConditionNoChanges = "NoChanges"
	// ConditionLinked reports whether the agent sandbox has a working SSH link
	// to the declared devcontainer sandbox.
	ConditionLinked = "Linked"
)

// Condition reasons shared by the S0 reconciler.
const (
	ReasonValidationSucceeded    = "ValidationSucceeded"
	ReasonValidationFailed       = "ValidationFailed"
	ReasonSandboxMoveUnconfirmed = "SandboxMoveUnconfirmed"
	ReasonSandboxFound           = "SandboxFound"
	ReasonSandboxNotFound        = "SandboxNotFound"
	ReasonSandboxNotReady        = "SandboxNotReady"
	ReasonSandboxStopped         = "SandboxStopped"
	ReasonSandboxTerminating     = "SandboxTerminating"
	ReasonDuplicateClaim         = "DuplicateClaim"
	ReasonReadFailed             = "ReadFailed"
	ReasonGatewayUnreachable     = "GatewayUnreachable"
	ReasonGatewayUnauthenticated = "GatewayUnauthenticated"
	ReasonGatewayReady           = "GatewayReady"
	// ReasonGatewayScopeMissing means the installation's OpenShell workspace
	// scope does not exist; an admin creates it and admits the operator.
	ReasonGatewayScopeMissing    = "GatewayScopeMissing"
	ReasonReconciled             = "Reconciled"
	ReasonExposureReady          = "ExposureReady"
	ReasonExposureDisabled       = "ExposureDisabled"
	ReasonGatewayExposeFailed    = "GatewayExposeFailed"
	ReasonRouteNotApplied        = "RouteNotApplied"
	ReasonRouteNotConfigured     = "RouteNotConfigured"
	ReasonRoutePending           = "RoutePending"
	ReasonRouteNotAccepted       = "RouteNotAccepted"
	ReasonRouteBackendUnresolved = "RouteBackendUnresolved"
	ReasonBaseDomainMissing      = "BaseDomainMissing"
	ReasonWritesDisabled         = "WritesDisabled"
	ReasonProviderEnvDelivered   = "ProviderEnvDelivered"
	ReasonProviderEnvNotRequired = "ProviderEnvNotRequired"
	ReasonProviderEnvPending     = "ProviderEnvPending"
	ReasonProviderEnvFailed      = "ProviderEnvDeliveryFailed"
	// Task-specific reasons, reported on the task conditions.
	ReasonTaskTimedOut         = "TimedOut"
	ReasonTaskModelUnavailable = "ModelUnavailable"
	ReasonTaskAgentFailed      = "AgentFailed"
	// ReasonTaskMissingChange means the change directory was not in the
	// seeded checkout, so the agent never ran.
	ReasonTaskMissingChange = "MissingChange"
	// ReasonTaskRetryRefused means a retry was asked for after the last
	// attempt; the phase stays terminal.
	ReasonTaskRetryRefused = "RetryRefused"
	// Inference reasons, reported on Valid and on the Inference condition.
	ReasonInferenceForbidden = "InferenceForbidden"
	ReasonInferenceImmutable = "InferenceImmutable"
	ReasonProviderNotAllowed = "ProviderNotAllowed"
	ReasonSandboxNameTooLong = "SandboxNameTooLong"
	// ReasonProviderMissing means the class's provider is not defined in the
	// workspace scope; an admin must run the bootstrap.
	ReasonProviderMissing = "ProviderMissing"
	// ReasonTaskInvalidResult means the supervisor's result document was
	// unreadable or did not match the contract; retrying cannot fix it.
	ReasonTaskInvalidResult  = "InvalidResult"
	ReasonDeleteConfirmation = "DeleteConfirmationRequired"
	ReasonImagePullDenied    = "ImagePullDenied"
	// Create and adoption outcomes.
	ReasonSandboxCreated        = "SandboxCreated"
	ReasonSandboxAdopted        = "SandboxAdopted"
	ReasonSandboxCollision      = "SandboxCollision"
	ReasonSiteConfigMissing     = "SiteConfigMissing"
	ReasonSiteConfigInvalid     = "SiteConfigInvalid"
	ReasonVolumesImmutable      = "VolumesImmutable"
	ReasonCreateFailed          = "CreateFailed"
	ReasonCredentialsIncomplete = "CredentialsIncomplete"
	// ReasonProviderAttachFailed reports a credential provider the sandbox
	// could not be given; the workspace stays unusable until it is attached.
	ReasonProviderAttachFailed = "ProviderAttachFailed"
	// Seed outcomes.
	ReasonSeeded         = "Seeded"
	ReasonSeedInProgress = "SeedInProgress"
	ReasonSeedPartial    = "SeedPartial"
	ReasonSeedFailed     = "SeedFailed"
	ReasonSeedSkipped    = "SeedSkipped"
	// Publish outcomes.
	ReasonPublished         = "Published"
	ReasonPublishInProgress = "PublishInProgress"
	ReasonPublishRefused    = "PublishRefused"
	ReasonPublishFailed     = "PublishFailed"
	ReasonPublishSkipped    = "PublishSkipped"
	// ReasonDeleteFailed covers a cleanup step that is not a gateway outage.
	ReasonDeleteFailed = "DeleteFailed"
	// Devcontainer link outcomes, reported on the Linked condition.
	ReasonLinked                 = "Linked"
	ReasonLinkTargetMissing      = "LinkTargetMissing"
	ReasonLinkTargetNotReady     = "LinkTargetNotReady"
	ReasonLinkAgentNotReady      = "LinkAgentNotReady"
	ReasonLinkRelayNotConfigured = "LinkRelayNotConfigured"
	ReasonLinkTargetMismatch     = "LinkTargetMismatch"
	ReasonLinkFailed             = "LinkFailed"
)

// Annotations that drive reconcile behaviour. They are triggers and gates, not
// state: the operator never writes them.
const (
	// AnnotationReconcile forces a reconcile when its value changes.
	AnnotationReconcile = "joczbox.kieley.io/reconcile"
	// AnnotationConfirmMove must name the new sandbox before a live workspace
	// may change its sandbox pin.
	AnnotationConfirmMove = "joczbox.kieley.io/confirm-move"
	// AnnotationConfirmDelete must name the workspace before the operator
	// deletes its sandbox. Deleting a sandbox garbage-collects its storage.
	AnnotationConfirmDelete = "joczbox.kieley.io/confirm-delete"
	// AnnotationRequestPairing asks for a fresh one-time pairing link. Any new
	// value triggers a mint; links are single-use and expire in five minutes.
	AnnotationRequestPairing = "joczbox.kieley.io/pair"
	// AnnotationAdoptUnmarked must be "true" before a pinned sandbox with no
	// ownership markers may be adopted. Absent means false: an unmarked sandbox
	// is a collision unless the workspace explicitly opts in.
	AnnotationAdoptUnmarked = "joczbox.kieley.io/adopt-unmarked"
	// AnnotationPublish requests publication of one repository branch. The
	// value is `<repo>:<branch>`; a new value is a new request and is recorded
	// verbatim in status.
	AnnotationPublish = "joczbox.kieley.io/publish"
	// AnnotationPublishRetry re-runs a terminal publish request for the same
	// branch. Any new value is a new attempt; it is recorded in status so a
	// reconcile never restarts the same attempt twice.
	AnnotationPublishRetry = "joczbox.kieley.io/publish-retry"
	// AnnotationTaskRetry re-runs a terminal task in place: the checkout is
	// reset, the attempt increments, and the agent runs again. Any new value is
	// a new attempt and is recorded in status so a reconcile never restarts the
	// same attempt twice. Refused once the attempt cap is reached.
	AnnotationTaskRetry = "joczbox.kieley.io/task-retry"
)

// SandboxRef pins an existing sandbox by name (adoption). When set, a missing
// sandbox is an error and the operator never creates a differently named one.
type SandboxRef struct {
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	// +optional
	Name string `json:"name,omitempty"`
}

// DevcontainerSpec names the OpenShell devcontainer sandbox this workspace links
// to over SSH. The sandbox lives in the same gateway workspace scope as the
// agent; the operator never creates it.
type DevcontainerSpec struct {
	// Name is the devcontainer sandbox name (for example jumpstarter-dev).
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	// +kubebuilder:validation:MaxLength=19
	// +optional
	Name string `json:"name,omitempty"`
}

// ImageSpec carries the image intent. A digest wins over a stream; a stream is
// resolved from the project's ImageStream; otherwise the configured default is
// used.
type ImageSpec struct {
	// +optional
	Stream string `json:"stream,omitempty"`
	// +optional
	Digest string `json:"digest,omitempty"`
}

// ExposureMode selects whether the workspace publishes a service.
// +kubebuilder:validation:Enum=service;none
type ExposureMode string

const (
	ExposureModeService ExposureMode = "service"
	ExposureModeNone    ExposureMode = "none"
)

// ExposureService is one loopback HTTP surface a workspace publishes.
type ExposureService struct {
	// Name is the gateway service name and the host-label component.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=21
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	Name string `json:"name"`

	// Port is the loopback port the service listens on.
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=65535
	Port int32 `json:"port"`

	// Origin is the Origin header sent to the service. Empty uses
	// http://127.0.0.1:<port>.
	// +optional
	Origin string `json:"origin,omitempty"`

	// AuthorizationMode is passed to the gateway expose call.
	// +kubebuilder:validation:Enum=strip;bearer
	// +kubebuilder:default=strip
	// +optional
	AuthorizationMode string `json:"authorizationMode,omitempty"`

	// Streaming keeps the SSE/WebSocket timeouts. Default true.
	// +optional
	Streaming *bool `json:"streaming,omitempty"`
}

// Exposure describes the published service intent.
type Exposure struct {
	// +kubebuilder:default=service
	// +optional
	Mode ExposureMode `json:"mode,omitempty"`
	// Port is the default service's port when Services is empty.
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=65535
	// +kubebuilder:default=15000
	// +optional
	Port int32 `json:"port,omitempty"`

	// BaseDomain is the public service domain, e.g. gw.example.com. Empty
	// falls back to --gateway-base-domain.
	// +optional
	BaseDomain string `json:"baseDomain,omitempty"`

	// ServiceName is the default service's name when Services is empty;
	// default svc.
	// +optional
	ServiceName string `json:"serviceName,omitempty"`

	// Services are the loopback HTTP surfaces to publish. Empty means one
	// service from Port/ServiceName. When set, Port/ServiceName are ignored.
	// +optional
	// +kubebuilder:validation:MaxItems=8
	Services []ExposureService `json:"services,omitempty"`
}

// SecretNames references credentials by name. Values are never part of the
// resource.
type SecretNames struct {
	// +optional
	Runtime string `json:"runtime,omitempty"`
	// +optional
	GitHub string `json:"github,omitempty"`
	// Forgejo names the Secret holding FORGEJO_TOKEN for the in-cluster forge.
	// +optional
	Forgejo string `json:"forgejo,omitempty"`
}

// WorkspaceMode selects the purpose of a workspace and the behaviour bundle
// that comes with it. Only "interactive" is implemented.
// +kubebuilder:validation:Enum=interactive;task
type WorkspaceMode string

const (
	// WorkspaceModeInteractive is a long-lived workspace for ideation,
	// research, discussion and specification work.
	WorkspaceModeInteractive WorkspaceMode = "interactive"
	// WorkspaceModeTask is reserved for a task-driven workspace; rejected
	// until implemented.
	WorkspaceModeTask WorkspaceMode = "task"
)

// SeedRepo is one repository to materialise in the workspace.
type SeedRepo struct {
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	Name string `json:"name"`
	// Revision is a branch, tag or commit. Empty means the repository's default
	// branch.
	// +optional
	// +kubebuilder:validation:MaxLength=128
	Revision string `json:"revision,omitempty"`
}

// SeedContext describes the task context staged for the agent.
type SeedContext struct {
	// Ref names the work item the task is about, e.g. "issue:42".
	// +optional
	// +kubebuilder:validation:MaxLength=256
	Ref string `json:"ref,omitempty"`
	// Paths are repository-relative files or directories to stage.
	// +optional
	// +kubebuilder:validation:MaxItems=50
	// +kubebuilder:validation:items:MaxLength=256
	Paths []string `json:"paths,omitempty"`
}

// SeedSpec declares the repositories and context materialised into a workspace.
type SeedSpec struct {
	// +optional
	// +kubebuilder:validation:MaxItems=10
	Repos []SeedRepo `json:"repos,omitempty"`
	// +optional
	Context SeedContext `json:"context,omitempty"`

	// ForgeURL is the base URL repositories are cloned from, e.g.
	// https://forgejo.example.com/forgejo. It is independent of the
	// /sandbox/src/<host>/<org> layout, so the same workspace shape works for
	// Forgejo and GitHub. Empty derives https://github.com from spec.org.
	// +optional
	// +kubebuilder:validation:MaxLength=256
	// +kubebuilder:validation:Pattern=`^https://[^/]+(/[^/]+)*$`
	ForgeURL string `json:"forgeURL,omitempty"`

	// Owner overrides the repository owner in the clone URL. Empty uses the
	// last path segment of spec.org (for github.com/joczbox that is joczbox).
	// +optional
	// +kubebuilder:validation:MaxLength=128
	// +kubebuilder:validation:Pattern=`^[A-Za-z0-9._-]+$`
	Owner string `json:"owner,omitempty"`
}

// TaskSpec declares the work a task workspace performs. It is only valid with
// mode: task, and carries no redundant source of truth: the branch and the spec
// path derive from the change name, and the publication base is whatever the
// seed observed.
type TaskSpec struct {
	// Repo names a repository declared in spec.seed.repos.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	// +optional
	Repo string `json:"repo,omitempty"`

	// Change is the OpenSpec change name; the branch is opsx/<change>.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	// +kubebuilder:validation:Pattern=`^[a-z0-9]+(-[a-z0-9]+)*$`
	// +optional
	Change string `json:"change,omitempty"`

	// TimeoutSeconds bounds the agent run. No CRD default: a default would
	// materialise an otherwise-empty task block and make an interactive
	// workspace look like it carries task fields. The operator applies 1800 at
	// run time.
	// +kubebuilder:validation:Minimum=60
	// +kubebuilder:validation:Maximum=7200
	// +optional
	TimeoutSeconds int32 `json:"timeoutSeconds,omitempty"`
}

// InferenceClass selects the provider and the model a sandbox may use. Only two
// inference providers are supported: local-llm and remote-rh-enmaas.
// +kubebuilder:validation:Enum=local;remote
type InferenceClass string

const (
	// InferenceLocal keeps every request on the installation's lab host.
	InferenceLocal InferenceClass = "local"
	// InferenceRemote reaches the hosted inference provider.
	InferenceRemote InferenceClass = "remote"
)

// WorkspaceSpec is the declared organization workspace.
type WorkspaceSpec struct {
	// Mode selects the workspace purpose and the behaviour that comes with it.
	// +optional
	// +kubebuilder:validation:Enum=interactive;task
	// +kubebuilder:default=interactive
	Mode WorkspaceMode `json:"mode,omitempty"`

	// Seed declares the repositories and task context materialised into the
	// workspace.
	// +optional
	Seed SeedSpec `json:"seed,omitempty"`

	// Task is reserved for mode: task.
	// +optional
	Task TaskSpec `json:"task,omitempty"`

	// Inference declares which provider and model this workspace may use.
	// Absent means local: the privacy-preserving default, reported as the
	// effective class in status. Immutable while a sandbox exists.
	// +optional
	// +kubebuilder:validation:Enum=local;remote
	Inference InferenceClass `json:"inference,omitempty"`

	// Org is the full organization path, e.g. github.com/joczbox. Its last
	// segment SHOULD equal metadata.name.
	// +kubebuilder:validation:MinLength=1
	Org string `json:"org"`

	// Sandbox pins an existing sandbox (adoption).
	// +optional
	Sandbox SandboxRef `json:"sandbox,omitempty"`

	// Devcontainer names the devcontainer sandbox this workspace links to over
	// SSH. Empty means no link. The operator does not create the devcontainer.
	// +optional
	Devcontainer DevcontainerSpec `json:"devcontainer,omitempty"`

	// +optional
	Image ImageSpec `json:"image,omitempty"`

	// Size is the requested workspace size. Reported only in S0.
	// +optional
	Size string `json:"size,omitempty"`

	// +optional
	Exposure Exposure `json:"exposure,omitempty"`

	// PolicyProfile names the ConfigMap holding the sandbox policy profile.
	// Empty falls back to joczbox-sandbox-policy.
	// +optional
	PolicyProfile string `json:"policyProfile,omitempty"`

	// SiteConfigMap names the ConfigMap holding the installation's site
	// configuration (endpoint and model selection for the hosted LLM, the lab
	// LLM and the embedding service). Empty falls back to joczbox-site.
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	// +optional
	SiteConfigMap string `json:"siteConfigMap,omitempty"`

	// Volumes names external persistent volume claims to attach to the sandbox
	// at create time. Empty means no extra attachments. The claims must exist
	// in the sandbox namespace and be admitted by the installation's resource
	// admission policy (approval labels). Mount paths under /sandbox are not
	// allowed: the gateway owns the managed workspace volume there.
	// +optional
	// +kubebuilder:validation:MaxItems=8
	Volumes []WorkspaceVolume `json:"volumes,omitempty"`

	// Providers names gateway credential providers attached to the sandbox.
	// A provider supplies opaque placeholder environment variables and its own
	// egress policy, so the sandbox process never receives the real credential.
	// The deployment's --provider set is always attached as well; a workspace
	// can add a provider but cannot remove a platform-required one.
	// +optional
	// +kubebuilder:validation:MaxItems=16
	// +kubebuilder:validation:items:MaxLength=63
	// +kubebuilder:validation:items:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	Providers []string `json:"providers,omitempty"`

	// +optional
	EgressPolicyRefs []string `json:"egressPolicyRefs,omitempty"`

	// +optional
	Secrets SecretNames `json:"secrets,omitempty"`
}

// WorkspaceVolume is one external PersistentVolumeClaim attached to the
// sandbox's agent container. Admission happens at sandbox create: the claim
// must exist in the sandbox namespace and carry the installation's approval
// labels. The attachment is fixed at create and cannot be added to a running
// sandbox.
type WorkspaceVolume struct {
	// Name is the Kubernetes volume name. It must not collide with the
	// driver's reserved volume names and must be unique per workspace.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	Name string `json:"name"`
	// ClaimName names the PersistentVolumeClaim in the sandbox namespace.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$`
	ClaimName string `json:"claimName"`
	// MountPath is the absolute path inside the sandbox where the claim
	// appears. It must not be at or under /sandbox, which is reserved for
	// the managed workspace volume.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=4096
	// +kubebuilder:validation:Pattern=`^/[a-zA-Z0-9._/-]+$`
	MountPath string `json:"mountPath"`
	// ReadOnly mounts the claim read-only. Defaults to false — the shared
	// project tree needs write access. Set true for pure-input attachments.
	// +optional
	ReadOnly bool `json:"readOnly,omitempty"`
}

// GatewayState is the observed platform gateway record.
type GatewayState struct {
	// +optional
	Name string `json:"name,omitempty"`
	// +optional
	Namespace string `json:"namespace,omitempty"`
	// Endpoint is the address the platform publishes (e.g. grpcs://host:443).
	// +optional
	Endpoint string `json:"endpoint,omitempty"`
	// Address is the host:port the operator dials.
	// +optional
	Address string `json:"address,omitempty"`
	// +optional
	Version string `json:"version,omitempty"`
	// +optional
	Reachable bool `json:"reachable,omitempty"`
}

// ExposedService is one published service endpoint.
type ExposedService struct {
	Name string `json:"name"`
	Port int32  `json:"port"`
	// +optional
	URL string `json:"url,omitempty"`
}

// WorkspacePhase is the derived operational phase.
// +kubebuilder:validation:Enum=Pending;Ready;Degraded;Stopped
type WorkspacePhase string

const (
	WorkspacePhasePending  WorkspacePhase = "Pending"
	WorkspacePhaseReady    WorkspacePhase = "Ready"
	WorkspacePhaseDegraded WorkspacePhase = "Degraded"
	WorkspacePhaseStopped  WorkspacePhase = "Stopped"
)

// SeedRepoStatus is the observed state of one seeded repository.
type SeedRepoStatus struct {
	Name string `json:"name"`
	// RequestedRevision is the revision the spec asked for.
	// +optional
	RequestedRevision string `json:"requestedRevision,omitempty"`
	// Revision is the commit actually materialised.
	// +optional
	Revision string `json:"revision,omitempty"`
	// DefaultBranch is the repository default observed at seed time; it is the
	// default publish base.
	// +optional
	DefaultBranch string `json:"defaultBranch,omitempty"`
	// Result is Seeded, Skipped or Failed.
	// +optional
	Result string `json:"result,omitempty"`
	// +optional
	Message string `json:"message,omitempty"`
}

// SeedStatus is the observed state of the declared seed.
type SeedStatus struct {
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`
	// LayoutHash is the hash of the generated AGENTS.md/opencode.json/layout.
	// +optional
	LayoutHash string `json:"layoutHash,omitempty"`
	// +optional
	Repos []SeedRepoStatus `json:"repos,omitempty"`
	// +optional
	FinishedAt *metav1.Time `json:"finishedAt,omitempty"`
}

// PublishStatus is the observed state of the latest publish request.
type PublishStatus struct {
	// Request is the annotation value handled last; it is the single-flight key.
	// +optional
	Request string `json:"request,omitempty"`
	// Retry is the retry token that produced this record; empty is the first
	// attempt.
	// +optional
	Retry string `json:"retry,omitempty"`
	// +optional
	Repo string `json:"repo,omitempty"`
	// +optional
	Branch string `json:"branch,omitempty"`
	// Base is the default branch observed at seed time.
	// +optional
	Base string `json:"base,omitempty"`
	// Phase is Pending, Running, Succeeded, Refused or Failed.
	// +optional
	Phase string `json:"phase,omitempty"`
	// +optional
	JobName string `json:"jobName,omitempty"`
	// SandboxName is the short-lived provider sandbox used for the push step.
	// +optional
	SandboxName string `json:"sandboxName,omitempty"`
	// +optional
	PRURL string `json:"prURL,omitempty"`
	// +optional
	StartedAt *metav1.Time `json:"startedAt,omitempty"`
	// +optional
	FinishedAt *metav1.Time `json:"finishedAt,omitempty"`
	// +optional
	Message string `json:"message,omitempty"`
}

// TaskPhase is the derived phase of a task workspace.
// +kubebuilder:validation:Enum=Pending;Running;Succeeded;NoChanges;Failed;TimedOut
type TaskPhase string

const (
	// TaskPhasePending waits for the seed to finish.
	TaskPhasePending TaskPhase = "Pending"
	// TaskPhaseRunning is an attempt in flight.
	TaskPhaseRunning TaskPhase = "Running"
	// TaskPhaseSucceeded produced a commit and may publish.
	TaskPhaseSucceeded TaskPhase = "Succeeded"
	// TaskPhaseNoChanges finished cleanly without touching a file.
	TaskPhaseNoChanges TaskPhase = "NoChanges"
	// TaskPhaseFailed ended in a classified failure.
	TaskPhaseFailed TaskPhase = "Failed"
	// TaskPhaseTimedOut exceeded its budget.
	TaskPhaseTimedOut TaskPhase = "TimedOut"
)

// TaskStatus is the observed state of the current task attempt. The
// pull-request address stays in status.publish; it is never duplicated here.
type TaskStatus struct {
	// +optional
	Phase TaskPhase `json:"phase,omitempty"`
	// Reason is the condition reason for the current phase.
	// +optional
	Reason string `json:"reason,omitempty"`
	// Attempt is 1-based and increments only when a retry is accepted.
	// +optional
	Attempt int32 `json:"attempt,omitempty"`
	// +optional
	StartedAt *metav1.Time `json:"startedAt,omitempty"`
	// +optional
	FinishedAt *metav1.Time `json:"finishedAt,omitempty"`
	// Commit is the commit created on the change branch.
	// +optional
	Commit string `json:"commit,omitempty"`
	// PayloadHash is the hash of the payload actually written.
	// +optional
	PayloadHash string `json:"payloadHash,omitempty"`
	// RetryToken is the task-retry value that started the current attempt.
	// The operator reads the annotation but never writes it, so the token it
	// acted on is recorded here instead: a reconcile with the same token is a
	// no-op.
	// +optional
	// +kubebuilder:validation:MaxLength=128
	RetryToken string `json:"retryToken,omitempty"`
	// Message is a redacted, bounded explanation.
	// +optional
	// +kubebuilder:validation:MaxLength=512
	Message string `json:"message,omitempty"`
}

// WorkspaceStatus is the observed state. It is derived only from reads.
// LinkStatus is the observed devcontainer SSH link.
type LinkStatus struct {
	// TargetSandbox is the devcontainer sandbox name.
	// +optional
	TargetSandbox string `json:"targetSandbox,omitempty"`
	// RelayEndpoint is the host:port the agent connects to.
	// +optional
	RelayEndpoint string `json:"relayEndpoint,omitempty"`
	// HostKeyFingerprint is the pinned target host key in OpenSSH SHA256 form.
	// It is public data (a fingerprint, not a key).
	// +optional
	HostKeyFingerprint string `json:"hostKeyFingerprint,omitempty"`
}

// SiteConfigStatus is the observed site configuration a sandbox was created
// with. Informational only; no reconcile decision depends on it.
// Kubernetes does not set metadata.generation on ConfigMaps, so the change
// marker is resourceVersion.
type SiteConfigStatus struct {
	// Name is the ConfigMap that was applied at create.
	// +optional
	Name string `json:"name,omitempty"`
	// ResourceVersion is the ConfigMap's metadata.resourceVersion observed at
	// create. It is the only change marker the API server maintains for
	// ConfigMaps.
	// +optional
	ResourceVersion string `json:"resourceVersion,omitempty"`
}

type WorkspaceStatus struct {
	// +optional
	Phase WorkspacePhase `json:"phase,omitempty"`

	// SandboxName is the observed sandbox instance (pinned name or CR name).
	// +optional
	SandboxName string `json:"sandboxName,omitempty"`

	// SandboxID is the gateway identity of the observed sandbox.
	// +optional
	SandboxID string `json:"sandboxID,omitempty"`

	// ProviderEnvDeliveredFor is the sandbox identity and provider set for
	// which the app service was started with the provider environment.
	// +optional
	ProviderEnvDeliveredFor string `json:"providerEnvDeliveredFor,omitempty"`

	// +optional
	Gateway GatewayState `json:"gateway,omitempty"`

	// +optional
	ExposedServices []ExposedService `json:"exposedServices,omitempty"`

	// +optional
	PolicyVersion uint32 `json:"policyVersion,omitempty"`

	// Inference is the effective class the sandbox carries: the declared one, or
	// local when the workspace declares none.
	// +optional
	Inference string `json:"inference,omitempty"`

	// OpenShellWorkspace is the gateway scope this workspace lives in. Together
	// with status.gateway.name it names the full location.
	// +optional
	OpenShellWorkspace string `json:"openshellWorkspace,omitempty"`

	// Providers lists the providers the sandbox actually carries, sorted.
	// +optional
	Providers []string `json:"providers,omitempty"`

	// ImageDigest is the image reference resolved and used at create. It is
	// empty for an adopted sandbox, whose image the operator did not choose.
	// +optional
	ImageDigest string `json:"imageDigest,omitempty"`

	// Link is the observed devcontainer SSH link. Nil when the workspace
	// declares no devcontainer.
	// +optional
	Link *LinkStatus `json:"link,omitempty"`

	// SiteConfig is the observed site configuration applied at create.
	// +optional
	SiteConfig *SiteConfigStatus `json:"siteConfig,omitempty"`

	// Seed is the observed state of the declared repositories and layout.
	// +optional
	Seed *SeedStatus `json:"seed,omitempty"`

	// Publish is the observed state of the latest publish request.
	// +optional
	Publish *PublishStatus `json:"publish,omitempty"`

	// Task is the observed state of the current task attempt (mode: task).
	// +optional
	Task *TaskStatus `json:"task,omitempty"`

	// BoundSpec is the last validated spec (firewall): downstream changes never
	// disturb a running sandbox because of an invalid new spec.
	// +optional
	BoundSpec *WorkspaceSpec `json:"boundSpec,omitempty"`

	// BoundGeneration is the generation of BoundSpec.
	// +optional
	BoundGeneration int64 `json:"boundGeneration,omitempty"`

	// ObservedGeneration is the generation reflected by Phase.
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:path=workspaces,shortName=jbws,scope=Namespaced
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type=='Ready')].status",description="The state of the workspace"
// +kubebuilder:printcolumn:name="Phase",type="string",JSONPath=".status.phase",description="The derived workspace phase"
// +kubebuilder:printcolumn:name="Sandbox",type="string",JSONPath=".status.sandboxName",description="The observed sandbox instance"
// +kubebuilder:printcolumn:name="Seeded",type="string",JSONPath=".status.conditions[?(@.type=='Seeded')].reason",description="Seed state"
// +kubebuilder:printcolumn:name="Published",type="string",JSONPath=".status.conditions[?(@.type=='Published')].reason",description="Publish state"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp",description="The age of the resource"

// Workspace is the Schema for the workspaces API.
type Workspace struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   WorkspaceSpec   `json:"spec,omitempty"`
	Status WorkspaceStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// WorkspaceList contains a list of Workspace.
type WorkspaceList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Workspace `json:"items"`
}

func init() {
	SchemeBuilder.Register(func(s *runtime.Scheme) error {
		s.AddKnownTypes(SchemeGroupVersion, &Workspace{}, &WorkspaceList{})
		return nil
	})
}
