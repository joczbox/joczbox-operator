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
	"sort"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	joczboxv1alpha1 "github.com/joczbox/joczbox-operator/api/v1alpha1"
	"github.com/joczbox/joczbox-operator/internal/gateway"
)

// maxProviders bounds the provider fan-out of one sandbox. It matches the CRD
// MaxItems so a spec that reaches the reconcile loop can never exceed it.
const maxProviders = 16

// ResolveProviders merges the deployment's provider set with the workspace's
// own. The union is deliberate: a workspace may add a provider, but a provider
// the platform requires cannot be removed by editing the spec, so the
// credential boundary is a platform decision, not a per-workspace one.
func ResolveProviders(defaults, declared []string) []string {
	seen := make(map[string]struct{}, len(defaults)+len(declared))
	merged := make([]string, 0, len(defaults)+len(declared))
	for _, set := range [][]string{defaults, declared} {
		for _, name := range set {
			if name == "" {
				continue
			}
			if _, dup := seen[name]; dup {
				continue
			}
			seen[name] = struct{}{}
			merged = append(merged, name)
		}
	}
	sort.Strings(merged)
	return merged
}

// inferencePolicy is the installation's inference rules, with the built-in pair
// as the allowlist when none is configured.
func (r *WorkspaceReconciler) inferencePolicy() InferencePolicy {
	allowed := r.AllowedInferenceProviders
	if len(allowed) == 0 {
		allowed = []string{ProviderLocalLLM, ProviderRemoteEnmaas}
	}
	return InferencePolicy{Allowed: allowed, Required: r.RequireInference}
}

// desiredProviders is the provider set the workspace's sandbox must carry: the
// provider for its effective class, plus every non-inference provider the
// deployment or the spec adds. An inference provider named in either list is
// ignored here — the class owns it, and validation refuses such a spec — so a
// workspace can never end up with both.
func (r *WorkspaceReconciler) desiredProviders(workspace *joczboxv1alpha1.Workspace) []string {
	extra := make([]string, 0, len(r.DefaultProviders)+len(workspace.Spec.Providers))
	for _, name := range r.DefaultProviders {
		if !IsInferenceProvider(name) {
			extra = append(extra, name)
		}
	}
	for _, name := range workspace.Spec.Providers {
		if !IsInferenceProvider(name) {
			extra = append(extra, name)
		}
	}
	return ResolveProviders(extra, []string{ProviderFor(Effective(workspace))})
}

// reconcileProviders attaches every desired provider the sandbox does not have
// yet. Create attaches them at creation; this converges a sandbox the operator
// adopted, or one that predates the provider configuration. It reports Ready=
// False on failure and leaves exposure alone: a credential gap must not take a
// published route away, and an exposure failure must not hide the gap.
func (r *WorkspaceReconciler) reconcileProviders(ctx context.Context, workspace *joczboxv1alpha1.Workspace, sandbox gateway.Sandbox, generation int64) (ctrl.Result, bool) {
	desired := r.desiredProviders(workspace)
	if len(desired) == 0 || sandbox.Phase != sandboxPhaseReady {
		return ctrl.Result{}, true
	}
	if err := r.requireInferenceProvider(ctx, workspace); err != nil {
		reason := joczboxv1alpha1.ReasonProviderAttachFailed
		if conditionErr, ok := AsConditionError(err); ok {
			reason = conditionErr.ConditionReason()
		}
		SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionReady,
			metav1.ConditionFalse, reason, err.Error(), generation)
		workspace.Status.Phase = joczboxv1alpha1.WorkspacePhaseDegraded
		return ctrl.Result{RequeueAfter: r.resync()}, false
	}
	// Providers are attached through the write path. A read-only deployment
	// reports what it observes and writes nothing; there is no gap to report
	// when it never declared a provider.
	writer := r.writerAdapter()
	if writer == nil {
		return ctrl.Result{}, true
	}

	attached, err := writer.Providers(ctx, sandbox.Name)
	if err != nil {
		return r.reportProviderFailure(ctx, workspace, generation, err), false
	}
	have := make(map[string]struct{}, len(attached))
	for _, name := range attached {
		have[name] = struct{}{}
	}
	for _, provider := range desired {
		if _, ok := have[provider]; ok {
			continue
		}
		if err := writer.AttachProvider(ctx, sandbox.Name, provider); err != nil {
			return r.reportProviderFailure(ctx, workspace, generation,
				fmt.Errorf("attach provider %q to sandbox %q: %w", provider, sandbox.Name, err)), false
		}
		logf.FromContext(ctx).Info("provider attached", "sandbox", sandbox.Name, "provider", provider)
	}
	return ctrl.Result{}, true
}

// reportProviderFailure marks the workspace unusable until a provider is
// attached. Attaching applies to processes started after it, so the retry is a
// transient condition, not a spec error.
func (r *WorkspaceReconciler) reportProviderFailure(ctx context.Context, workspace *joczboxv1alpha1.Workspace, generation int64, err error) ctrl.Result {
	SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionReady,
		metav1.ConditionFalse, joczboxv1alpha1.ReasonProviderAttachFailed, err.Error(), generation)
	workspace.Status.Phase = joczboxv1alpha1.WorkspacePhaseDegraded
	logf.FromContext(ctx).Info("provider attachment failed", "error", err.Error())
	return ctrl.Result{RequeueAfter: r.resync()}
}
