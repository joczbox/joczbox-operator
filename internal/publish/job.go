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
	"net/url"
	"strings"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	joczboxv1alpha1 "github.com/joczbox/joczbox-operator/api/v1alpha1"
)

const (
	// DefaultServiceAccount runs the publish Job.
	DefaultServiceAccount = "joczbox-publish"
	// DefaultPushSecret holds the Forgejo write credential (key FORGEJO_TOKEN).
	DefaultPushSecret = "joczbox-forgejo"
	// DefaultOIDCSecret supplies the operator's client credentials so the Job
	// can mint an OpenShell CLI token and download through the gateway.
	DefaultOIDCSecret = "joczbox-operator-oidc"
	// DefaultGatewayName is the CLI gateway name the token bundle is written
	// under. The endpoint is passed explicitly as well.
	DefaultGatewayName = "okd"
	// DefaultForgeURL and DefaultForgeAPIURL target the in-cluster Forgejo.
	DefaultForgeURL    = "https://forgejo.example.com"
	DefaultForgeAPIURL = "https://forgejo.example.com/api/v1"
	// DefaultResultPath is where the Job writes its result JSON.
	DefaultResultPath = "/workspace/publish-result.json"
	// DefaultDeadlineSeconds bounds a publish.
	DefaultDeadlineSeconds int64 = 600
	// DefaultTTLSeconds lets a finished Job be collected.
	DefaultTTLSeconds int32 = 3600
	// DefaultCommand is the publish entrypoint in the Job image.
	DefaultCommand = "/usr/local/share/joczbox-publish/publish.sh"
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
	if spec.PushSandbox == "" && spec.PushSecret == "" {
		spec.PushSecret = DefaultPushSecret
	}
	if spec.OIDCSecret == "" {
		spec.OIDCSecret = DefaultOIDCSecret
	}
	if spec.GatewayName == "" {
		spec.GatewayName = DefaultGatewayName
	}
	if spec.ForgeURL == "" {
		spec.ForgeURL = DefaultForgeURL
	}
	if spec.ForgeAPIURL == "" {
		spec.ForgeAPIURL = DefaultForgeAPIURL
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
		// A label value is limited to 63 bytes. The request hash is 64 hex
		// characters, so truncate defensively here as well as at the caller.
		request := spec.RequestHash
		if len(request) > 63 {
			request = request[:63]
		}
		labels[LabelPublishRequest] = request
	}

	env := []corev1.EnvVar{
		{Name: "REPO", Value: spec.Repo},
		{Name: "BRANCH", Value: spec.Branch},
		{Name: "BASE", Value: spec.Base},
		{Name: "ORG", Value: spec.Org},
		{Name: "OWNER", Value: spec.Owner},
		{Name: "SANDBOX", Value: spec.Sandbox},
		{Name: "WORKSPACE", Value: spec.Workspace},
		{Name: "GATEWAY_NAME", Value: spec.GatewayName},
		{Name: "GATEWAY_ENDPOINT", Value: spec.GatewayEndpoint},
		{Name: "FORGE_URL", Value: spec.ForgeURL},
		{Name: "FORGE_API_URL", Value: spec.ForgeAPIURL},
		{Name: "RESULT_PATH", Value: spec.ResultPath},
	}
	if spec.PushSandbox != "" {
		// The push runs in the provider sandbox; the Job never sees the
		// credential and only uploads a validated bundle.
		env = append(env,
			corev1.EnvVar{Name: "PUSH_SANDBOX", Value: spec.PushSandbox},
			corev1.EnvVar{Name: "PUSH_TOKEN_SOURCE", Value: "provider"},
		)
	} else {
		env = append(env,
			corev1.EnvVar{Name: "PUSH_TOKEN_SOURCE", Value: "secret"},
			corev1.EnvVar{
				Name: "PUSH_TOKEN",
				ValueFrom: &corev1.EnvVarSource{
					SecretKeyRef: &corev1.SecretKeySelector{
						LocalObjectReference: corev1.LocalObjectReference{Name: spec.PushSecret},
						Key:                  "FORGEJO_TOKEN",
					},
				},
			},
		)
	}
	env = append(env, oidcEnvironment(spec.OIDCSecret)...)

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
						Command:                  []string{DefaultCommand},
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
	owner := metav1.NewControllerRef(workspace, joczboxv1alpha1.GroupVersion.WithKind("Workspace"))
	// BlockOwnerDeletion needs update on the owner's finalizers; the Job runs
	// with a least-privilege Role, and ordinary owner-reference GC is enough.
	owner.BlockOwnerDeletion = nil
	job.OwnerReferences = []metav1.OwnerReference{*owner}
	return job, nil
}

// APIURL derives the Forgejo REST base from a clone base. The clone base may
// carry a path prefix (https://host/forgejo); the API is served from the host
// root (https://host/api/v1).
func APIURL(forgeURL string) string {
	parsed, err := url.Parse(strings.TrimSpace(forgeURL))
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return DefaultForgeAPIURL
	}
	return parsed.Scheme + "://" + parsed.Host + "/api/v1"
}

// oidcEnvironment exposes the operator's client credentials to the Job. The
// script mints a short-lived gateway token from them; the values are never
// written to the result, the logs or the status.
func oidcEnvironment(secret string) []corev1.EnvVar {
	optional := true
	entries := []struct {
		env string
		key string
		opt *bool
	}{
		{"OIDC_ISSUER", "issuer", nil},
		{"OIDC_CLIENT_ID", "client-id", nil},
		{"OIDC_CLIENT_SECRET", "client-secret", nil},
		{"OIDC_AUDIENCE", "audience", nil},
		{"OIDC_TOKEN_ENDPOINT", "token-endpoint", &optional},
	}
	env := make([]corev1.EnvVar, 0, len(entries))
	for _, entry := range entries {
		env = append(env, corev1.EnvVar{
			Name: entry.env,
			ValueFrom: &corev1.EnvVarSource{
				SecretKeyRef: &corev1.SecretKeySelector{
					LocalObjectReference: corev1.LocalObjectReference{Name: secret},
					Key:                  entry.key,
					Optional:             entry.opt,
				},
			},
		})
	}
	return env
}
