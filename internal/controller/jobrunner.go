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
	"encoding/json"
	"fmt"
	"sort"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	joczboxv1alpha1 "github.com/joczbox/joczbox-operator/api/v1alpha1"
	"github.com/joczbox/joczbox-operator/internal/publish"
	"github.com/joczbox/joczbox-operator/internal/seed"
)

// jobPhase maps a Job's status to the lifecycle the operator reports.
func jobPhase(job *batchv1.Job) string {
	for _, condition := range job.Status.Conditions {
		if condition.Status != corev1.ConditionTrue {
			continue
		}
		switch condition.Type {
		case batchv1.JobComplete:
			return "Succeeded"
		case batchv1.JobFailed:
			return "Failed"
		}
	}
	if job.Status.Active > 0 {
		return "Running"
	}
	return "Pending"
}

// jobResultMessage returns the terminated container's message: the result JSON
// is small and the termination message is the only channel an emptyDir cannot
// lose when the pod exits.
func jobResultMessage(ctx context.Context, c client.Client, namespace, jobName string) ([]byte, error) {
	var pods corev1.PodList
	if err := c.List(ctx, &pods, client.InNamespace(namespace), client.MatchingLabels{"job-name": jobName}); err != nil {
		return nil, err
	}
	sort.Slice(pods.Items, func(i, j int) bool {
		return pods.Items[i].CreationTimestamp.After(pods.Items[j].CreationTimestamp.Time)
	})
	for _, pod := range pods.Items {
		for _, status := range pod.Status.ContainerStatuses {
			if terminated := status.State.Terminated; terminated != nil && terminated.Message != "" {
				return []byte(terminated.Message), nil
			}
			if terminated := status.LastTerminationState.Terminated; terminated != nil && terminated.Message != "" {
				return []byte(terminated.Message), nil
			}
		}
	}
	return nil, fmt.Errorf("job %q has no terminated container message", jobName)
}

// seedJobRunner adapts controller-runtime to the seed Runner.
type seedJobRunner struct {
	c         client.Client
	workspace *joczboxv1alpha1.Workspace
}

func (r *seedJobRunner) Create(ctx context.Context, spec seed.JobSpec) (string, error) {
	job, err := seed.BuildJob(r.workspace, spec)
	if err != nil {
		return "", err
	}
	if err := r.c.Create(ctx, job); err != nil && !apierrors.IsAlreadyExists(err) {
		return "", err
	}
	return job.Name, nil
}

func (r *seedJobRunner) Status(ctx context.Context, name string) (seed.Phase, error) {
	job := &batchv1.Job{}
	if err := r.c.Get(ctx, client.ObjectKey{Namespace: r.workspace.Namespace, Name: name}, job); err != nil {
		if apierrors.IsNotFound(err) {
			return "", seed.ErrNotFound
		}
		return "", err
	}
	return seed.Phase(jobPhase(job)), nil
}

func (r *seedJobRunner) Result(ctx context.Context, name string) (seed.Result, error) {
	message, err := jobResultMessage(ctx, r.c, r.workspace.Namespace, name)
	if err != nil {
		return seed.Result{}, err
	}
	var result seed.Result
	if err := json.Unmarshal(message, &result); err != nil {
		return seed.Result{}, fmt.Errorf("seed result is not JSON: %w", err)
	}
	if result.Schema != seed.Schema {
		return seed.Result{}, fmt.Errorf("seed result schema is %q, want %q", result.Schema, seed.Schema)
	}
	return result, nil
}

func (r *seedJobRunner) Delete(ctx context.Context, name string) error {
	err := r.c.Delete(ctx, &batchv1.Job{ObjectMeta: metav1.ObjectMeta{Namespace: r.workspace.Namespace, Name: name}})
	if err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	return nil
}

// publishJobRunner adapts controller-runtime to the publish Runner.
type publishJobRunner struct {
	c         client.Client
	workspace *joczboxv1alpha1.Workspace
}

func (r *publishJobRunner) Create(ctx context.Context, spec publish.JobSpec) (string, error) {
	job, err := publish.BuildJob(r.workspace, spec)
	if err != nil {
		return "", err
	}
	if err := r.c.Create(ctx, job); err != nil && !apierrors.IsAlreadyExists(err) {
		return "", err
	}
	return job.Name, nil
}

func (r *publishJobRunner) Status(ctx context.Context, name string) (publish.Phase, error) {
	job := &batchv1.Job{}
	if err := r.c.Get(ctx, client.ObjectKey{Namespace: r.workspace.Namespace, Name: name}, job); err != nil {
		if apierrors.IsNotFound(err) {
			return "", publish.ErrNotFound
		}
		return "", err
	}
	return publish.Phase(jobPhase(job)), nil
}

func (r *publishJobRunner) Result(ctx context.Context, name string) (publish.Result, error) {
	message, err := jobResultMessage(ctx, r.c, r.workspace.Namespace, name)
	if err != nil {
		return publish.Result{}, err
	}
	var result publish.Result
	if err := json.Unmarshal(message, &result); err != nil {
		return publish.Result{}, fmt.Errorf("publish result is not JSON: %w", err)
	}
	if result.Schema != publish.Schema {
		return publish.Result{}, fmt.Errorf("publish result schema is %q, want %q", result.Schema, publish.Schema)
	}
	return result, nil
}

func (r *publishJobRunner) Delete(ctx context.Context, name string) error {
	err := r.c.Delete(ctx, &batchv1.Job{ObjectMeta: metav1.ObjectMeta{Namespace: r.workspace.Namespace, Name: name}})
	if err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	return nil
}

func (r *WorkspaceReconciler) seedRunner(workspace *joczboxv1alpha1.Workspace) seed.Runner {
	if r.SeedRunner != nil {
		return r.SeedRunner
	}
	if r.Client == nil {
		return nil
	}
	return &seedJobRunner{c: r.Client, workspace: workspace}
}
