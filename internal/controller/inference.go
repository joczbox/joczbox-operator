package controller

import (
	"context"
	"fmt"
	"sort"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/joczbox/joczbox-operator/internal/gateway"

	joczboxv1alpha1 "github.com/joczbox/joczbox-operator/api/v1alpha1"
)

// The only two inference providers this operator supports. A provider name is
// part of the installation's contract: it is what the allowlist names, what the
// workspace spec implies, and what the gateway must have been given.
const (
	ProviderLocalLLM     = "local-llm"
	ProviderRemoteEnmaas = "remote-rh-enmaas"

	// DefaultAllowedInferenceProviders is the allowlist used when the flag is
	// unset.
	DefaultAllowedInferenceProviders = ProviderLocalLLM + "," + ProviderRemoteEnmaas
)

// InferencePolicy is the installation's view of the inference classes: which
// providers are permitted and whether one class is mandatory.
type InferencePolicy struct {
	Allowed  []string
	Required joczboxv1alpha1.InferenceClass
}

// Effective returns the class a workspace actually runs on. An absent class is
// local: the privacy-preserving default, because local inference cannot leak
// work off the installation's lab host (R10).
func Effective(ws *joczboxv1alpha1.Workspace) joczboxv1alpha1.InferenceClass {
	if ws.Spec.Inference == joczboxv1alpha1.InferenceRemote {
		return joczboxv1alpha1.InferenceRemote
	}
	return joczboxv1alpha1.InferenceLocal
}

// Declared reports whether the workspace states its class rather than relying on
// the default.
func Declared(ws *joczboxv1alpha1.Workspace) bool {
	return ws.Spec.Inference == joczboxv1alpha1.InferenceLocal ||
		ws.Spec.Inference == joczboxv1alpha1.InferenceRemote
}

// ProviderFor maps a class to the provider that serves it.
func ProviderFor(class joczboxv1alpha1.InferenceClass) string {
	if class == joczboxv1alpha1.InferenceRemote {
		return ProviderRemoteEnmaas
	}
	return ProviderLocalLLM
}

// IsInferenceProvider reports whether a name is one of the two inference
// providers, so it can be kept out of the plain provider list.
func IsInferenceProvider(name string) bool {
	return name == ProviderLocalLLM || name == ProviderRemoteEnmaas
}

// ModelClass is the value the image receives: it selects the provider block and
// therefore the model.
func ModelClass(class joczboxv1alpha1.InferenceClass) string {
	if class == joczboxv1alpha1.InferenceRemote {
		return "remote"
	}
	return "local"
}

// ValidateInference enforces the class rules that the CRD cannot express:
// the installation's lock, the allowlist, the reserved provider names, and the
// immutability of a class once a sandbox exists.
//
// It is called on the reconcile path, with the previous status available, so a
// change that would re-point a live sandbox is refused rather than applied.
func (p InferencePolicy) ValidateInference(ws *joczboxv1alpha1.Workspace) error {
	class := Effective(ws)

	if p.Required != "" && class != p.Required {
		return NewValidationError(joczboxv1alpha1.ReasonInferenceForbidden,
			"this installation requires inference %q; the workspace runs on %q (declare spec.inference or use a workspace it permits)",
			p.Required, class)
	}

	provider := ProviderFor(class)
	if len(p.Allowed) > 0 && !contains(p.Allowed, provider) {
		return NewValidationError(joczboxv1alpha1.ReasonProviderNotAllowed,
			"inference %q needs the %q provider, which this installation does not permit (%s)",
			class, provider, strings.Join(p.Allowed, ","))
	}

	// The class owns the inference provider. Naming one in spec.providers would
	// attach both, which is exactly the leak the class prevents.
	for _, name := range ws.Spec.Providers {
		if IsInferenceProvider(name) {
			return NewValidationError(joczboxv1alpha1.ReasonProviderNotAllowed,
				"spec.providers may not name %q; inference providers are selected by spec.inference (%q here)",
				name, class)
		}
	}

	if previous := boundInference(ws); previous != "" && previous != class {
		return NewValidationError(joczboxv1alpha1.ReasonInferenceImmutable,
			"spec.inference moves the workspace from %q to %q; provider attachment is fixed at create, so delete and recreate the sandbox to change class",
			previous, class)
	}

	return nil
}

