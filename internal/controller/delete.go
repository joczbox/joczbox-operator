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
	"time"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	joczboxv1alpha1 "github.com/joczbox/joczbox-operator/api/v1alpha1"
	"github.com/joczbox/joczbox-operator/internal/gateway"
)

const (
	// FinalizerName guards against releasing a Workspace while its sandbox and
	// storage still exist.
	FinalizerName = "joczbox.kieley.io/finalizer"
	// deleteRetryDelay is how soon a delete that timed out is verified again.
	deleteRetryDelay = 5 * time.Second
)

// deleteConfirmed reports whether the confirmation annotation names this
// workspace. The value is the resource name on purpose: a copy-pasted annotation
// on the wrong object must not delete anything.
func deleteConfirmed(workspace *joczboxv1alpha1.Workspace) bool {
	return workspace.Annotations[joczboxv1alpha1.AnnotationConfirmDelete] == workspace.Name
}

// ensureFinalizer adds the deletion guard before the first create. It is written
// before the sandbox exists so a crash between the two cannot orphan a sandbox
// that no Workspace records.
func (r *WorkspaceReconciler) ensureFinalizer(ctx context.Context, workspace *joczboxv1alpha1.Workspace) error {
	if controllerutil.ContainsFinalizer(workspace, FinalizerName) {
		return nil
	}
	controllerutil.AddFinalizer(workspace, FinalizerName)
	// Update returns the server's copy, whose status is the last persisted one.
	// Keep the status this reconcile has already derived; it is written once at
	// the end and must not be rolled back by a metadata write.
	status := workspace.Status.DeepCopy()
	if err := r.Update(ctx, workspace); err != nil {
		return NewTransientErrorWithCause(joczboxv1alpha1.ReasonReadFailed, err,
			"add the deletion finalizer")
	}
	workspace.Status = *status
	return nil
}

