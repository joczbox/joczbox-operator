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
	"fmt"
	"sort"
	"strings"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/log"

	joczboxv1alpha1 "github.com/joczbox/joczbox-operator/api/v1alpha1"
	"github.com/joczbox/joczbox-operator/internal/gateway"
)

// providerServiceRestartCommand starts the OpenCode service inside an
// `openshell sandbox exec` session. That session carries the provider
// credential placeholder (an `openshell:` resolver handle), so the service and
// every request it makes use the handle, never the real credential. The
// gateway swaps the handle only for the provider's declared endpoint.
//
// The entrypoint starts the service at container boot, before the provider
// environment exists. This one-time restart delivers the handle to the process
// that actually calls the model.
const providerServiceRestartCommand = `set -eu
: "${ENMAAS_API_KEY:?provider credential placeholder is missing from the exec environment}"
export HOME=/sandbox/home
export XDG_CONFIG_HOME=/sandbox/home/.config
export XDG_CACHE_HOME=/sandbox/home/.cache
export XDG_DATA_HOME=/sandbox/home/.local/share
export XDG_STATE_HOME=/sandbox/home/.local/state
port="${OPENCODE_SERVICE_PORT:-15000}"
old=$(ps -eo pid,args | awk '/opencode serve --service/ && !/awk/ {print $1; exit}')
if [ -n "$old" ]; then kill "$old" 2>/dev/null || true; fi
sleep 1
opencode service set port "$port" >/dev/null 2>&1 || true
opencode service stop >/dev/null 2>&1 || true
cors=()
if [ -n "${OPENCODE_WEB_ORIGIN:-}" ]; then cors=(--cors "$OPENCODE_WEB_ORIGIN"); fi
setsid opencode serve --service --hostname 127.0.0.1 --port "$port" "${cors[@]}" \
  >/sandbox/opencode-service.log 2>&1 </dev/null &
for _ in $(seq 1 30); do
  if grep -q 'server listening' /sandbox/opencode-service.log 2>/dev/null; then exit 0; fi
  sleep 1
done
echo 'provider-env: app service did not start' >&2
exit 1
`

// ensureProviderEnvironment starts the app service with the provider
// placeholder for a remote-class sandbox. It is a no-op for local-class
// workspaces and for a read-only deployment. Delivery is keyed on the sandbox
// identity and provider set, so it happens once per sandbox/attachment and
// again only when either changes.
//
// The real credential remains in the gateway/Vault. The exec environment
// contains only the opaque placeholder.
func (r *WorkspaceReconciler) ensureProviderEnvironment(ctx context.Context, workspace *joczboxv1alpha1.Workspace, sandbox gateway.Sandbox, generation int64) (bool, ctrl.Result) {
	if Effective(workspace) != joczboxv1alpha1.InferenceRemote {
		SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionProviderEnv,
			metav1.ConditionTrue, joczboxv1alpha1.ReasonProviderEnvNotRequired,
			"local inference has no provider credential", generation)
		return true, ctrl.Result{}
	}
	if workspace.Spec.Mode == joczboxv1alpha1.WorkspaceModeTask {
		SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionProviderEnv,
			metav1.ConditionTrue, joczboxv1alpha1.ReasonProviderEnvNotRequired,
			"task runners execute with the provider environment", generation)
		return true, ctrl.Result{}
	}
	if r.writerAdapter() == nil {
		SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionProviderEnv,
			metav1.ConditionFalse, joczboxv1alpha1.ReasonWritesDisabled,
			"provider environment delivery needs the write path", generation)
		// Read-only deployments cannot deliver; keep the rest of the exposure
		// path observable rather than blocking the workspace.
		return true, ctrl.Result{}
	}
	if sandbox.Phase != sandboxPhaseReady {
		SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionProviderEnv,
			metav1.ConditionFalse, joczboxv1alpha1.ReasonProviderEnvPending,
			"sandbox is not ready for provider environment delivery", generation)
		return false, ctrl.Result{RequeueAfter: routeStatusRequeue}
	}

	key := providerEnvKey(sandbox, r.desiredProviders(workspace))
	if key == "" {
		SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionProviderEnv,
			metav1.ConditionFalse, joczboxv1alpha1.ReasonProviderEnvPending,
			"sandbox identity or provider set is not available yet", generation)
		return false, ctrl.Result{RequeueAfter: routeStatusRequeue}
	}
	if workspace.Status.ProviderEnvDeliveredFor == key {
		SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionProviderEnv,
			metav1.ConditionTrue, joczboxv1alpha1.ReasonProviderEnvDelivered,
			"app service already carries the provider environment", generation)
		return true, ctrl.Result{}
	}

	if _, err := r.writerAdapter().Exec(ctx, sandbox.Name, []string{"/bin/sh", "-lc", providerServiceRestartCommand}); err != nil {
		SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionProviderEnv,
			metav1.ConditionFalse, joczboxv1alpha1.ReasonProviderEnvFailed,
			fmt.Sprintf("start the app service with the provider environment: %v", err), generation)
		return false, ctrl.Result{RequeueAfter: routeStatusRequeue}
	}

	// The restart invalidates the OpenCode session and any pairing link. Remove
	// the Secret so the exposure path mints a fresh one for the new process.
	pairing := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{
		Namespace: workspace.Namespace,
		Name:      PairingSecretPrefix + workspace.Name,
	}}
	if err := r.deleteIfPresent(ctx, pairing); err != nil {
		log.FromContext(ctx).Error(err, "could not reset the pairing Secret after the provider environment restart",
			"sandbox", sandbox.Name)
	}

	workspace.Status.ProviderEnvDeliveredFor = key
	SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionProviderEnv,
		metav1.ConditionTrue, joczboxv1alpha1.ReasonProviderEnvDelivered,
		"app service started with the provider environment", generation)
	return true, ctrl.Result{}
}

// providerEnvKey identifies the sandbox/provider combination that received the
// provider environment. A recreated sandbox has a new ID and a changed provider
// set needs a fresh process environment. The main process start time is the
// runtime generation: the environment lives in the app service process, so a
// container restart, a stop/start, or a pod recreation replaces it while the
// sandbox ID stays the same. Without that component a restarted sandbox would
// report "already delivered" and the service would come back without the
// credential placeholder and egress path.
func providerEnvKey(sandbox gateway.Sandbox, providers []string) string {
	id := strings.TrimSpace(sandbox.ID)
	if id == "" {
		id = strings.TrimSpace(sandbox.Name)
	}
	if id == "" {
		return ""
	}
	sorted := append([]string(nil), providers...)
	sort.Strings(sorted)
	key := id + "|" + strings.Join(sorted, ",")
	// Older gateways do not report the main process start; fall back to the
	// identity/provider key rather than re-delivering on every reconcile.
	if sandbox.MainProcessStartedAtMs > 0 {
		key += fmt.Sprintf("|process=%d", sandbox.MainProcessStartedAtMs)
	}
	return key
}
