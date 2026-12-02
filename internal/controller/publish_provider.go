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
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	joczboxv1alpha1 "github.com/joczbox/joczbox-operator/api/v1alpha1"
	"github.com/joczbox/joczbox-operator/internal/gateway"
	"github.com/joczbox/joczbox-operator/internal/hypershell"
	"github.com/joczbox/joczbox-operator/internal/publish"
)

const (
	// labelPublishSandbox marks a short-lived sandbox the operator created for
	// the push step, so an orphan can be identified by label.
	labelPublishSandbox = "joczbox.kieley.io/publish-sandbox"
	// publishSandboxCommand keeps the sandbox alive for the operator's Exec.
	publishSandboxCommand = "trap 'exit 0' TERM INT; while :; do sleep 30; done"
	// pushScriptPath is the push entrypoint baked into the publish image.
	pushScriptPath = "/usr/local/share/joczbox-publish/push.sh"
)

// publishSandboxName is a short, stable name for the push sandbox. The gateway
// limits sandbox names to 19 characters; "pub-" plus 12 hex characters is 16.
func publishSandboxName(workspace *joczboxv1alpha1.Workspace, value, retry string) string {
	sum := sha256.Sum256([]byte(workspace.Name + "\x00" + value + "\x00" + retry))
	return "pub-" + hex.EncodeToString(sum[:])[:12]
}

// reconcileProviderPublish drives the stage-3 flow: a short-lived sandbox with
// the Forgejo push provider, a gate Job that uploads a validated bundle, then
// an operator-executed push with the provider placeholder.
func (r *WorkspaceReconciler) reconcileProviderPublish(ctx context.Context, workspace *joczboxv1alpha1.Workspace, workspaceSandbox string, record hypershell.Gateway, generation int64, value, repo, branch, base, retry string) {
	current := workspace.Status.Publish
	if current != nil && current.Request == value {
		r.advanceProviderPublish(ctx, workspace, workspaceSandbox, record, generation, current)
		return
	}
	if current != nil && (current.Phase == publishPhasePending || current.Phase == publishPhaseRunning) {
		// Finish the in-flight request before starting a new one.
		r.advanceProviderPublish(ctx, workspace, workspaceSandbox, record, generation, current)
		if latest := workspace.Status.Publish; latest != nil && latest.Request == current.Request &&
			(latest.Phase == publishPhasePending || latest.Phase == publishPhaseRunning) {
			SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionPublished,
				metav1.ConditionFalse, joczboxv1alpha1.ReasonPublishInProgress,
				fmt.Sprintf("publish request %q is still in flight; wait for it before requesting %q", current.Request, value),
				generation)
		}
		return
	}
	r.startProviderPublish(ctx, workspace, generation, value, repo, branch, base, retry)
}

// startProviderPublish creates the provider sandbox and records the request.
func (r *WorkspaceReconciler) startProviderPublish(ctx context.Context, workspace *joczboxv1alpha1.Workspace, generation int64, value, repo, branch, base, retry string) {
	writer := r.writerAdapter()
	if writer == nil {
		r.recordPublishFailure(workspace, value, "the gateway write adapter is not configured (writes disabled)", generation)
		return
	}
	image := strings.TrimSpace(r.PublishSandboxImage)
	if image == "" {
		image = strings.TrimSpace(r.JobImage)
	}
	if image == "" {
		r.recordPublishFailure(workspace, value, "no publish image is configured (--job-image or --publish-sandbox-image)", generation)
		return
	}
	policy, err := r.loadPolicyConfigMap(ctx, workspace.Namespace, r.publishPolicyName())
	if err != nil {
		r.recordPublishFailure(workspace, value, "read publish policy: "+err.Error(), generation)
		return
	}

	name := publishSandboxName(workspace, value, retry)
	labels := map[string]string{
		"app.kubernetes.io/managed-by": "joczbox-operator",
		"app.kubernetes.io/part-of":    "joczbox",
		"joczbox.kieley.io/workspace":  workspace.Name,
		labelPublishSandbox:            "true",
	}
	if _, err := writer.CreateSandbox(ctx, name, gateway.CreateSpec{
		Image:         image,
		Command:       []string{"/bin/sh", "-c", publishSandboxCommand},
		RestartPolicy: gateway.RestartNever,
		Policy:        &policy,
		Providers:     []string{r.PublishProvider},
		Labels:        labels,
	}); err != nil && !errors.Is(err, gateway.ErrAlreadyExists) {
		r.recordPublishFailure(workspace, value,
			fmt.Sprintf("create publish sandbox %s with provider %q: %v", name, r.PublishProvider, err), generation)
		return
	}

	now := metav1.Now()
	workspace.Status.Publish = &joczboxv1alpha1.PublishStatus{
		Request:     value,
		Retry:       retry,
		Repo:        repo,
		Branch:      branch,
		Base:        base,
		Phase:       publishPhasePending,
		SandboxName: name,
		StartedAt:   &now,
	}
	SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionPublished,
		metav1.ConditionFalse, joczboxv1alpha1.ReasonPublishInProgress,
		fmt.Sprintf("publish sandbox %s created with provider %s", name, r.PublishProvider), generation)
	logf.FromContext(ctx).Info("publish sandbox created", "sandbox", name, "provider", r.PublishProvider)
}

