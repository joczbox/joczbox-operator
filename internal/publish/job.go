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

package publish

import (
	"fmt"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	joczboxv1alpha1 "github.com/joczbox/joczbox-operator/api/v1alpha1"
)

const (
	// DefaultServiceAccount runs the publish Job.
	DefaultServiceAccount = "joczbox-publish"
	// DefaultPushSecret holds the write credential (key GH_TOKEN).
	DefaultPushSecret = "joczbox-gh"
	// DefaultResultPath is where the Job writes its result JSON.
	DefaultResultPath = "/workspace/publish-result.json"
	// DefaultDeadlineSeconds bounds a publish.
	DefaultDeadlineSeconds int64 = 600
	// DefaultTTLSeconds lets a finished Job be collected.
	DefaultTTLSeconds int32 = 3600
	// LabelWorkspace and LabelPublishRequest identify the Job.
	LabelWorkspace      = "joczbox.kieley.io/workspace"
	LabelPublishRequest = "joczbox.kieley.io/publish-request"
)

// BuildJob renders the publish Job for a workspace. It returns an error rather
// than a partial Job when the inputs a push needs are missing.
func BuildJob(workspace *joczboxv1alpha1.Workspace, spec JobSpec) (*batchv1.Job, error) {
	if spec.Name == "" || spec.Repo == "" || spec.Branch == "" || spec.Image == "" {
		return nil, fmt.Errorf("publish job spec is incomplete: name, repo, branch and image are required")
	}
	if spec.ServiceAccount == "" {
		spec.ServiceAccount = DefaultServiceAccount
	}
	if spec.PushSecret == "" {
		spec.PushSecret = DefaultPushSecret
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

	labels := map[string]string{
		"app.kubernetes.io/managed-by": "joczbox-operator",
		"app.kubernetes.io/part-of":    "joczbox",
		LabelWorkspace:                 workspace.Name,
	}
	if spec.RequestHash != "" {
		labels[LabelPublishRequest] = spec.RequestHash
	}

	env := []corev1.EnvVar{
		{Name: "REPO", Value: spec.Repo},
		{Name: "BRANCH", Value: spec.Branch},
		{Name: "BASE", Value: spec.Base},
		{Name: "ORG", Value: spec.Org},
		{Name: "SANDBOX", Value: spec.Sandbox},
		{Name: "WORKSPACE", Value: spec.Workspace},
		{Name: "GATEWAY_ENDPOINT", Value: spec.GatewayEndpoint},
		{Name: "RESULT_PATH", Value: spec.ResultPath},
		{Name: "PUSH_TOKEN_SOURCE", Value: "secret"},
		{
			Name: "PUSH_TOKEN",
			ValueFrom: &corev1.EnvVarSource{
				SecretKeyRef: &corev1.SecretKeySelector{
					LocalObjectReference: corev1.LocalObjectReference{Name: spec.PushSecret},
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
						Name:                     "publish",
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
