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
	"errors"
	"fmt"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	joczboxv1alpha1 "github.com/joczbox/joczbox-operator/api/v1alpha1"
	"github.com/joczbox/joczbox-operator/internal/gateway"
	"github.com/joczbox/joczbox-operator/internal/hypershell"
	"github.com/joczbox/joczbox-operator/internal/publish"
	"github.com/joczbox/joczbox-operator/internal/seed"
)

const (
	publishPhasePending   = "Pending"
	publishPhaseRunning   = "Running"
	publishPhaseSucceeded = "Succeeded"
	publishPhaseRefused   = "Refused"
	publishPhaseFailed    = "Failed"
)

// reconcilePublish turns the publish annotation into at most one Job per
// annotation value. It is single-flight per workspace: a value that already has
// a terminal record is not retried, and a second value is refused while one is
// in flight. It never blocks readiness or exposure.
func (r *WorkspaceReconciler) reconcilePublish(ctx context.Context, workspace *joczboxv1alpha1.Workspace, sandbox gateway.Sandbox, record hypershell.Gateway, generation int64) {
	mode := workspace.Spec.Mode
	if mode == "" {
		mode = joczboxv1alpha1.WorkspaceModeInteractive
	}
	if mode != joczboxv1alpha1.WorkspaceModeInteractive {
		return
	}

	value := strings.TrimSpace(workspace.Annotations[joczboxv1alpha1.AnnotationPublish])
	if value == "" {
		return
	}

	// A terminal record for this exact request is final. The annotation must
	// change (or the request be re-applied as a new value) to retry.
	if current := workspace.Status.Publish; current != nil && current.Request == value && isTerminalPublishPhase(current.Phase) {
		return
	}

	if err := validatePublishRequest(workspace, value); err != nil {
		r.recordPublishRefusal(workspace, value, err.Error(), generation)
		return
	}

	// Content can only be published once the declared repositories are
	// present; a running sandbox is a prerequisite for the download.
	if !ConditionTrue(workspace.Status.Conditions, joczboxv1alpha1.ConditionSeeded) {
		return
	}
	if sandbox.Phase != sandboxPhaseReady {
		return
	}

	repo, branch, _ := strings.Cut(value, ":")
	base, ok := observedDefaultBranch(workspace, repo)
	if !ok || base == "" {
		r.recordPublishRefusal(workspace, value,
			fmt.Sprintf("the default branch of %q was not observed at seed time", repo), generation)
		return
	}
	if refusal := publish.ValidateTarget(base, branch); refusal != nil {
		r.recordPublishRefusal(workspace, value, refusal.Message, generation)
		return
	}

	if r.PublishProvider != "" {
		r.reconcileProviderPublish(ctx, workspace, sandbox.Name, record, generation, value, repo, branch, base)
		return
	}

	if current := workspace.Status.Publish; current != nil && current.Request != value &&
		(current.Phase == publishPhasePending || current.Phase == publishPhaseRunning) {
		// Finish observing the in-flight request before refusing the new one;
		// otherwise its Job is never read and the record stays Pending forever.
		if runner := r.publishRunner(workspace); runner != nil && current.JobName != "" {
			if phase, err := runner.Status(ctx, current.JobName); err == nil &&
				(phase == publish.PhaseSucceeded || phase == publish.PhaseFailed) {
				r.applyPublishResult(ctx, workspace, runner, current.JobName, current.Request,
					current.Repo, current.Branch, current.Base, generation)
				return
			}
		}
		SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionPublished,
			metav1.ConditionFalse, joczboxv1alpha1.ReasonPublishInProgress,
			fmt.Sprintf("publish request %q is still in flight; wait for it before requesting %q", current.Request, value),
			generation)
		return
	}

	runner := r.publishRunner(workspace)
	if runner == nil {
		r.recordPublishFailure(workspace, value, "the publish runner is not configured (writes disabled)", generation)
		return
	}
	if strings.TrimSpace(r.JobImage) == "" {
		r.recordPublishFailure(workspace, value, "no publish image is configured (--job-image)", generation)
		return
	}

	jobName := publishJobName(workspace, value)
	phase, err := runner.Status(ctx, jobName)
	if errors.Is(err, publish.ErrNotFound) {
		spec := publish.JobSpec{
			Name:            jobName,
			Repo:            repo,
			Branch:          branch,
			Base:            base,
			Org:             workspace.Spec.Org,
			Owner:           seedOwner(workspace),
			Sandbox:         sandbox.Name,
			Workspace:       workspace.Name,
			Image:           r.JobImage,
			PushSecret:      publishPushSecret(workspace),
			GatewayName:     record.Name,
			GatewayEndpoint: record.Endpoint,
			ForgeURL:        forgeURL(workspace),
			ForgeAPIURL:     publish.APIURL(forgeURL(workspace)),
			RequestHash:     publishRequestHash(value)[:16],
		}
		if _, err := runner.Create(ctx, spec); err != nil {
			r.recordPublishFailure(workspace, value, fmt.Sprintf("create publish job %s: %v", jobName, err), generation)
			return
		}
		now := metav1.Now()
		workspace.Status.Publish = &joczboxv1alpha1.PublishStatus{
			Request:   value,
			Repo:      repo,
			Branch:    branch,
			Base:      base,
			Phase:     publishPhasePending,
			JobName:   jobName,
			StartedAt: &now,
		}
		SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionPublished,
			metav1.ConditionFalse, joczboxv1alpha1.ReasonPublishInProgress,
			fmt.Sprintf("publish job %s started", jobName), generation)
		logf.FromContext(ctx).Info("publish job created", "job", jobName, "repo", repo, "branch", branch)
		return
	}
	if err != nil {
		r.recordPublishFailure(workspace, value, fmt.Sprintf("read publish job %s: %v", jobName, err), generation)
		return
	}

	switch phase {
	case publish.PhaseSucceeded, publish.PhaseFailed:
		r.applyPublishResult(ctx, workspace, runner, jobName, value, repo, branch, base, generation)
	case publish.PhaseRunning:
		r.recordPublishProgress(workspace, value, repo, branch, base, jobName, publishPhaseRunning, generation)
	default:
		r.recordPublishProgress(workspace, value, repo, branch, base, jobName, publishPhasePending, generation)
	}
}