// advanceProviderPublish moves one request forward: wait for the sandbox,
// start the gate Job, then execute the push when the Job reports prepared.
func (r *WorkspaceReconciler) advanceProviderPublish(ctx context.Context, workspace *joczboxv1alpha1.Workspace, workspaceSandbox string, record hypershell.Gateway, generation int64, current *joczboxv1alpha1.PublishStatus) {
	if current.Phase == publishPhaseSucceeded || current.Phase == publishPhaseRefused || current.Phase == publishPhaseFailed {
		return
	}
	if current.SandboxName == "" {
		r.finishProviderPublish(ctx, workspace, current, r.failureResult("the publish request has no provider sandbox"), generation)
		return
	}
	writer := r.writerAdapter()
	if writer == nil {
		r.finishProviderPublish(ctx, workspace, current, r.failureResult("the gateway write adapter is not configured (writes disabled)"), generation)
		return
	}
	gw, _ := r.adapters()
	if gw == nil {
		r.finishProviderPublish(ctx, workspace, current, r.failureResult("the gateway client is not configured"), generation)
		return
	}

	sandbox, err := gw.GetSandbox(ctx, current.SandboxName)
	if err != nil {
		message := fmt.Sprintf("read publish sandbox %s: %v", current.SandboxName, err)
		if errors.Is(err, gateway.ErrNotFound) {
			message = fmt.Sprintf("publish sandbox %s disappeared", current.SandboxName)
		}
		r.finishProviderPublish(ctx, workspace, current, r.failureResult(message), generation)
		return
	}
	if sandbox.Phase != sandboxPhaseReady {
		current.Phase = publishPhasePending
		SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionPublished,
			metav1.ConditionFalse, joczboxv1alpha1.ReasonPublishInProgress,
			fmt.Sprintf("publish sandbox %s is %s", current.SandboxName, strings.ToLower(firstNonEmpty(sandbox.Phase, "pending"))),
			generation)
		return
	}

	runner := r.publishRunner(workspace)
	if runner == nil {
		r.finishProviderPublish(ctx, workspace, current, r.failureResult("the publish runner is not configured (writes disabled)"), generation)
		return
	}
	if current.JobName == "" {
		jobName := publishJobName(workspace, current.Request, current.Retry)
		spec := publish.JobSpec{
			Name:               jobName,
			Repo:               current.Repo,
			Branch:             current.Branch,
			Base:               current.Base,
			Org:                workspace.Spec.Org,
			Owner:              seedOwner(workspace),
			Sandbox:            workspaceSandbox,
			Workspace:          workspace.Name,
			Image:              r.JobImage,
			PushSandbox:        current.SandboxName,
			GatewayName:        record.Name,
			GatewayEndpoint:    record.Endpoint,
			OpenShellWorkspace: r.openshellWorkspace(),
			ForgeURL:           forgeURL(workspace),
			ForgeAPIURL:        publish.APIURL(forgeURL(workspace)),
			RequestHash:        publishRequestHash(current.Request)[:16],
		}
		if _, err := runner.Create(ctx, spec); err != nil {
			r.finishProviderPublish(ctx, workspace, current,
				r.failureResult(fmt.Sprintf("create gate job %s: %v", jobName, err)), generation)
			return
		}
		current.JobName = jobName
		current.Phase = publishPhasePending
		SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionPublished,
			metav1.ConditionFalse, joczboxv1alpha1.ReasonPublishInProgress,
			fmt.Sprintf("gate job %s started", jobName), generation)
		return
	}

	phase, err := runner.Status(ctx, current.JobName)
	if errors.Is(err, publish.ErrNotFound) {
		r.finishProviderPublish(ctx, workspace, current,
			r.failureResult(fmt.Sprintf("gate job %s disappeared", current.JobName)), generation)
		return
	}
	if err != nil {
		r.finishProviderPublish(ctx, workspace, current,
			r.failureResult(fmt.Sprintf("read gate job %s: %v", current.JobName, err)), generation)
		return
	}
	switch phase {
	case publish.PhaseSucceeded, publish.PhaseFailed:
		result, err := runner.Result(ctx, current.JobName)
		if err != nil {
			r.finishProviderPublish(ctx, workspace, current,
				r.failureResult("gate job finished without a readable result: "+err.Error()), generation)
			return
		}
		if result.Prepared() {
			r.execProviderPush(ctx, workspace, current, generation)
			return
		}
		r.finishProviderPublish(ctx, workspace, current, result, generation)
	case publish.PhaseRunning:
		current.Phase = publishPhaseRunning
		SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionPublished,
			metav1.ConditionFalse, joczboxv1alpha1.ReasonPublishInProgress,
			fmt.Sprintf("gate job %s is running", current.JobName), generation)
	default:
		current.Phase = publishPhasePending
		SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionPublished,
			metav1.ConditionFalse, joczboxv1alpha1.ReasonPublishInProgress,
			fmt.Sprintf("gate job %s is pending", current.JobName), generation)
	}
}

