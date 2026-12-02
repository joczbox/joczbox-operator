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

	batchv1 "k8s.io/api/batch/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/log"

	joczboxv1alpha1 "github.com/joczbox/joczbox-operator/api/v1alpha1"
	"github.com/joczbox/joczbox-operator/internal/gateway"
	"github.com/joczbox/joczbox-operator/internal/hypershell"
	"github.com/joczbox/joczbox-operator/internal/publish"
	"github.com/joczbox/joczbox-operator/internal/seed"
	"github.com/joczbox/joczbox-operator/internal/task"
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
	value, ok := publishRequestFor(workspace)
	if !ok {
		return
	}

	// A terminal record for this exact request is final unless a new retry
	// token asks for another attempt on the same branch.
	retry := strings.TrimSpace(workspace.Annotations[joczboxv1alpha1.AnnotationPublishRetry])
	if current := workspace.Status.Publish; current != nil && current.Request == value && isTerminalPublishPhase(current.Phase) {
		if !publishRetryRequested(workspace, value, retry) {
			return
		}
		r.restartTerminalPublish(ctx, workspace, current, generation)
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

	if r.PublishProvider == "" {
		r.recordPublishFailure(workspace, value, "no publish provider is configured (--publish-provider)", generation)
		return
	}
	r.reconcileProviderPublish(ctx, workspace, sandbox.Name, record, generation, value, repo, branch, base, retry)
}

// publishRetryRequested reports whether a new retry token asks for a failed or
// refused request to run again. A succeeded publish is final: retrying it would
// only re-push an unchanged branch. The token must also differ from the one the
// record was produced with, so a reconcile never restarts the same attempt.
func publishRetryRequested(workspace *joczboxv1alpha1.Workspace, value, retry string) bool {
	current := workspace.Status.Publish
	if current == nil || current.Request != value {
		return false
	}
	if current.Phase != publishPhaseFailed && current.Phase != publishPhaseRefused {
		return false
	}
	return retry != "" && retry != current.Retry
}

// restartTerminalPublish clears a terminal record and removes that attempt's
// Job and sandbox, so the same branch can be published again without touching
// the workspace or the branch.
func (r *WorkspaceReconciler) restartTerminalPublish(ctx context.Context, workspace *joczboxv1alpha1.Workspace, current *joczboxv1alpha1.PublishStatus, generation int64) {
	logger := log.FromContext(ctx)
	if current.JobName != "" {
		job := &batchv1.Job{ObjectMeta: metav1.ObjectMeta{Name: current.JobName, Namespace: workspace.Namespace}}
		if err := r.Delete(ctx, job); err != nil && !apierrors.IsNotFound(err) {
			logger.Error(err, "delete previous publish job", "job", current.JobName)
		}
	}
	if current.SandboxName != "" {
		if writer := r.writerAdapter(); writer != nil {
			if err := writer.DeleteSandbox(ctx, current.SandboxName); err != nil && !errors.Is(err, gateway.ErrNotFound) {
				logger.Error(err, "delete previous publish sandbox", "sandbox", current.SandboxName)
			}
		}
	}
	workspace.Status.Publish = nil
	SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionPublished,
		metav1.ConditionFalse, joczboxv1alpha1.ReasonPublishInProgress,
		fmt.Sprintf("retrying publish %q", current.Request), generation)
}

// publishRequestFor returns the publish request for a workspace. Interactive
// workspaces read the annotation; a task derives its own request once a run has
// produced a commit, so no manual annotation is needed.
func publishRequestFor(workspace *joczboxv1alpha1.Workspace) (string, bool) {
	switch effectiveMode(workspace) {
	case joczboxv1alpha1.WorkspaceModeInteractive:
		value := strings.TrimSpace(workspace.Annotations[joczboxv1alpha1.AnnotationPublish])
		return value, value != ""
	case joczboxv1alpha1.WorkspaceModeTask:
		status := workspace.Status.Task
		if status == nil || status.Commit == "" {
			return "", false
		}
		// A finished run publishes; a refusal is retryable, so the request is
		// still derivable from the commit it produced.
		switch status.Phase {
		case joczboxv1alpha1.TaskPhaseSucceeded:
		case joczboxv1alpha1.TaskPhaseFailed:
			if status.Reason != joczboxv1alpha1.ReasonPublishRefused {
				return "", false
			}
		default:
			return "", false
		}
		return fmt.Sprintf("%s:%s", workspace.Spec.Task.Repo, task.BranchFor(workspace.Spec.Task.Change)), true
	default:
		return "", false
	}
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
	applyTaskPublishOutcome(workspace, generation)
}

// applyTaskPublishOutcome reflects a publish outcome on a task workspace. A
// refusal is the task's failure — the run is finished and its output cannot be
// delivered — and the agent is never re-run for it. A later successful retry
// restores Succeeded, because the work did land.
func applyTaskPublishOutcome(workspace *joczboxv1alpha1.Workspace, generation int64) {
	if effectiveMode(workspace) != joczboxv1alpha1.WorkspaceModeTask {
		return
	}
	status := workspace.Status.Task
	publishStatus := workspace.Status.Publish
	if status == nil || publishStatus == nil {
		return
	}
	switch publishStatus.Phase {
	case publishPhaseRefused:
		if status.Phase != joczboxv1alpha1.TaskPhaseSucceeded {
			return
		}
		now := metav1.Now()
		status.Phase = joczboxv1alpha1.TaskPhaseFailed
		status.Reason = joczboxv1alpha1.ReasonPublishRefused
		status.FinishedAt = &now
		status.Message = task.Message(publishStatus.Message)
		SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionTaskFailed,
			metav1.ConditionFalse, joczboxv1alpha1.ReasonPublishRefused, status.Message, generation)
		// The attempt no longer reads as a success: the work exists but was not
		// delivered, and status.task.commit still names it.
		SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionTaskSucceeded,
			metav1.ConditionFalse, joczboxv1alpha1.ReasonPublishRefused,
			"the commit was not published", generation)
	case publishPhaseSucceeded:
		if status.Phase != joczboxv1alpha1.TaskPhaseFailed || status.Reason != joczboxv1alpha1.ReasonPublishRefused {
			return
		}
		status.Phase = joczboxv1alpha1.TaskPhaseSucceeded
		status.Reason = string(joczboxv1alpha1.TaskPhaseSucceeded)
		status.Message = fmt.Sprintf("committed %s on %s", status.Commit, task.BranchFor(workspace.Spec.Task.Change))
		SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionTaskSucceeded,
			metav1.ConditionTrue, string(joczboxv1alpha1.TaskPhaseSucceeded), status.Message, generation)
	}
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
func publishJobName(workspace *joczboxv1alpha1.Workspace, value, retry string) string {
	return fmt.Sprintf("%s-publish-%s", workspace.Name, publishRequestHash(value + "\x00" + retry)[:8])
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
