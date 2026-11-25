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
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"

	joczboxv1alpha1 "github.com/joczbox/joczbox-operator/api/v1alpha1"
	"github.com/joczbox/joczbox-operator/internal/gateway"
	"github.com/joczbox/joczbox-operator/internal/hypershell"
)

const (
	// Ownership markers on every sandbox the operator creates.
	labelManagedBy = "app.kubernetes.io/managed-by"
	labelPartOf    = "app.kubernetes.io/part-of"
	labelWorkspace = "joczbox.kieley.io/workspace"

	managedByOperator = "joczbox-operator"
	partOfValue       = "joczbox"

	// sandboxEntrypoint is the command the image expects; it is what the manual
	// recipe passed to `sandbox create`.
	sandboxEntrypoint = "/usr/local/bin/k8s-entrypoint.sh"

	// defaultServiceName is the gateway service name when the spec omits one.
	defaultServiceName = "svc"

	// policyKey is the ConfigMap key holding the policy document.
	policyKey = "policy.yaml"
)

// ownership describes how an existing sandbox relates to a workspace.
type ownership int

const (
	// ownershipOurs means the sandbox carries this workspace's marker.
	ownershipOurs ownership = iota
	// ownershipUnmarked means the sandbox carries no ownership markers at all.
	// It may be adopted through an explicit pin, but never silently reused by
	// a create.
	ownershipUnmarked
	// ownershipForeign means the sandbox belongs to another workspace or
	// another operator.
	ownershipForeign
)

// classifyOwnership reads the markers the operator writes at create. A sandbox
// with no markers is unmarked, not foreign: the documented sandbox-1 adoption
// predates the operator and must stay adoptable.
func classifyOwnership(workspace *joczboxv1alpha1.Workspace, sandbox gateway.Sandbox) ownership {
	owner := sandbox.Labels[labelWorkspace]
	switch {
	case owner == workspace.Name:
		return ownershipOurs
	case owner != "":
		return ownershipForeign
	}
	if managed := sandbox.Labels[labelManagedBy]; managed != "" && managed != managedByOperator {
		return ownershipForeign
	}
	if sandbox.Labels[labelManagedBy] == managedByOperator {
		// Ours, but the workspace marker is missing: we cannot prove it belongs
		// to this workspace, so it is a collision rather than an adoption.
		return ownershipForeign
	}
	return ownershipUnmarked
}

// ownershipLabels are the markers written at create. They are what makes a
// later collision decidable without a local record.
func ownershipLabels(workspace *joczboxv1alpha1.Workspace) map[string]string {
	return map[string]string{
		labelManagedBy: managedByOperator,
		labelPartOf:    partOfValue,
		labelWorkspace: workspace.Name,
	}
}

// policyProfileName returns the ConfigMap holding the policy profile.
func policyProfileName(workspace *joczboxv1alpha1.Workspace) string {
	if name := workspace.Spec.PolicyProfile; name != "" {
		return name
	}
	return DefaultPolicyProfile
}

// loadPolicyProfile reads and validates the policy document the create call
// carries. A create without its policy is never attempted.
func (r *WorkspaceReconciler) loadPolicyProfile(ctx context.Context, workspace *joczboxv1alpha1.Workspace) (gateway.Policy, error) {
	name := policyProfileName(workspace)
	configMap := &corev1.ConfigMap{}
	key := types.NamespacedName{Namespace: workspace.Namespace, Name: name}
	// Read uncached: a ConfigMap informer would need list/watch permission the
	// operator does not hold, and the profile is read once per create.
	if err := r.uncachedReader().Get(ctx, key, configMap); err != nil {
		if apierrors.IsNotFound(err) {
			return gateway.Policy{}, NewTransientError(joczboxv1alpha1.ReasonReadFailed,
				"policy profile ConfigMap %s/%s was not found; apply config/bootstrap/policy-profile.yaml", workspace.Namespace, name)
		}
		return gateway.Policy{}, NewTransientErrorWithCause(joczboxv1alpha1.ReasonReadFailed, err,
			"read policy profile ConfigMap %s", name)
	}

	document := configMap.Data[policyKey]
	if strings.TrimSpace(document) == "" {
		return gateway.Policy{}, NewValidationError(joczboxv1alpha1.ReasonValidationFailed,
			"policy profile ConfigMap %s has no %s key", name, policyKey)
	}
	policy, err := gateway.ParsePolicyProfile([]byte(document))
	if err != nil {
		return gateway.Policy{}, NewValidationError(joczboxv1alpha1.ReasonValidationFailed,
			"policy profile ConfigMap %s: %v", name, err)
	}
	return policy, nil
}

