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

	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/log"

	joczboxv1alpha1 "github.com/joczbox/joczbox-operator/api/v1alpha1"
	"github.com/joczbox/joczbox-operator/internal/gateway"
	"github.com/joczbox/joczbox-operator/internal/hypershell"
)

// sandboxNamespace is the namespace OpenShell creates for a workspace:
// <gateway-namespace>-<workspace>.
func sandboxNamespace(record hypershell.Gateway) string {
	if record.Namespace == "" {
		return ""
	}
	return record.Namespace + "-" + gateway.Workspace
}

// ensureImagePull grants the image namespace's pull permission to the sandbox
// service account. The grant is a RoleBinding in the operator's own namespace,
// referencing the built-in system:image-puller ClusterRole.
func (r *WorkspaceReconciler) ensureImagePull(ctx context.Context, workspace *joczboxv1alpha1.Workspace, record hypershell.Gateway) error {
	namespace := sandboxNamespace(record)
	if namespace == "" {
		return NewTransientError(joczboxv1alpha1.ReasonGatewayUnreachable,
			"gateway namespace is unknown; cannot resolve the sandbox service account")
	}

	name := workspace.Name + "-image-puller"
	key := types.NamespacedName{Namespace: workspace.Namespace, Name: name}
	subjects := []rbacv1.Subject{{
		Kind:      rbacv1.ServiceAccountKind,
		Name:      "openshell-gateway-sandbox",
		Namespace: namespace,
	}}

	binding := &rbacv1.RoleBinding{}
	if err := r.Get(ctx, key, binding); err != nil {
		if !apierrors.IsNotFound(err) {
			return NewTransientErrorWithCause(joczboxv1alpha1.ReasonReadFailed, err,
				"read image-pull role binding %s", name)
		}
		binding = &rbacv1.RoleBinding{
			ObjectMeta: metav1.ObjectMeta{
				Name:      name,
				Namespace: workspace.Namespace,
				Labels: map[string]string{
					"app.kubernetes.io/managed-by": "joczbox-operator",
					"app.kubernetes.io/part-of":    "joczbox",
				},
				OwnerReferences: []metav1.OwnerReference{ownerReference(workspace)},
			},
			RoleRef: rbacv1.RoleRef{
				APIGroup: rbacv1.GroupName,
				Kind:     "ClusterRole",
				Name:     "system:image-puller",
			},
			Subjects: subjects,
		}
		if err := r.Create(ctx, binding); err != nil {
			if apierrors.IsNotFound(err) {
				return NewTransientError(joczboxv1alpha1.ReasonImagePullDenied,
					"sandbox namespace %s does not exist yet; wait for the gateway to create it", namespace)
			}
			return NewTransientErrorWithCause(joczboxv1alpha1.ReasonImagePullDenied, err,
				"create image-pull role binding %s for %s", name, namespace)
		}
		return nil
	}

	if binding.RoleRef.Name != "system:image-puller" || binding.RoleRef.Kind != "ClusterRole" {
		return NewValidationError(joczboxv1alpha1.ReasonImagePullDenied,
			"role binding %s exists with role %s/%s; expected ClusterRole system:image-puller",
			name, binding.RoleRef.Kind, binding.RoleRef.Name)
	}
	changed := setOwnerReference(workspace, binding)
	if !subjectsEqual(binding.Subjects, subjects) {
		binding.Subjects = subjects
		changed = true
	}
	if !changed {
		return nil
	}
	if err := r.Update(ctx, binding); err != nil {
		return NewTransientErrorWithCause(joczboxv1alpha1.ReasonImagePullDenied, err,
			"update image-pull role binding %s", name)
	}
	return nil
}

// adoptPullGrant records ownership on a RoleBinding created before owner
// references were set, so garbage collection removes it with the Workspace. It
// never creates the binding: that belongs to the create path.
func (r *WorkspaceReconciler) adoptPullGrant(ctx context.Context, workspace *joczboxv1alpha1.Workspace) {
	name := workspace.Name + "-image-puller"
	binding := &rbacv1.RoleBinding{}
	if err := r.Get(ctx, types.NamespacedName{Namespace: workspace.Namespace, Name: name}, binding); err != nil {
		return
	}
	if !setOwnerReference(workspace, binding) {
		return
	}
	if err := r.Update(ctx, binding); err != nil {
		log.FromContext(ctx).V(1).Info("pull grant ownership was not recorded", "rolebinding", name, "error", err.Error())
	}
}

func subjectsEqual(a, b []rbacv1.Subject) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Kind != b[i].Kind || a[i].Name != b[i].Name || a[i].Namespace != b[i].Namespace {
			return false
		}
	}
	return true
}