// reconcileDelete removes a Workspace only on explicit confirmation, and only
// after its sandbox is verified gone. Everything it returns leaves the
// finalizer in place, so the resource is never released early.
func (r *WorkspaceReconciler) reconcileDelete(ctx context.Context, workspace *joczboxv1alpha1.Workspace) (ctrl.Result, error) {
	generation := workspace.Generation

	// No finalizer means the operator never created anything for this
	// workspace (an adopted sandbox). Deleting the resource leaves the sandbox
	// alone, which is the documented adoption behaviour.
	if !controllerutil.ContainsFinalizer(workspace, FinalizerName) {
		return ctrl.Result{}, nil
	}

	if !deleteConfirmed(workspace) {
		message := fmt.Sprintf("deletion is blocked: annotate %s=%s to delete this workspace and its sandbox; the sandbox's storage is destroyed",
			joczboxv1alpha1.AnnotationConfirmDelete, workspace.Name)
		SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionReady,
			metav1.ConditionFalse, joczboxv1alpha1.ReasonDeleteConfirmation, message, generation)
		observeSandboxDelete("refused")
		return ctrl.Result{RequeueAfter: r.resync()}, nil
	}

	writer := r.writerAdapter()
	if writer == nil {
		message := "deletion needs the write path; enable --enable-writes so the sandbox is removed through the gateway"
		SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionReady,
			metav1.ConditionFalse, joczboxv1alpha1.ReasonWritesDisabled, message, generation)
		return ctrl.Result{RequeueAfter: r.resync()}, nil
	}

	gw, record := r.adapters()
	if gw == nil {
		return r.reportDeleteFailure(ctx, workspace, generation, "read the gateway",
			NewTransientError(joczboxv1alpha1.ReasonGatewayUnreachable, "no gateway client is configured")), nil
	}

	sandboxName := firstNonEmpty(workspace.Status.SandboxName, ResolveSandboxName(workspace))

	// 1. Withdraw the service first, so nothing is published to a sandbox that
	// is about to disappear. A missing sandbox means there is no service to
	// withdraw: the gateway reports NotFound for the sandbox, not for the
	// service, so this is success rather than a failure. (Observed live: the
	// sandbox delete completed on the first attempt, and the retry then failed
	// here forever.)
	if err := writer.Unexpose(ctx, sandboxName,
		firstNonEmpty(workspace.Spec.Exposure.ServiceName, defaultServiceName)); err != nil &&
		!errors.Is(err, gateway.ErrNotFound) {
		return r.reportDeleteFailure(ctx, workspace, generation, "withdraw the service", err), nil
	}

	// 2. Delete the sandbox through the gateway and verify absence.
	sandbox, err := gw.GetSandbox(ctx, sandboxName)
	switch {
	case err == nil:
		if classifyOwnership(workspace, sandbox) == ownershipForeign {
			message := fmt.Sprintf("sandbox %q is not owned by this workspace; refusing to delete it", sandboxName)
			SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionDeployed,
				metav1.ConditionFalse, joczboxv1alpha1.ReasonSandboxCollision, message, generation)
			SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionReady,
				metav1.ConditionFalse, joczboxv1alpha1.ReasonSandboxCollision, message, generation)
			observeSandboxDelete("refused")
			return ctrl.Result{RequeueAfter: r.resync()}, nil
		}
		if err := writer.DeleteSandbox(ctx, sandboxName); err != nil {
			if errors.Is(err, gateway.ErrUnavailable) {
				// The gateway can complete the delete while the call times out.
				// Verify on the next pass instead of reporting a failure.
				SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionReady,
					metav1.ConditionFalse, joczboxv1alpha1.ReasonSandboxTerminating,
					"sandbox delete is completing; verifying on the next reconcile", generation)
				return ctrl.Result{RequeueAfter: deleteRetryDelay}, nil
			}
			return r.reportDeleteFailure(ctx, workspace, generation, "delete the sandbox", err), nil
		}
		if _, verifyErr := gw.GetSandbox(ctx, sandboxName); verifyErr == nil {
			return r.reportDeleteFailure(ctx, workspace, generation, "verify the sandbox is gone",
				NewTransientError(joczboxv1alpha1.ReasonSandboxTerminating,
					"sandbox %q is still present after the delete", sandboxName)), nil
		} else if !errors.Is(verifyErr, gateway.ErrNotFound) {
			return r.reportDeleteFailure(ctx, workspace, generation, "verify the sandbox is gone", verifyErr), nil
		}
	case errors.Is(err, gateway.ErrNotFound):
		// Already gone: the previous attempt completed.
	default:
		return r.reportDeleteFailure(ctx, workspace, generation, "read the sandbox", err), nil
	}

	// 3. Delete the route objects. They cannot be garbage-collected with the
	// Workspace: they live in the gateway namespace and a cross-namespace owner
	// reference is invalid.
	if applier := r.Routes; applier != nil {
		namespace := firstNonEmpty(record.Namespace, workspace.Status.Gateway.Namespace)
		if namespace != "" {
			names := make(map[string]struct{})
			for _, service := range workspace.Status.ExposedServices {
				names[service.Name] = struct{}{}
			}
			for _, service := range exposureServices(workspace) {
				names[service.Name] = struct{}{}
			}
			for name := range names {
				for _, ref := range routeRefs(r.openshellWorkspace(), sandboxName, name) {
					if err := applier.Delete(ctx, ref.gvk, namespace, ref.name); err != nil {
						return r.reportDeleteFailure(ctx, workspace, generation,
							fmt.Sprintf("delete %s %s", ref.gvk.Kind, ref.name), err), nil
					}
				}
			}
		}
	}

	// 4. Remove the credentials and the pull grant this workspace owns. They are
	// deleted explicitly rather than through an owner reference: the operator is
	// scoped to its own namespace, and deleting before releasing the finalizer
	// means "resource gone" also means "everything it owned is gone".
	if err := r.deleteIfPresent(ctx, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{
		Name: PairingSecretPrefix + workspace.Name, Namespace: workspace.Namespace,
	}}); err != nil {
		return r.reportDeleteFailure(ctx, workspace, generation, "delete the pairing Secret", err), nil
	}
	if err := r.deleteIfPresent(ctx, &rbacv1.RoleBinding{ObjectMeta: metav1.ObjectMeta{
		Name: workspace.Name + "-image-puller", Namespace: workspace.Namespace,
	}}); err != nil {
		return r.reportDeleteFailure(ctx, workspace, generation, "delete the pull grant", err), nil
	}

	// 4b. Remove the short-lived publish sandbox. It carries no owner reference
	// (it is created through the gateway), so a workspace deleted mid-publish
	// would otherwise orphan it.
	if publishSandbox := publishSandboxForDeletion(workspace, sandboxName); publishSandbox != "" {
		if err := writer.DeleteSandbox(ctx, publishSandbox); err != nil {
			return r.reportDeleteFailure(ctx, workspace, generation, "delete the publish sandbox", err), nil
		}
		if _, verifyErr := gw.GetSandbox(ctx, publishSandbox); verifyErr == nil {
			return r.reportDeleteFailure(ctx, workspace, generation, "verify the publish sandbox is gone",
				NewTransientError(joczboxv1alpha1.ReasonSandboxTerminating,
					"publish sandbox %q is still present after the delete", publishSandbox)), nil
		} else if !errors.Is(verifyErr, gateway.ErrNotFound) {
			return r.reportDeleteFailure(ctx, workspace, generation, "verify the publish sandbox is gone", verifyErr), nil
		}
	}

	// 5. Release the resource.
	controllerutil.RemoveFinalizer(workspace, FinalizerName)
	if err := r.Update(ctx, workspace); err != nil {
		return ctrl.Result{}, fmt.Errorf("release workspace finalizer: %w", err)
	}
	observeSandboxDelete("deleted")
	logf.FromContext(ctx).Info("workspace deletion completed", "sandbox", sandboxName)
	return ctrl.Result{}, nil
}

