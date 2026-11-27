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
	ReasonReconciled             = "Reconciled"
	ReasonExposureReady          = "ExposureReady"
	ReasonExposureDisabled       = "ExposureDisabled"
	ReasonGatewayExposeFailed    = "GatewayExposeFailed"
	ReasonRouteNotApplied        = "RouteNotApplied"
	ReasonBaseDomainMissing      = "BaseDomainMissing"
	ReasonWritesDisabled         = "WritesDisabled"
	ReasonDeleteConfirmation     = "DeleteConfirmationRequired"
	ReasonImagePullDenied        = "ImagePullDenied"
	// Create and adoption outcomes.
	ReasonSandboxCreated        = "SandboxCreated"
	ReasonSandboxAdopted        = "SandboxAdopted"
	ReasonSandboxCollision      = "SandboxCollision"
	ReasonCreateFailed          = "CreateFailed"
	ReasonCredentialsIncomplete = "CredentialsIncomplete"
	// ReasonProviderAttachFailed reports a credential provider the sandbox
	// could not be given; the workspace stays unusable until it is attached.
	ReasonProviderAttachFailed = "ProviderAttachFailed"
	// ReasonDeleteFailed covers a cleanup step that is not a gateway outage.
	ReasonDeleteFailed = "DeleteFailed"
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
)

// SandboxRef pins an existing sandbox by name (adoption). When set, a missing
// sandbox is an error and the operator never creates a differently named one.
type SandboxRef struct {
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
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

// Exposure describes the published service intent.
type Exposure struct {
	// +kubebuilder:default=service
	// +optional
	Mode ExposureMode `json:"mode,omitempty"`
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=65535
	// +kubebuilder:default=15000
	// +optional
	Port int32 `json:"port,omitempty"`

	// BaseDomain is the public service domain, e.g. gw.example.com. Empty
	// falls back to --gateway-base-domain.
	// +optional
	BaseDomain string `json:"baseDomain,omitempty"`

	// ServiceName is the gateway service name; default svc.
	// +optional
	ServiceName string `json:"serviceName,omitempty"`
}

// SecretNames references credentials by name. Values are never part of the
// resource.
type SecretNames struct {
	// +optional
	Runtime string `json:"runtime,omitempty"`
	// +optional
	GitHub string `json:"github,omitempty"`
}

// WorkspaceSpec is the declared organization workspace.
type WorkspaceSpec struct {
	// Org is the full organization path, e.g. github.com/joczbox. Its last
	// segment SHOULD equal metadata.name.
	// +kubebuilder:validation:MinLength=1
	Org string `json:"org"`

	// Sandbox pins an existing sandbox (adoption).
	// +optional
	Sandbox SandboxRef `json:"sandbox,omitempty"`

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

// WorkspaceStatus is the observed state. It is derived only from reads.
type WorkspaceStatus struct {
	// +optional
	Phase WorkspacePhase `json:"phase,omitempty"`

	// SandboxName is the observed sandbox instance (pinned name or CR name).
	// +optional
	SandboxName string `json:"sandboxName,omitempty"`

	// +optional
	Gateway GatewayState `json:"gateway,omitempty"`

	// +optional
	ExposedServices []ExposedService `json:"exposedServices,omitempty"`

	// +optional
	PolicyVersion uint32 `json:"policyVersion,omitempty"`

	// ImageDigest is the image reference resolved and used at create. It is
	// empty for an adopted sandbox, whose image the operator did not choose.
	// +optional
	ImageDigest string `json:"imageDigest,omitempty"`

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
