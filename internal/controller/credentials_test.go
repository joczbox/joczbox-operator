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
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	joczboxv1alpha1 "github.com/joczbox/joczbox-operator/api/v1alpha1"
	"github.com/joczbox/joczbox-operator/internal/hypershell"
)

func writeScheme(t *testing.T) *runtime.Scheme {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatalf("core scheme: %v", err)
	}
	if err := rbacv1.AddToScheme(scheme); err != nil {
		t.Fatalf("rbac scheme: %v", err)
	}
	if err := joczboxv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatalf("joczbox scheme: %v", err)
	}
	return scheme
}

func testWorkspace() *joczboxv1alpha1.Workspace {
	return &joczboxv1alpha1.Workspace{
		ObjectMeta: metav1.ObjectMeta{Name: "acme", Namespace: "joczbox"},
		Spec:       joczboxv1alpha1.WorkspaceSpec{Org: "github.com/acme"},
	}
}

func TestEnsureRuntimePasswordCreatesOnce(t *testing.T) {
	scheme := writeScheme(t)
	writer := fake.NewClientBuilder().WithScheme(scheme).Build()
	reconciler := NewWorkspaceReconciler(writer, scheme)
	workspace := testWorkspace()

	first, err := reconciler.ensureRuntimePassword(context.Background(), workspace)
	if err != nil {
		t.Fatalf("first ensure: %v", err)
	}
	if len(first) < 32 {
		t.Fatalf("generated password is too short: %d", len(first))
	}

	second, err := reconciler.ensureRuntimePassword(context.Background(), workspace)
	if err != nil {
		t.Fatalf("second ensure: %v", err)
	}
	if second != first {
		t.Fatal("the password rotated on a second ensure")
	}

	secret := &corev1.Secret{}
	if err := writer.Get(context.Background(), types.NamespacedName{Namespace: "joczbox", Name: DefaultRuntimeSecret}, secret); err != nil {
		t.Fatalf("secret: %v", err)
	}
	if string(secret.Data[keyServerPassword]) != first {
		t.Fatal("the secret does not hold the returned password")
	}
}

func TestEnsureRuntimePasswordCompletesMissingKey(t *testing.T) {
	scheme := writeScheme(t)
	existing := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: DefaultRuntimeSecret, Namespace: "joczbox"},
		Data:       map[string][]byte{"OTHER": []byte("kept")},
	}
	writer := fake.NewClientBuilder().WithScheme(scheme).WithObjects(existing).Build()
	reconciler := NewWorkspaceReconciler(writer, scheme)

	password, err := reconciler.ensureRuntimePassword(context.Background(), testWorkspace())
	if err != nil {
		t.Fatalf("ensure: %v", err)
	}
	secret := &corev1.Secret{}
	if err := writer.Get(context.Background(), types.NamespacedName{Namespace: "joczbox", Name: DefaultRuntimeSecret}, secret); err != nil {
		t.Fatalf("secret: %v", err)
	}
	if string(secret.Data[keyServerPassword]) != password {
		t.Fatal("password not written")
	}
	if string(secret.Data["OTHER"]) != "kept" {
		t.Fatal("an unrelated key was lost")
	}
}

func TestBuildEnvironment(t *testing.T) {
	scheme := writeScheme(t)
	github := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: DefaultGitHubSecret, Namespace: "joczbox"},
		Data:       map[string][]byte{keyGitHubToken: []byte("gh-token")},
	}
	writer := fake.NewClientBuilder().WithScheme(scheme).WithObjects(github).Build()
	reconciler := NewWorkspaceReconciler(writer, scheme)

	environment, err := reconciler.buildEnvironment(context.Background(), testWorkspace(),
		"https://default--acme--svc.example/", "https://default--acme--web.example")
	if err != nil {
		t.Fatalf("buildEnvironment: %v", err)
	}
	if environment[keyGitHubToken] != "gh-token" {
		t.Fatal("GitHub token missing")
	}
	if environment[keyPairURL] != "https://default--acme--svc.example/" || environment[keyWebOrigin] == "" {
		t.Fatalf("pair URL or web origin missing: %v", environment)
	}
	if environment[keyServerPassword] == "" {
		t.Fatal("runtime password missing")
	}
	for key, value := range environment {
		if key == keyServerPassword || key == keyGitHubToken {
			continue
		}
		if strings.Contains(value, "gh-token") {
			t.Fatalf("credential leaked into %s", key)
		}
	}
}

