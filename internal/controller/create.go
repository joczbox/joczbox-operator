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
	return r.loadPolicyConfigMap(ctx, workspace.Namespace, policyProfileName(workspace))
}

// loadPolicyConfigMap reads and parses a policy ConfigMap by name. It is shared
// by the workspace policy and the publish-sandbox policy.
func (r *WorkspaceReconciler) loadPolicyConfigMap(ctx context.Context, namespace, name string) (gateway.Policy, error) {
	configMap := &corev1.ConfigMap{}
	key := types.NamespacedName{Namespace: namespace, Name: name}
	// Read uncached: a ConfigMap informer would need list/watch permission the
	// operator does not hold, and the profile is read once per create.
	if err := r.uncachedReader().Get(ctx, key, configMap); err != nil {
		if apierrors.IsNotFound(err) {
			return gateway.Policy{}, NewTransientError(joczboxv1alpha1.ReasonReadFailed,
				"policy profile ConfigMap %s/%s was not found; apply the bootstrap policy", namespace, name)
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

	// The finalizer is written before the sandbox exists, so a crash between
	// the two cannot orphan a sandbox that no Workspace records.
	if err := r.ensureFinalizer(ctx, workspace); err != nil {
		observeSandboxCreate("failed")
		return reportBlocked(workspace, generation, err, r.resync()), nil
	}

	// The site ConfigMap is a create input, like the image and the policy: it
	// is read once per sandbox and shapes the sandbox environment. A missing
	// or invalid one fails closed before any sandbox is created; a running
	// sandbox is left untouched.
	site, err := r.loadSiteConfig(ctx, workspace)
	if err != nil {
		observeSandboxCreate("site_config_blocked")
		return reportBlocked(workspace, generation, err, r.resync()), nil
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

	pairURL, err := r.exposureEnvironment(workspace, sandboxName)
	if err != nil {
		observeSandboxCreate("failed")
		return reportBlocked(workspace, generation, err, r.resync()), nil
	}

	environment, err := r.buildEnvironment(ctx, workspace, pairURL, "")
	if err != nil {
		observeSandboxCreate("failed")
		return reportBlocked(workspace, generation, err, r.resync()), nil
	}
	// Site values are injected before operator-computed values, so operator
	// values always win on a collision. The whitelist contains no
	// operator-computed names, so this is belt and braces.
	environment = mergeSiteEnvironment(site.values, environment)
	// The image's session bootstrap uses this marker to skip the seeded-agent
	// waits and set up the devcontainer work tab. It is not a secret.
	if target := strings.TrimSpace(workspace.Spec.Devcontainer.Name); target != "" {
		environment[keyDevcontainer] = target
	}

	if err := r.requireInferenceProvider(ctx, workspace); err != nil {
		observeSandboxCreate("failed")
		return reportBlocked(workspace, generation, err, r.resync()), nil
	}
	providers := r.desiredProviders(workspace)
	driverConfig := driverConfigFor(workspace)
	created, err := writer.CreateSandbox(ctx, sandboxName, gateway.CreateSpec{
		Image:         image,
		Command:       []string{sandboxEntrypoint},
		RestartPolicy: gateway.RestartNever,
		Environment:   environment,
		Labels:        ownershipLabels(workspace),
		Policy:        &policy,
		// Providers are part of the create request: attachment is what makes
		// the sandbox receive placeholders and the provider's egress policy
		// instead of a raw credential.
		Providers:    providers,
		DriverConfig: driverConfig,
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
	workspace.Status.SiteConfig = siteConfigStatus(site)
	SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionDeployed,
		metav1.ConditionTrue, joczboxv1alpha1.ReasonSandboxCreated,
		fmt.Sprintf("sandbox %q created with image %s", sandboxName, image), generation)
	applySandboxReadiness(workspace, generation, created.Phase)
	applyInferenceStatus(workspace, generation, providers)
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
func (r *WorkspaceReconciler) reportCollision(workspace *joczboxv1alpha1.Workspace, generation int64, message string) ctrl.Result {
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

// adoptUnmarked reports whether the workspace explicitly opts in to adopting a
// sandbox that carries no ownership markers. Absent means false.
func adoptUnmarked(workspace *joczboxv1alpha1.Workspace) bool {
	return workspace.Annotations[joczboxv1alpha1.AnnotationAdoptUnmarked] == "true"
}