// boundInference is the class the running sandbox was bound with, or empty when
// no sandbox is bound yet. Effective() is applied so an unclassified bound spec
// compares equal to an explicit local one.
func boundInference(ws *joczboxv1alpha1.Workspace) joczboxv1alpha1.InferenceClass {
	if ws.Status.BoundSpec == nil {
		return ""
	}
	bound := &joczboxv1alpha1.Workspace{Spec: *ws.Status.BoundSpec}
	if !Declared(bound) && ws.Status.Inference == "" {
		return ""
	}
	return Effective(bound)
}

// contains reports whether the list holds the value (case-sensitive; provider
// names are DNS labels).
func contains(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}

// openshellWorkspace is the gateway scope this installation owns, defaulted so
// an installation that declares none behaves exactly as before.
func (r *WorkspaceReconciler) openshellWorkspace() string {
	if scope := strings.TrimSpace(r.OpenShellWorkspace); scope != "" {
		return scope
	}
	return gateway.DefaultWorkspace
}

// requireOpenShellWorkspace checks that the scope exists before any work. A
// missing scope is an installation problem: the operator cannot create one (that
// needs the admin role), so it names it and waits.
func (r *WorkspaceReconciler) requireOpenShellWorkspace(ctx context.Context) error {
	gw, _ := r.adapters()
	if gw == nil {
		return nil
	}
	scope := r.openshellWorkspace()
	exists, err := gw.OpenShellWorkspaceExists(ctx, scope)
	if err != nil {
		return NewTransientErrorWithCause(joczboxv1alpha1.ReasonGatewayUnreachable, err,
			"read OpenShell workspace scope %q", scope)
	}
	if !exists {
		return NewTransientError(joczboxv1alpha1.ReasonGatewayScopeMissing,
			"OpenShell workspace scope %q does not exist; an admin must create it and add the operator as a member",
			scope)
	}
	return nil
}

// requireInferenceProvider checks that the class's provider exists in the scope
// before a sandbox is created or converged. Creating one needs the workspace
// admin role, which the operator does not have, so a gap is reported for an
// admin to close rather than left to a late attach failure.
func (r *WorkspaceReconciler) requireInferenceProvider(ctx context.Context, workspace *joczboxv1alpha1.Workspace) error {
	gw, _ := r.adapters()
	if gw == nil {
		return nil
	}
	name := ProviderFor(Effective(workspace))
	exists, err := gw.ProviderExists(ctx, name)
	if err != nil {
		return NewTransientErrorWithCause(joczboxv1alpha1.ReasonGatewayUnreachable, err,
			"read provider %q", name)
	}
	if !exists {
		return NewTransientError(joczboxv1alpha1.ReasonProviderMissing,
			"inference provider %q is not defined in workspace scope %q; an admin must run hack/bootstrap-providers.sh",
			name, r.openshellWorkspace())
	}
	return nil
}

// applyInferenceStatus records the effective class, the condition that explains
// whether it was declared, and (when known) the providers the sandbox carries.
// It runs on both paths — a sandbox created in this pass and one observed by a
// later pass — so status is never blank between them.
func applyInferenceStatus(workspace *joczboxv1alpha1.Workspace, generation int64, providers []string) {
	workspace.Status.Inference = string(Effective(workspace))
	SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionInference,
		metav1.ConditionTrue, inferenceReason(workspace), inferenceMessage(workspace), generation)
	if providers != nil {
		sorted := append([]string(nil), providers...)
		sort.Strings(sorted)
		workspace.Status.Providers = sorted
	}
}

// inferenceReason is the condition reason describing whether the class was
// declared or inferred.
func inferenceReason(ws *joczboxv1alpha1.Workspace) string {
	if Declared(ws) {
		return "InferenceExplicit"
	}
	return "InferenceImplicit"
}

// inferenceMessage explains the effective class in one line.
func inferenceMessage(ws *joczboxv1alpha1.Workspace) string {
	class := Effective(ws)
	if Declared(ws) {
		return fmt.Sprintf("inference %q, declared", class)
	}
	return fmt.Sprintf("inference %q, assumed: declare spec.inference to change it", class)
}