// execProviderPush runs the push script inside the provider sandbox. The script
// holds the placeholder and writes one result JSON object to stdout.
func (r *WorkspaceReconciler) execProviderPush(ctx context.Context, workspace *joczboxv1alpha1.Workspace, current *joczboxv1alpha1.PublishStatus, generation int64) {
	writer := r.writerAdapter()
	if writer == nil {
		r.finishProviderPublish(ctx, workspace, current, r.failureResult("the gateway write adapter is not configured"), generation)
		return
	}
	output, err := writer.Exec(ctx, current.SandboxName, []string{"/bin/sh", "-c", pushScriptPath})
	if err != nil {
		r.finishProviderPublish(ctx, workspace, current,
			r.failureResult("push in the provider sandbox failed: "+err.Error()), generation)
		return
	}
	var result publish.Result
	if err := json.Unmarshal([]byte(output), &result); err != nil {
		r.finishProviderPublish(ctx, workspace, current,
			r.failureResult("push result is not JSON: "+err.Error()), generation)
		return
	}
	if result.Schema != publish.Schema {
		r.finishProviderPublish(ctx, workspace, current,
			r.failureResult(fmt.Sprintf("push result schema is %q, want %q", result.Schema, publish.Schema)), generation)
		return
	}
	r.finishProviderPublish(ctx, workspace, current, result, generation)
}

// finishProviderPublish records the outcome and removes the sandbox and gate
// Job. Cleanup is best effort: a leaked sandbox is reported, not retried.
func (r *WorkspaceReconciler) finishProviderPublish(ctx context.Context, workspace *joczboxv1alpha1.Workspace, current *joczboxv1alpha1.PublishStatus, result publish.Result, generation int64) {
	r.applyPublishOutcome(workspace, current.Request, current.Repo, current.Branch, current.Base, result, generation)
	r.cleanupProviderPublish(ctx, workspace, current)
}

func (r *WorkspaceReconciler) cleanupProviderPublish(ctx context.Context, workspace *joczboxv1alpha1.Workspace, current *joczboxv1alpha1.PublishStatus) {
	if current.SandboxName != "" {
		if writer := r.writerAdapter(); writer != nil {
			if err := writer.DeleteSandbox(ctx, current.SandboxName); err != nil {
				logf.FromContext(ctx).V(1).Info("publish sandbox cleanup failed", "sandbox", current.SandboxName, "error", err)
			}
		}
	}
	if current.JobName != "" {
		if runner := r.publishRunner(workspace); runner != nil {
			if err := runner.Delete(ctx, current.JobName); err != nil {
				logf.FromContext(ctx).V(1).Info("publish job cleanup failed", "job", current.JobName, "error", err)
			}
		}
	}
}

// failureResult wraps a setup or transport failure in the result schema.
func (r *WorkspaceReconciler) failureResult(message string) publish.Result {
	return publish.Result{
		Schema:  publish.Schema,
		Outcome: publish.OutcomeFailed,
		Reason:  publish.ReasonDownloadFailed,
		Message: message,
	}
}

// publishPolicyName returns the ConfigMap holding the publish-sandbox policy.
func (r *WorkspaceReconciler) publishPolicyName() string {
	if name := strings.TrimSpace(r.PublishPolicyProfile); name != "" {
		return name
	}
	return DefaultPublishPolicyProfile
}
