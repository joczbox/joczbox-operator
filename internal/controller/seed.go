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

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	joczboxv1alpha1 "github.com/joczbox/joczbox-operator/api/v1alpha1"
	"github.com/joczbox/joczbox-operator/internal/gateway"
	"github.com/joczbox/joczbox-operator/internal/hypershell"
	"github.com/joczbox/joczbox-operator/internal/seed"
)

// reconcileSeed materialises the declared repositories, layout and context once
// the sandbox is ready. It never blocks readiness or exposure: progress is
// observed on the resync, and a failed seed leaves the workspace usable with
// Seeded=False.
func (r *WorkspaceReconciler) reconcileSeed(ctx context.Context, workspace *joczboxv1alpha1.Workspace, sandbox gateway.Sandbox, record hypershell.Gateway, generation int64) {
	mode := workspace.Spec.Mode
	if mode == "" {
		mode = joczboxv1alpha1.WorkspaceModeInteractive
	}
	if mode != joczboxv1alpha1.WorkspaceModeInteractive && mode != joczboxv1alpha1.WorkspaceModeTask {
		return
	}
	if len(workspace.Spec.Seed.Repos) == 0 {
		SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionSeeded,
			metav1.ConditionTrue, joczboxv1alpha1.ReasonSeedSkipped, "no repositories declared", generation)
		return
	}
	if sandbox.Phase != sandboxPhaseReady {
		return
	}

	runner := r.seedRunner(workspace)
	if runner == nil {
		SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionSeeded,
			metav1.ConditionFalse, joczboxv1alpha1.ReasonSeedSkipped,
			"the seed runner is not configured (writes disabled)", generation)
		return
	}
	if strings.TrimSpace(r.JobImage) == "" {
		SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionSeeded,
			metav1.ConditionFalse, joczboxv1alpha1.ReasonSeedFailed,
			"no seed image is configured (--job-image)", generation)
		return
	}

	var recorded []joczboxv1alpha1.SeedRepoStatus
	if workspace.Status.Seed != nil {
		recorded = workspace.Status.Seed.Repos
	}
	plan := seed.PlanSeed(workspace.Spec.Org, workspace.Spec.Seed.ForgeURL, workspace.Spec.Seed.Owner, workspace.Spec.Seed.Repos, recorded, r.SourceRoot)
	if plan.Empty() {
		SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionSeeded,
			metav1.ConditionTrue, joczboxv1alpha1.ReasonSeedSkipped,
			"repositories are already at the declared revisions", generation)
		return
	}

	layout := seed.BuildLayout(workspace.Spec.Org, r.SourceRoot, r.WorktreeRoot)
	jobName := fmt.Sprintf("%s-seed-%s", workspace.Name, plan.Hash()[:8])
	phase, err := runner.Status(ctx, jobName)
	if errors.Is(err, seed.ErrNotFound) {
		spec := seed.JobSpec{
			Name:               jobName,
			Org:                workspace.Spec.Org,
			Sandbox:            sandbox.Name,
			Workspace:          workspace.Name,
			Repos:              plan.RepoSpecs(),
			Image:              r.JobImage,
			GatewayName:        record.Name,
			GatewayEndpoint:    record.Endpoint,
			OpenShellWorkspace: r.openshellWorkspace(),
		}
		if _, err := runner.Create(ctx, spec); err != nil {
			SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionSeeded,
				metav1.ConditionFalse, joczboxv1alpha1.ReasonSeedFailed,
				fmt.Sprintf("create seed job %s: %v", jobName, err), generation)
			observeSeed("failed")
			return
		}
		logf.FromContext(ctx).Info("seed job created", "job", jobName, "repos", len(spec.Repos))
		SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionSeeded,
			metav1.ConditionFalse, joczboxv1alpha1.ReasonSeedInProgress,
			fmt.Sprintf("seed job %s started", jobName), generation)
		return
	}
	if err != nil {
		SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionSeeded,
			metav1.ConditionFalse, joczboxv1alpha1.ReasonSeedFailed,
			fmt.Sprintf("read seed job %s: %v", jobName, err), generation)
		observeSeed("failed")
		return
	}

	switch phase {
	case seed.PhaseSucceeded:
		result, err := runner.Result(ctx, jobName)
		if err != nil {
			SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionSeeded,
				metav1.ConditionFalse, joczboxv1alpha1.ReasonSeedFailed,
				fmt.Sprintf("read seed result: %v", err), generation)
			observeSeed("failed")
			return
		}
		r.applySeedResult(workspace, result, layout, generation)
	case seed.PhaseFailed:
		SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionSeeded,
			metav1.ConditionFalse, joczboxv1alpha1.ReasonSeedFailed,
			fmt.Sprintf("seed job %s failed", jobName), generation)
		observeSeed("failed")
	default:
		SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionSeeded,
			metav1.ConditionFalse, joczboxv1alpha1.ReasonSeedInProgress,
			fmt.Sprintf("seed job %s is %s", jobName, strings.ToLower(firstNonEmpty(string(phase), "pending"))), generation)
	}
}

// applySeedResult records the per-repository outcome and the layout hash.
func (r *WorkspaceReconciler) applySeedResult(workspace *joczboxv1alpha1.Workspace, result seed.Result, layout seed.Layout, generation int64) {
	now := metav1.Now()
	record := &joczboxv1alpha1.SeedStatus{
		ObservedGeneration: generation,
		LayoutHash:         layout.Hash(),
		FinishedAt:         &now,
	}
	failed := make([]string, 0)
	for _, repo := range result.Repos {
		// Record the revision the spec asked for, not only the commit that was
		// materialised. PlanSeed compares the two; omitting the request makes a
		// successful seed look stale on the next reconcile.
		requested := repo.Revision
		for _, declared := range workspace.Spec.Seed.Repos {
			if declared.Name == repo.Name {
				requested = declared.Revision
				break
			}
		}
		record.Repos = append(record.Repos, joczboxv1alpha1.SeedRepoStatus{
			Name:              repo.Name,
			RequestedRevision: requested,
			Revision:          repo.Revision,
			DefaultBranch:     repo.DefaultBranch,
			Result:            repo.Result,
			Message:           repo.Message,
		})
		if repo.Result == seed.RepoFailed {
			failed = append(failed, repo.Name)
		}
	}
	workspace.Status.Seed = record

	if len(failed) > 0 {
		SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionSeeded,
			metav1.ConditionFalse, joczboxv1alpha1.ReasonSeedPartial,
			fmt.Sprintf("seed failed for %s", strings.Join(failed, ", ")), generation)
		observeSeed("partial")
		return
	}
	SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionSeeded,
		metav1.ConditionTrue, joczboxv1alpha1.ReasonSeeded,
		fmt.Sprintf("repositories and layout are present at %s", layout.ProjectPath()), generation)
	observeSeed("seeded")
}
