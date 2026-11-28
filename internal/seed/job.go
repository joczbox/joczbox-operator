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

package seed

import (
	"encoding/json"
	"fmt"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	joczboxv1alpha1 "github.com/joczbox/joczbox-operator/api/v1alpha1"
)

const (
	// DefaultServiceAccount runs the seed Job.
	DefaultServiceAccount = "joczbox-seed"
	// DefaultCredentialSecret is read for read-only forge access.
	DefaultCredentialSecret = "joczbox-gh"
	// DefaultResultPath is where the Job writes its result JSON.
	DefaultResultPath = "/workspace/seed-result.json"
	// DefaultDeadlineSeconds bounds a seed.
	DefaultDeadlineSeconds int64 = 600
	// DefaultTTLSeconds lets a finished Job be collected.
	DefaultTTLSeconds int32 = 3600
)

// BuildJob renders the seed Job for a workspace.
func BuildJob(workspace *joczboxv1alpha1.Workspace, spec JobSpec) (*batchv1.Job, error) {
	if spec.Name == "" || spec.Org == "" || spec.Image == "" || len(spec.Repos) == 0 {
		return nil, fmt.Errorf("seed job spec is incomplete: name, org, image and at least one repo are required")
	}
	if spec.ServiceAccount == "" {
		spec.ServiceAccount = DefaultServiceAccount
	}
	if spec.CredentialSecret == "" {
		spec.CredentialSecret = DefaultCredentialSecret
	}
	if spec.ResultPath == "" {
		spec.ResultPath = DefaultResultPath
	}
	if spec.ActiveDeadlineSeconds <= 0 {
		spec.ActiveDeadlineSeconds = DefaultDeadlineSeconds
	}
	if spec.TTLSecondsAfterFinished <= 0 {
		spec.TTLSecondsAfterFinished = DefaultTTLSeconds
	}

	repos, err := json.Marshal(spec.Repos)
	if err != nil {
		return nil, fmt.Errorf("encode seed repos: %w", err)
	}

	labels := map[string]string{
		"app.kubernetes.io/managed-by": "joczbox-operator",
		"app.kubernetes.io/part-of":    "joczbox",
		"joczbox.kieley.io/workspace":  workspace.Name,
	}

	env := []corev1.EnvVar{
		{Name: "ORG", Value: spec.Org},
		{Name: "SANDBOX", Value: spec.Sandbox},
		{Name: "WORKSPACE", Value: spec.Workspace},
		{Name: "REPOS", Value: string(repos)},
		{Name: "GATEWAY_ENDPOINT", Value: spec.GatewayEndpoint},
		{Name: "RESULT_PATH", Value: spec.ResultPath},
		{
			Name: "GH_TOKEN",
			ValueFrom: &corev1.EnvVarSource{
				SecretKeyRef: &corev1.SecretKeySelector{
					LocalObjectReference: corev1.LocalObjectReference{Name: spec.CredentialSecret},
					Key:                  "GH_TOKEN",
				},
			},
		},
	}

	backoff := spec.BackoffLimit
	deadline := spec.ActiveDeadlineSeconds
	ttl := spec.TTLSecondsAfterFinished

	job := &batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{
			Name:      spec.Name,
			Namespace: workspace.Namespace,
			Labels:    labels,
		},
		Spec: batchv1.JobSpec{
			BackoffLimit:            &backoff,
			ActiveDeadlineSeconds:   &deadline,
			TTLSecondsAfterFinished: &ttl,
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: labels},
				Spec: corev1.PodSpec{
					RestartPolicy:      corev1.RestartPolicyNever,
					ServiceAccountName: spec.ServiceAccount,
					SecurityContext: &corev1.PodSecurityContext{
						RunAsNonRoot: func() *bool { v := true; return &v }(),
						SeccompProfile: &corev1.SeccompProfile{
							Type: corev1.SeccompProfileTypeRuntimeDefault,
						},
					},
					Containers: []corev1.Container{{
						Name:                     "seed",
						Image:                    spec.Image,
						ImagePullPolicy:          corev1.PullIfNotPresent,
						Env:                      env,
						TerminationMessagePath:   "/dev/termination-log",
						TerminationMessagePolicy: corev1.TerminationMessageFallbackToLogsOnError,
						SecurityContext: &corev1.SecurityContext{
							AllowPrivilegeEscalation: func() *bool { v := false; return &v }(),
							ReadOnlyRootFilesystem:   func() *bool { v := true; return &v }(),
							Capabilities: &corev1.Capabilities{
								Drop: []corev1.Capability{"ALL"},
							},
						},
						VolumeMounts: []corev1.VolumeMount{
							{Name: "workspace", MountPath: "/workspace"},
							{Name: "tmp", MountPath: "/tmp"},
						},
					}},
					Volumes: []corev1.Volume{
						{Name: "workspace", VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}},
						{Name: "tmp", VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}},
					},
				},
			},
		},
	}
	job.OwnerReferences = []metav1.OwnerReference{
		*metav1.NewControllerRef(workspace, joczboxv1alpha1.GroupVersion.WithKind("Workspace")),
	}
	return job, nil
}