func TestEnsureImagePull(t *testing.T) {
	scheme := writeScheme(t)
	writer := fake.NewClientBuilder().WithScheme(scheme).Build()
	reconciler := NewWorkspaceReconciler(writer, scheme)
	workspace := testWorkspace()
	record := hypershell.Gateway{Name: "example-gateway", Namespace: "openshell-abc"}

	if err := reconciler.ensureImagePull(context.Background(), workspace, record); err != nil {
		t.Fatalf("ensureImagePull: %v", err)
	}

	binding := &rbacv1.RoleBinding{}
	key := types.NamespacedName{Namespace: "joczbox", Name: "acme-image-puller"}
	if err := writer.Get(context.Background(), key, binding); err != nil {
		t.Fatalf("role binding: %v", err)
	}
	if binding.RoleRef.Kind != "ClusterRole" || binding.RoleRef.Name != "system:image-puller" {
		t.Fatalf("roleRef = %+v", binding.RoleRef)
	}
	if len(binding.Subjects) != 1 || binding.Subjects[0].Namespace != "openshell-abc-default" ||
		binding.Subjects[0].Name != "openshell-gateway-sandbox" {
		t.Fatalf("subjects = %+v", binding.Subjects)
	}

	// Idempotent.
	if err := reconciler.ensureImagePull(context.Background(), workspace, record); err != nil {
		t.Fatalf("second ensureImagePull: %v", err)
	}

	// Drift is repaired.
	binding.Subjects = []rbacv1.Subject{{Kind: "ServiceAccount", Name: "wrong", Namespace: "elsewhere"}}
	if err := writer.Update(context.Background(), binding); err != nil {
		t.Fatalf("drift update: %v", err)
	}
	if err := reconciler.ensureImagePull(context.Background(), workspace, record); err != nil {
		t.Fatalf("repair ensureImagePull: %v", err)
	}
	if err := writer.Get(context.Background(), key, binding); err != nil {
		t.Fatalf("role binding after repair: %v", err)
	}
	if binding.Subjects[0].Name != "openshell-gateway-sandbox" {
		t.Fatalf("subjects were not repaired: %+v", binding.Subjects)
	}
}

func TestBuildEnvironmentForgejo(t *testing.T) {
	scheme := writeScheme(t)
	forgejo := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "acme-forgejo", Namespace: "joczbox"},
		Data:       map[string][]byte{keyForgejoToken: []byte("forgejo-token")},
	}
	writer := fake.NewClientBuilder().WithScheme(scheme).WithObjects(forgejo).Build()
	reconciler := NewWorkspaceReconciler(writer, scheme)

	workspace := testWorkspace()
	workspace.Spec.Secrets.Forgejo = "acme-forgejo"
	environment, err := reconciler.buildEnvironment(context.Background(), workspace, "", "")
	if err != nil {
		t.Fatalf("buildEnvironment: %v", err)
	}
	if environment[keyForgejoToken] != "forgejo-token" {
		t.Fatal("Forgejo token missing")
	}
}

func TestBuildEnvironmentForgejoIsOptional(t *testing.T) {
	scheme := writeScheme(t)
	writer := fake.NewClientBuilder().WithScheme(scheme).Build()
	reconciler := NewWorkspaceReconciler(writer, scheme)

	// No declaration means no lookup.
	environment, err := reconciler.buildEnvironment(context.Background(), testWorkspace(), "", "")
	if err != nil {
		t.Fatalf("buildEnvironment: %v", err)
	}
	if _, ok := environment[keyForgejoToken]; ok {
		t.Fatal("an undeclared Forgejo secret must not produce a token entry")
	}

	// A declared but missing Secret is optional, like the GitHub one.
	workspace := testWorkspace()
	workspace.Spec.Secrets.Forgejo = "missing-forgejo"
	environment, err = reconciler.buildEnvironment(context.Background(), workspace, "", "")
	if err != nil {
		t.Fatalf("missing Forgejo secret must be optional: %v", err)
	}
	if _, ok := environment[keyForgejoToken]; ok {
		t.Fatal("a missing Forgejo secret must not produce a token entry")
	}
}

func TestBuildEnvironmentRejectsMultiLineForgejoToken(t *testing.T) {
	scheme := writeScheme(t)
	forgejo := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "acme-forgejo", Namespace: "joczbox"},
		Data:       map[string][]byte{keyForgejoToken: []byte("line1\nline2")},
	}
	writer := fake.NewClientBuilder().WithScheme(scheme).WithObjects(forgejo).Build()
	reconciler := NewWorkspaceReconciler(writer, scheme)
	workspace := testWorkspace()
	workspace.Spec.Secrets.Forgejo = "acme-forgejo"

	if _, err := reconciler.buildEnvironment(context.Background(), workspace, "", ""); err == nil {
		t.Fatal("a multi-line Forgejo token must be rejected")
	}
}

