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
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	joczboxv1alpha1 "github.com/joczbox/joczbox-operator/api/v1alpha1"
)

const (
	// DefaultRuntimeSecret / DefaultGitHubSecret / DefaultPolicyProfile are the
	// names used when the spec does not override them.
	DefaultRuntimeSecret = "joczbox-runtime"
	DefaultGitHubSecret  = "joczbox-gh"
	DefaultPolicyProfile = "joczbox-sandbox-policy"

	keyServerPassword = "OPENCODE_SERVER_PASSWORD"
	keyGitHubToken    = "GH_TOKEN"
	keyForgejoToken   = "FORGEJO_TOKEN"
	keyPairURL        = "OPENCODE_PAIR_URL"
	keyWebOrigin      = "OPENCODE_WEB_ORIGIN"
)

func runtimeSecretName(workspace *joczboxv1alpha1.Workspace) string {
	if name := workspace.Spec.Secrets.Runtime; name != "" {
		return name
	}
	return DefaultRuntimeSecret
}

func githubSecretName(workspace *joczboxv1alpha1.Workspace) string {
	if name := workspace.Spec.Secrets.GitHub; name != "" {
		return name
	}
	return DefaultGitHubSecret
}

// forgejoSecretName returns the Secret holding FORGEJO_TOKEN. Empty means the
// workspace does not use the in-cluster forge.
func forgejoSecretName(workspace *joczboxv1alpha1.Workspace) string {
	return workspace.Spec.Secrets.Forgejo
}

// ensureRuntimePassword returns the OpenCode password, creating the Secret with
// a generated value when it is absent, and completing it when the key is
// missing. It never rotates an existing value.
func (r *WorkspaceReconciler) ensureRuntimePassword(ctx context.Context, workspace *joczboxv1alpha1.Workspace) (string, error) {
	name := runtimeSecretName(workspace)
	key := types.NamespacedName{Namespace: workspace.Namespace, Name: name}

	secret := &corev1.Secret{}
	if err := r.Get(ctx, key, secret); err != nil {
		if !apierrors.IsNotFound(err) {
			return "", NewTransientErrorWithCause(joczboxv1alpha1.ReasonReadFailed, err,
				"read runtime secret %s", name)
		}
		password, genErr := generatePassword()
		if genErr != nil {
			return "", NewTransientErrorWithCause(joczboxv1alpha1.ReasonReadFailed, genErr,
				"generate runtime password")
		}
		secret = &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{
				Name:      name,
				Namespace: workspace.Namespace,
				Labels: map[string]string{
					"app.kubernetes.io/managed-by": "joczbox-operator",
					"app.kubernetes.io/part-of":    "joczbox",
				},
			},
			Type: corev1.SecretTypeOpaque,
			Data: map[string][]byte{keyServerPassword: []byte(password)},
		}
		if err := r.Create(ctx, secret); err != nil {
			return "", NewTransientErrorWithCause(joczboxv1alpha1.ReasonReadFailed, err,
				"create runtime secret %s", name)
		}
		return password, nil
	}

	if stored, err := normalizeCredential(workspace.Namespace+"/"+name, keyServerPassword,
		string(secret.Data[keyServerPassword])); err != nil {
		return "", err
	} else if stored != "" {
		return stored, nil
	}

	password, err := generatePassword()
	if err != nil {
		return "", NewTransientErrorWithCause(joczboxv1alpha1.ReasonReadFailed, err,
			"generate runtime password")
	}
	if secret.Data == nil {
		secret.Data = map[string][]byte{}
	}
	secret.Data[keyServerPassword] = []byte(password)
	if err := r.Update(ctx, secret); err != nil {
		return "", NewTransientErrorWithCause(joczboxv1alpha1.ReasonReadFailed, err,
			"update runtime secret %s", name)
	}
	return password, nil
}

// buildEnvironment assembles the values a sandbox receives at creation. The
// runtime password is required; the GitHub token is optional.
func (r *WorkspaceReconciler) buildEnvironment(ctx context.Context, workspace *joczboxv1alpha1.Workspace, pairURL, webOrigin string) (map[string]string, error) {
	password, err := r.ensureRuntimePassword(ctx, workspace)
	if err != nil {
		return nil, err
	}
	environment := map[string]string{keyServerPassword: password}
	if pairURL != "" {
		environment[keyPairURL] = pairURL
	}
	if webOrigin != "" {
		environment[keyWebOrigin] = webOrigin
	}

	name := githubSecretName(workspace)
	secret := &corev1.Secret{}
	switch err := r.Get(ctx, types.NamespacedName{Namespace: workspace.Namespace, Name: name}, secret); {
	case err == nil:
		token, normErr := normalizeCredential(workspace.Namespace+"/"+name, keyGitHubToken,
			string(secret.Data[keyGitHubToken]))
		if normErr != nil {
			return nil, normErr
		}
		if token != "" {
			environment[keyGitHubToken] = token
		}
	case apierrors.IsNotFound(err):
		// Optional: a workspace can run without a GitHub token.
	default:
		return nil, NewTransientErrorWithCause(joczboxv1alpha1.ReasonReadFailed, err,
			"read GitHub secret %s", name)
	}

	if name := forgejoSecretName(workspace); name != "" {
		forgejo := &corev1.Secret{}
		switch err := r.Get(ctx, types.NamespacedName{Namespace: workspace.Namespace, Name: name}, forgejo); {
		case err == nil:
			token, normErr := normalizeCredential(workspace.Namespace+"/"+name, keyForgejoToken,
				string(forgejo.Data[keyForgejoToken]))
			if normErr != nil {
				return nil, normErr
			}
			if token != "" {
				environment[keyForgejoToken] = token
			}
		case apierrors.IsNotFound(err):
			// Optional: a workspace can run without the in-cluster forge.
		default:
			return nil, NewTransientErrorWithCause(joczboxv1alpha1.ReasonReadFailed, err,
				"read Forgejo secret %s", name)
		}
	}
	return environment, nil
}

// normalizeCredential trims a Secret value and refuses one that still spans
// lines. The gateway rejects environment values containing CR/LF, and a trailing
// newline from `--from-file` is a common mistake; trimming fixes the common case
// and the explicit error names the Secret and key without printing the value.
func normalizeCredential(namespacedName, key, value string) (string, error) {
	trimmed := strings.TrimSpace(value)
	if strings.ContainsAny(trimmed, "\r\n") {
		return "", NewValidationError(joczboxv1alpha1.ReasonValidationFailed,
			"credential Secret %s has a %s value that spans multiple lines", namespacedName, key)
	}
	return trimmed, nil
}

// generatePassword returns a 32-byte URL-safe random password.
func generatePassword() (string, error) {
	buffer := make([]byte, 32)
	if _, err := rand.Read(buffer); err != nil {
		return "", fmt.Errorf("rand: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buffer), nil
}