// publishSandboxForDeletion names the short-lived publish sandbox a workspace
// still owns, if any. The workspace's own sandbox is never returned: it is
// deleted by the step above.
func publishSandboxForDeletion(workspace *joczboxv1alpha1.Workspace, workspaceSandbox string) string {
	if workspace.Status.Publish == nil {
		return ""
	}
	name := strings.TrimSpace(workspace.Status.Publish.SandboxName)
	if name == "" || name == workspaceSandbox {
		return ""
	}
	return name
}

// reportDeleteFailure records why the deletion cannot proceed and retries.
func (r *WorkspaceReconciler) reportDeleteFailure(ctx context.Context, workspace *joczboxv1alpha1.Workspace, generation int64, action string, err error) ctrl.Result {
	if errors.Is(err, gateway.ErrUnauthenticated) || errors.Is(err, gateway.ErrUnavailable) {
		_, record := r.adapters()
		return r.reportGatewayFailure(ctx, workspace, generation, record, err)
	}
	reason := joczboxv1alpha1.ReasonDeleteFailed
	if conditionErr, ok := AsConditionError(err); ok {
		reason = conditionErr.ConditionReason()
	}
	message := fmt.Sprintf("%s: %v", action, err)
	SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionReady,
		metav1.ConditionFalse, reason, message, generation)
	logf.FromContext(ctx).Info("workspace deletion blocked", "action", action, "reason", reason, "error", err.Error())
	return ctrl.Result{RequeueAfter: r.resync()}
}

// deleteIfPresent removes an owned object, tolerating one that is already gone.
func (r *WorkspaceReconciler) deleteIfPresent(ctx context.Context, object client.Object) error {
	if err := r.Delete(ctx, object); err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	return nil
}