func TestBuildEnvironmentWithoutGitHubSecret(t *testing.T) {
	scheme := writeScheme(t)
	writer := fake.NewClientBuilder().WithScheme(scheme).Build()
	reconciler := NewWorkspaceReconciler(writer, scheme)

	environment, err := reconciler.buildEnvironment(context.Background(), testWorkspace(), "", "")
	if err != nil {
		t.Fatalf("buildEnvironment: %v", err)
	}
	if _, ok := environment[keyGitHubToken]; ok {
		t.Fatal("a missing GitHub secret must not produce a token entry")
	}
	if _, ok := environment[keyPairURL]; ok {
		t.Fatal("an empty pair URL must not produce an entry")
	}
	if environment[keyServerPassword] == "" {
		t.Fatal("runtime password missing")
	}
}

func TestEnsureImagePullRequiresGatewayNamespace(t *testing.T) {
	scheme := writeScheme(t)
	writer := fake.NewClientBuilder().WithScheme(scheme).Build()
	reconciler := NewWorkspaceReconciler(writer, scheme)

	err := reconciler.ensureImagePull(context.Background(), testWorkspace(), hypershell.Gateway{Name: "example-gateway"})
	if err == nil {
		t.Fatal("expected an error when the gateway namespace is unknown")
	}
	conditionErr, ok := AsConditionError(err)
	if !ok || conditionErr.ConditionReason() != joczboxv1alpha1.ReasonGatewayUnreachable {
		t.Fatalf("reason = %v, want %s", err, joczboxv1alpha1.ReasonGatewayUnreachable)
	}
}

func TestEnsureImagePullRejectsForeignRoleRef(t *testing.T) {
	scheme := writeScheme(t)
	foreign := &rbacv1.RoleBinding{
		ObjectMeta: metav1.ObjectMeta{Name: "acme-image-puller", Namespace: "joczbox"},
		RoleRef: rbacv1.RoleRef{
			APIGroup: rbacv1.GroupName,
			Kind:     "Role",
			Name:     "not-the-puller",
		},
	}
	writer := fake.NewClientBuilder().WithScheme(scheme).WithObjects(foreign).Build()
	reconciler := NewWorkspaceReconciler(writer, scheme)

	err := reconciler.ensureImagePull(context.Background(), testWorkspace(),
		hypershell.Gateway{Name: "example-gateway", Namespace: "openshell-abc"})
	if err == nil {
		t.Fatal("expected a validation error for a foreign role binding")
	}
	conditionErr, ok := AsConditionError(err)
	if !ok || conditionErr.ConditionReason() != joczboxv1alpha1.ReasonImagePullDenied {
		t.Fatalf("reason = %v, want %s", err, joczboxv1alpha1.ReasonImagePullDenied)
	}
}

func TestBuildEnvironmentTrimsCredentialValues(t *testing.T) {
	scheme := writeScheme(t)
	github := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: DefaultGitHubSecret, Namespace: "joczbox"},
		Data:       map[string][]byte{keyGitHubToken: []byte("gh-token\n")},
	}
	runtime := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: DefaultRuntimeSecret, Namespace: "joczbox"},
		Data:       map[string][]byte{keyServerPassword: []byte("pw\n")},
	}
	writer := fake.NewClientBuilder().WithScheme(scheme).WithObjects(github, runtime).Build()
	reconciler := NewWorkspaceReconciler(writer, scheme)

	environment, err := reconciler.buildEnvironment(context.Background(), testWorkspace(), "", "")
	if err != nil {
		t.Fatalf("buildEnvironment: %v", err)
	}
	if environment[keyGitHubToken] != "gh-token" {
		t.Fatalf("token = %q, want the trailing newline trimmed", environment[keyGitHubToken])
	}
	if environment[keyServerPassword] != "pw" {
		t.Fatalf("password = %q, want the trailing newline trimmed", environment[keyServerPassword])
	}
}

func TestBuildEnvironmentRejectsMultiLineCredential(t *testing.T) {
	scheme := writeScheme(t)
	github := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: DefaultGitHubSecret, Namespace: "joczbox"},
		Data:       map[string][]byte{keyGitHubToken: []byte("gh\n-token")},
	}
	writer := fake.NewClientBuilder().WithScheme(scheme).WithObjects(github).Build()
	reconciler := NewWorkspaceReconciler(writer, scheme)

	_, err := reconciler.buildEnvironment(context.Background(), testWorkspace(), "", "")
	if err == nil {
		t.Fatal("expected a validation error for a multi-line token")
	}
	conditionErr, ok := AsConditionError(err)
	if !ok || conditionErr.ConditionReason() != joczboxv1alpha1.ReasonValidationFailed {
		t.Fatalf("reason = %v, want ValidationFailed", err)
	}
	if strings.Contains(err.Error(), "gh\n-token") {
		t.Fatal("the error leaked the value")
	}
}