// applyPublishResult trusts a result only when it names a PR URL. A succeeded
// Job without one is a failed publish, never a success.
func (r *WorkspaceReconciler) applyPublishResult(ctx context.Context, workspace *joczboxv1alpha1.Workspace, runner publish.Runner, jobName, value, repo, branch, base string, generation int64) {
	result, err := runner.Result(ctx, jobName)
	if err != nil {
		r.applyPublishOutcome(workspace, value, repo, branch, base, publish.Result{
			Schema:  publish.Schema,
			Outcome: publish.OutcomeFailed,
			Reason:  publish.ReasonDownloadFailed,
			Message: "publish job finished without a readable result: " + err.Error(),
		}, generation)
		return
	}
	r.applyPublishOutcome(workspace, value, repo, branch, base, result, generation)
}

// applyPublishOutcome records a result from either a Job or a provider
// sandbox. It preserves the resource names and start time already recorded.
func (r *WorkspaceReconciler) applyPublishOutcome(workspace *joczboxv1alpha1.Workspace, request, repo, branch, base string, result publish.Result, generation int64) {
	now := metav1.Now()
	status := workspace.Status.Publish
	if status == nil || status.Request != request {
		status = &joczboxv1alpha1.PublishStatus{Request: request}
	}
	status.Repo = repo
	status.Branch = branch
	status.Base = base
	status.FinishedAt = &now
	workspace.Status.Publish = status

	switch {
	case result.Outcome == publish.OutcomeRefused:
		status.Phase = publishPhaseRefused
		status.Message = firstNonEmpty(result.Message, "publish refused ("+result.Reason+")")
		SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionPublished,
			metav1.ConditionFalse, joczboxv1alpha1.ReasonPublishRefused, status.Message, generation)
		observePublish("refused", publishElapsed(status))
	case result.Completed():
		status.Phase = publishPhaseSucceeded
		status.PRURL = result.PRURL
		status.Message = fmt.Sprintf("published %s to %s", result.Commit, result.PRURL)
		SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionPublished,
			metav1.ConditionTrue, joczboxv1alpha1.ReasonPublished, status.Message, generation)
		observePublish("succeeded", publishElapsed(status))
	default:
		status.Phase = publishPhaseFailed
		status.Message = firstNonEmpty(result.Message, "publish failed ("+firstNonEmpty(result.Reason, publish.ReasonPRCreateFailed)+")")
		SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionPublished,
			metav1.ConditionFalse, joczboxv1alpha1.ReasonPublishFailed, status.Message, generation)
		observePublish("failed", publishElapsed(status))
	}
}

