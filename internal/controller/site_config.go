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

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"

	corev1 "k8s.io/api/core/v1"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	joczboxv1alpha1 "github.com/joczbox/joczbox-operator/api/v1alpha1"
)

// SiteConfigMapDefault is the ConfigMap name read when the workspace does not
// set spec.siteConfigMap.
const SiteConfigMapDefault = "joczbox-site"

// siteConfigKeys is the closed set of keys the feature may inject into the
// sandbox environment. The image only reads; it never invents keys, so the
// set is stable. Unknown keys in the ConfigMap are ignored with a warning —
// never returned to the caller, never forwarded.
var siteConfigKeys = []string{
	"HOSTED_LLM_BASE_URL_SITE",
	"HOSTED_MODEL",
	"OPENCODE_LLM_BASE_URL_SITE",
	"OPENCODE_LLM_MODEL",
	"DEWEY_EMBEDDING_ENDPOINT_SITE",
	"DEWEY_EMBEDDING_MODEL",
}

var siteConfigKeyWhitelist = func() map[string]bool {
	set := make(map[string]bool, len(siteConfigKeys))
	for _, key := range siteConfigKeys {
		set[key] = true
	}
	return set
}()

const siteConfigWarning = "site ConfigMap carries keys that are not on the injection whitelist; ignoring them"

// siteConfig is the decoded, validated site configuration a sandbox is
// created with.
type siteConfig struct {
	name            string
	resourceVersion string
	values          map[string]string
}

// siteConfigName resolves the ConfigMap name for a workspace: the spec
// override or the installation default.
func siteConfigName(workspace *joczboxv1alpha1.Workspace) string {
	if name := strings.TrimSpace(workspace.Spec.SiteConfigMap); name != "" {
		return name
	}
	return SiteConfigMapDefault
}

// loadSiteConfig reads the site ConfigMap and validates the values it will
// inject. A missing or invalid ConfigMap is a terminal validation error for
// the workspace generation; a transient read error is retryable.
func (r *WorkspaceReconciler) loadSiteConfig(ctx context.Context, workspace *joczboxv1alpha1.Workspace) (siteConfig, error) {
	name := siteConfigName(workspace)

	cm := &corev1.ConfigMap{}
	// Read uncached: a ConfigMap informer would need list/watch permission the
	// operator does not hold, and the site configuration is read once per
	// create / once per new generation.
	if err := r.uncachedReader().Get(ctx, types.NamespacedName{Namespace: workspace.Namespace, Name: name}, cm); err != nil {
		if apierrors.IsNotFound(err) {
			return siteConfig{}, NewValidationError(joczboxv1alpha1.ReasonSiteConfigMissing,
				"site ConfigMap %q not found in namespace %q", name, workspace.Namespace)
		}
		return siteConfig{}, NewTransientError(joczboxv1alpha1.ReasonReadFailed,
			"read site ConfigMap %s/%s", workspace.Namespace, name)
	}

	cfg := siteConfig{name: name, resourceVersion: cm.ResourceVersion, values: map[string]string{}}
	ignored := []string{}
	for key, value := range cm.Data {
		if !siteConfigKeyWhitelist[key] {
			ignored = append(ignored, key)
			continue
		}
		trimmed := strings.TrimSpace(value)
		switch {
		case trimmed == "":
			return siteConfig{}, NewValidationError(joczboxv1alpha1.ReasonSiteConfigInvalid,
				"site ConfigMap %q key %q is empty", name, key)
		case strings.ContainsAny(trimmed, "\r\n"):
			return siteConfig{}, NewValidationError(joczboxv1alpha1.ReasonSiteConfigInvalid,
				"site ConfigMap %q key %q contains a line break", name, key)
		}
		cfg.values[key] = trimmed
	}
	if len(ignored) > 0 {
		logf.FromContext(ctx).V(1).Info(siteConfigWarning+": "+strings.Join(ignored, ", "),
			"configMap", name, "namespace", workspace.Namespace)
	}
	return cfg, nil
}

// mergeSiteEnvironment merges whitelisted site values with the
// operator-computed environment. Operator values win on collision; the
// whitelist contains no operator-computed names, so this is belt and braces.
func mergeSiteEnvironment(site map[string]string, operator map[string]string) map[string]string {
	if len(site) == 0 && len(operator) == 0 {
		return map[string]string{}
	}
	merged := make(map[string]string, len(site)+len(operator))
	for key, value := range site {
		merged[key] = value
	}
	for key, value := range operator {
		merged[key] = value
	}
	return merged
}

// siteConfigStatus projects the decoded configuration onto the status block.
func siteConfigStatus(cfg siteConfig) *joczboxv1alpha1.SiteConfigStatus {
	if cfg.name == "" {
		return nil
	}
	return &joczboxv1alpha1.SiteConfigStatus{Name: cfg.name, ResourceVersion: cfg.resourceVersion}
}