// exposureEnvironment computes the values the sandbox needs at create for the
// service it will expose. The host shapes come from the published contract: the
// gateway serves <workspace>--<sandbox>--<service> under the base domain.
func (r *WorkspaceReconciler) exposureEnvironment(workspace *joczboxv1alpha1.Workspace, sandboxName string) (pairURL, webOrigin string, err error) {
	mode := workspace.Spec.Exposure.Mode
	if mode == "" {
		// The CRD default is service; keep the same meaning when the object was
		// built in memory (tests, direct callers).
		mode = joczboxv1alpha1.ExposureModeService
	}
	if mode != joczboxv1alpha1.ExposureModeService {
		return "", "", nil
	}
	baseDomain := strings.TrimSpace(firstNonEmpty(workspace.Spec.Exposure.BaseDomain, r.GatewayBaseDomain))
	if baseDomain == "" {
		return "", "", NewValidationError(joczboxv1alpha1.ReasonBaseDomainMissing,
			"spec.exposure.baseDomain is required when exposure mode is %q (or set --gateway-base-domain)",
			joczboxv1alpha1.ExposureModeService)
	}
	service := firstNonEmpty(workspace.Spec.Exposure.ServiceName, defaultServiceName)
	pairURL = fmt.Sprintf("https://%s--%s--%s.%s/", gateway.Workspace, sandboxName, service, baseDomain)
	webOrigin = fmt.Sprintf("https://%s--%s--web.%s", gateway.Workspace, sandboxName, baseDomain)
	return pairURL, webOrigin, nil
}

// credentialsWarning reports a referenced-but-missing credential without
// blocking the create: a workspace can run without a GitHub token.
func (r *WorkspaceReconciler) credentialsWarning(ctx context.Context, workspace *joczboxv1alpha1.Workspace) string {
	name := strings.TrimSpace(workspace.Spec.Secrets.GitHub)
	if name == "" {
		return ""
	}
	secret := &corev1.Secret{}
	if err := r.Get(ctx, types.NamespacedName{Namespace: workspace.Namespace, Name: name}, secret); err != nil {
		return fmt.Sprintf("credential Secret %s/%s is not readable; the sandbox will start without %s",
			workspace.Namespace, name, keyGitHubToken)
	}
	if len(secret.Data[keyGitHubToken]) == 0 {
		return fmt.Sprintf("credential Secret %s/%s has no %s key", workspace.Namespace, name, keyGitHubToken)
	}
	return ""
}