// recordPublishProgress reports a Job that has not finished.
func (r *WorkspaceReconciler) recordPublishProgress(workspace *joczboxv1alpha1.Workspace, value, repo, branch, base, jobName, phase string, generation int64) {
	status := workspace.Status.Publish
	if status == nil || status.Request != value {
		now := metav1.Now()
		status = &joczboxv1alpha1.PublishStatus{Request: value, StartedAt: &now}
	}
	status.Repo = repo
	status.Branch = branch
	status.Base = base
	status.JobName = jobName
	status.Phase = phase
	workspace.Status.Publish = status
	SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionPublished,
		metav1.ConditionFalse, joczboxv1alpha1.ReasonPublishInProgress,
		fmt.Sprintf("publish job %s is %s", jobName, strings.ToLower(phase)), generation)
}

// recordPublishRefusal records an invalid request without creating a Job.
func (r *WorkspaceReconciler) recordPublishRefusal(workspace *joczboxv1alpha1.Workspace, value, message string, generation int64) {
	now := metav1.Now()
	workspace.Status.Publish = &joczboxv1alpha1.PublishStatus{
		Request:    value,
		Phase:      publishPhaseRefused,
		Message:    message,
		FinishedAt: &now,
	}
	SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionPublished,
		metav1.ConditionFalse, joczboxv1alpha1.ReasonPublishRefused, message, generation)
	observePublish("refused", 0)
}

// recordPublishFailure records a setup failure that prevented a Job.
func (r *WorkspaceReconciler) recordPublishFailure(workspace *joczboxv1alpha1.Workspace, value, message string, generation int64) {
	now := metav1.Now()
	workspace.Status.Publish = &joczboxv1alpha1.PublishStatus{
		Request:    value,
		Phase:      publishPhaseFailed,
		Message:    message,
		FinishedAt: &now,
	}
	SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionPublished,
		metav1.ConditionFalse, joczboxv1alpha1.ReasonPublishFailed, message, generation)
	observePublish("failed", 0)
}

func isTerminalPublishPhase(phase string) bool {
	switch phase {
	case publishPhaseSucceeded, publishPhaseRefused, publishPhaseFailed:
		return true
	default:
		return false
	}
}

// publishJobName is stable for one request value, so a resync observes the same
// Job rather than starting another.
func publishJobName(workspace *joczboxv1alpha1.Workspace, value string) string {
	return fmt.Sprintf("%s-publish-%s", workspace.Name, publishRequestHash(value)[:8])
}

func publishRequestHash(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func seedOwner(workspace *joczboxv1alpha1.Workspace) string {
	if owner := strings.TrimSpace(workspace.Spec.Seed.Owner); owner != "" {
		return owner
	}
	return seed.DefaultOwner(workspace.Spec.Org)
}

func forgeURL(workspace *joczboxv1alpha1.Workspace) string {
	if forge := strings.TrimSpace(workspace.Spec.Seed.ForgeURL); forge != "" {
		return forge
	}
	return publish.DefaultForgeURL
}

// publishPushSecret lets a workspace name its Forgejo Secret; the operator
// passes the name to the Job only. The value never enters the workspace.
func publishPushSecret(workspace *joczboxv1alpha1.Workspace) string {
	if name := strings.TrimSpace(workspace.Spec.Secrets.Forgejo); name != "" {
		return name
	}
	return publish.DefaultPushSecret
}

func publishElapsed(status *joczboxv1alpha1.PublishStatus) float64 {
	if status == nil || status.StartedAt == nil || status.FinishedAt == nil {
		return 0
	}
	seconds := status.FinishedAt.Sub(status.StartedAt.Time).Seconds()
	if seconds < 0 {
		return 0
	}
	return seconds
}

// PublishRunner is the Job runner the controller uses. Tests set it; production
// builds a Kubernetes-backed runner from Client.
func (r *WorkspaceReconciler) publishRunner(workspace *joczboxv1alpha1.Workspace) publish.Runner {
	if r.PublishRunner != nil {
		return r.PublishRunner
	}
	if r.Client == nil {
		return nil
	}
	return &publishJobRunner{c: r.Client, workspace: workspace}
}