// createSandbox performs the whole create: image, pull grant, policy, values and
// the create call itself. It is only reached when the workspace has no pin and
// no sandbox exists, so the name is the resource name.
func (r *WorkspaceReconciler) createSandbox(ctx context.Context, workspace *joczboxv1alpha1.Workspace, record hypershell.Gateway, generation int64) (ctrl.Result, error) {
	sandboxName := workspace.Status.SandboxName

	writer := r.writerAdapter()
	if writer == nil {
		message := fmt.Sprintf("no sandbox exists and writes are disabled; enable --enable-writes to create workspace %q", workspace.Name)
		SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionDeployed,
			metav1.ConditionFalse, joczboxv1alpha1.ReasonWritesDisabled, message, generation)
		SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionReady,
			metav1.ConditionFalse, joczboxv1alpha1.ReasonWritesDisabled, message, generation)
		workspace.Status.Phase = joczboxv1alpha1.WorkspacePhaseDegraded
		workspace.Status.ExposedServices = nil
		workspace.Status.PolicyVersion = 0
		observeSandboxCreate("writes_disabled")
		return ctrl.Result{RequeueAfter: r.resync()}, nil
	}

	image, err := r.resolveImage(ctx, workspace)
	if err != nil {
		observeSandboxCreate("failed")
		return reportBlocked(workspace, generation, err, r.resync()), nil
	}

	if err := r.ensureImagePull(ctx, workspace, record); err != nil {
		observeSandboxCreate("failed")
		return reportBlocked(workspace, generation, err, r.resync()), nil
	}

	policy, err := r.loadPolicyProfile(ctx, workspace)
	if err != nil {
		observeSandboxCreate("failed")
		return reportBlocked(workspace, generation, err, r.resync()), nil
	}

	pairURL, webOrigin, err := r.exposureEnvironment(workspace, sandboxName)
	if err != nil {
		observeSandboxCreate("failed")
		return reportBlocked(workspace, generation, err, r.resync()), nil
	}

	environment, err := r.buildEnvironment(ctx, workspace, pairURL, webOrigin)
	if err != nil {
		observeSandboxCreate("failed")
		return reportBlocked(workspace, generation, err, r.resync()), nil
	}

	created, err := writer.CreateSandbox(ctx, sandboxName, gateway.CreateSpec{
		Image:         image,
		Command:       []string{sandboxEntrypoint},
		RestartPolicy: gateway.RestartNever,
		Environment:   environment,
		Labels:        ownershipLabels(workspace),
		Policy:        &policy,
	})
	if err != nil {
		if errors.Is(err, gateway.ErrAlreadyExists) {
			// A sandbox appeared between the read and the create. The next
			// reconcile reads it and decides ownership; never create twice.
			observeSandboxCreate("collision")
			return ctrl.Result{RequeueAfter: r.resync()}, nil
		}
		observeSandboxCreate("failed")
		if errors.Is(err, gateway.ErrUnauthenticated) {
			return r.reportGatewayFailure(ctx, workspace, generation, record, err), nil
		}
		return reportBlocked(workspace, generation,
			NewTransientErrorWithCause(joczboxv1alpha1.ReasonCreateFailed, err, "create sandbox %q", sandboxName),
			r.resync()), nil
	}

	workspace.Status.ImageDigest = image
	SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionDeployed,
		metav1.ConditionTrue, joczboxv1alpha1.ReasonSandboxCreated,
		fmt.Sprintf("sandbox %q created with image %s", sandboxName, image), generation)
	applySandboxReadiness(workspace, generation, created.Phase)
	observeSandboxCreate("created")
	return ctrl.Result{RequeueAfter: r.resync()}, nil
}

// reportBlocked records why a create could not proceed. Validation errors wait
// for a new generation; transient errors retry on the resync.
func reportBlocked(workspace *joczboxv1alpha1.Workspace, generation int64, err error, requeueAfter time.Duration) ctrl.Result {
	reason := joczboxv1alpha1.ReasonCreateFailed
	if conditionErr, ok := AsConditionError(err); ok {
		reason = conditionErr.ConditionReason()
	}
	message := err.Error()
	SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionDeployed,
		metav1.ConditionFalse, reason, message, generation)
	SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionReady,
		metav1.ConditionFalse, reason, message, generation)
	workspace.Status.Phase = joczboxv1alpha1.WorkspacePhaseDegraded
	workspace.Status.ExposedServices = nil
	workspace.Status.PolicyVersion = 0

	var validation *ValidationError
	if errors.As(err, &validation) {
		return ctrl.Result{}
	}
	return ctrl.Result{RequeueAfter: requeueAfter}
}

// reportCollision refuses to touch a sandbox that is not this workspace's.
func (r *WorkspaceReconciler) reportCollision(workspace *joczboxv1alpha1.Workspace, generation int64, sandboxName string) ctrl.Result {
	message := fmt.Sprintf("sandbox %q exists but is not owned by this workspace; refusing to create or adopt over it", sandboxName)
	SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionDeployed,
		metav1.ConditionFalse, joczboxv1alpha1.ReasonSandboxCollision, message, generation)
	SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionReady,
		metav1.ConditionFalse, joczboxv1alpha1.ReasonSandboxCollision, message, generation)
	workspace.Status.Phase = joczboxv1alpha1.WorkspacePhaseDegraded
	workspace.Status.ExposedServices = nil
	workspace.Status.PolicyVersion = 0
	observeSandboxCreate("collision")
	return ctrl.Result{RequeueAfter: r.resync()}
}
