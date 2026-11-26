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

package main

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	joczboxv1alpha1 "github.com/joczbox/joczbox-operator/api/v1alpha1"
	"github.com/joczbox/joczbox-operator/internal/controller"
	"github.com/joczbox/joczbox-operator/internal/gateway"
)

// verifyChecks selects what the workspace pass covers.
type verifyChecks struct {
	// all checks every workspace in the namespace.
	all bool
	// workspace limits the pass to one resource.
	workspace string
	// checkHost requests the public route (off by default: it adds an ingress
	// dependency to a drift check).
	checkHost bool
	// httpClient is injectable for tests.
	httpClient *http.Client
}

// workspaceReport is what one workspace produced.
type workspaceReport struct {
	name     string
	summary  string
	failures []string
	warnings []string
}

// verifyWorkspaces runs the write-path invariants over the namespace's
// workspaces. Failures mean the operator's own reported state disagrees with
// the cluster or the gateway; warnings are informational (a stale pairing link,
// a workspace still being created).
func verifyWorkspaces(ctx context.Context, reader client.Reader, gw gateway.Gateway, namespace string, checks verifyChecks) (reports []workspaceReport) {
	if strings.TrimSpace(checks.workspace) != "" {
		workspace := &joczboxv1alpha1.Workspace{}
		err := reader.Get(ctx, types.NamespacedName{Namespace: namespace, Name: checks.workspace}, workspace)
		if err != nil {
			return []workspaceReport{{name: checks.workspace, failures: []string{
				fmt.Sprintf("cannot read workspace: %v", err),
			}}}
		}
		return []workspaceReport{verifyWorkspace(ctx, reader, gw, workspace, checks)}
	}
	if !checks.all {
		return []workspaceReport{{failures: []string{"no workspace selected and --all is false"}}}
	}

	list := &joczboxv1alpha1.WorkspaceList{}
	if err := reader.List(ctx, list, client.InNamespace(namespace)); err != nil {
		return []workspaceReport{{failures: []string{fmt.Sprintf("cannot list workspaces: %v", err)}}}
	}
	for i := range list.Items {
		reports = append(reports, verifyWorkspace(ctx, reader, gw, &list.Items[i], checks))
	}
	return reports
}

// verifyWorkspace checks one workspace's reported state against the cluster and
// the gateway.
func verifyWorkspace(ctx context.Context, reader client.Reader, gw gateway.Gateway, ws *joczboxv1alpha1.Workspace, checks verifyChecks) workspaceReport {
	report := workspaceReport{name: ws.Name}
	fail := func(format string, args ...any) {
		report.failures = append(report.failures, fmt.Sprintf(format, args...))
	}
	warn := func(format string, args ...any) {
		report.warnings = append(report.warnings, fmt.Sprintf(format, args...))
	}

	sandboxName := controller.ResolveSandboxName(ws)
	pinned := strings.TrimSpace(ws.Spec.Sandbox.Name) != ""
	created := ws.Status.ImageDigest != ""
	ready := meta.IsStatusConditionTrue(ws.Status.Conditions, joczboxv1alpha1.ConditionReady)
	exposed := meta.IsStatusConditionTrue(ws.Status.Conditions, joczboxv1alpha1.ConditionExposed)
	mode := ws.Spec.Exposure.Mode
	if mode == "" {
		mode = joczboxv1alpha1.ExposureModeService
	}
	serviceName := ws.Spec.Exposure.ServiceName
	if serviceName == "" {
		serviceName = "svc"
	}
	port := ws.Spec.Exposure.Port
	if port == 0 {
		port = 15000
	}

	// Finalizer: exactly the sandboxes the operator created are guarded.
	hasFinalizer := controllerutil.ContainsFinalizer(ws, controller.FinalizerName)
	switch {
	case created && !hasFinalizer:
		fail("created workspace has no deletion finalizer")
	case !created && pinned && hasFinalizer:
		fail("adopted workspace carries a deletion finalizer")
	}

	sandbox, sandboxErr := gw.GetSandbox(ctx, sandboxName)
	if sandboxErr != nil {
		fail("read sandbox %q: %v", sandboxName, sandboxErr)
	} else {
		if ws.Status.PolicyVersion == 0 {
			fail("policy version is not reported")
		}
		if sandbox.PolicyVersion > ws.Status.PolicyVersion {
			fail("reported policy version %d lags the sandbox's %d", ws.Status.PolicyVersion, sandbox.PolicyVersion)
		}
		if policy, err := gw.PolicyStatus(ctx, sandboxName); err == nil && policy.Version > ws.Status.PolicyVersion {
			fail("reported policy version %d lags the gateway's %d", ws.Status.PolicyVersion, policy.Version)
		}
	}

	exposureState := "none"
	if mode == joczboxv1alpha1.ExposureModeService {
		switch {
		case exposed:
			exposureState = "exposed"
			if entry, ok := exposedService(ws, serviceName); !ok {
				fail("Exposed=True but exposedServices has no %q entry", serviceName)
			} else if entry.Port != port {
				fail("exposedServices %q reports port %d, want %d", serviceName, entry.Port, port)
			}
		case ready:
			exposureState = "missing"
			fail("Ready=True but Exposed is not True: %s", conditionMessage(ws, joczboxv1alpha1.ConditionExposed))
		default:
			exposureState = "pending"
			warn("workspace is not Ready; exposure is still pending")
		}
	} else if exposed {
		fail("Exposed=True with exposure mode %q", mode)
	}

	// Route objects and their conditions are only meaningful once the operator
	// reports the exposure.
	routeState := "skipped"
	var routeHost string
	if mode == joczboxv1alpha1.ExposureModeService && exposed {
		namespace := ws.Status.Gateway.Namespace
		route, btp, err := readExposureObjects(ctx, reader, namespace, sandboxName)
		switch {
		case err != nil:
			routeState = "missing"
			fail("%v", err)
		case !routeAccepted(route):
			routeState = "not-accepted"
			fail("HTTPRoute %s is not Accepted and ResolvedRefs", route.GetName())
		case btp.GetName() == "":
			routeState = "missing"
			fail("BackendTrafficPolicy %s-streaming is missing", sandboxName)
		default:
			routeState = "ok"
			hosts, _, _ := unstructured.NestedStringSlice(route.Object, "spec", "hostnames")
			if len(hosts) > 0 {
				routeHost = hosts[0]
			}
		}
		if checks.checkHost && routeState == "ok" {
			if routeHost == "" {
				fail("route has no hostname to probe")
			} else if status, err := probeHost(ctx, checks.httpClient, routeHost); err != nil {
				fail("host probe %s: %v", routeHost, err)
			} else if status != http.StatusOK && status != http.StatusUnauthorized && status != http.StatusForbidden {
				fail("host probe %s returned %d", routeHost, status)
			}
		}
	}

	// Pairing: a stale link is expected (one-shot, five minutes) and only a
	// warning; broken metadata is drift.
	pairingState := "skipped"
	if mode == joczboxv1alpha1.ExposureModeService && exposed {
		pairingState = verifyPairing(ctx, reader, ws)
		switch pairingState {
		case "missing":
			warn("pairing Secret is absent; mint one with joczbox.kieley.io/pair")
		case "stale":
			warn("pairing link has expired; mint a new one with joczbox.kieley.io/pair")
		case "invalid":
			fail("pairing Secret is present but its url or expires-at is invalid")
		}
	}

	report.summary = fmt.Sprintf("exposure=%s route=%s finalizer=%t policy=%d pairing=%s",
		exposureState, routeState, hasFinalizer, ws.Status.PolicyVersion, pairingState)
	return report
}

// exposedService finds the reported entry for a gateway service name.
func exposedService(ws *joczboxv1alpha1.Workspace, name string) (joczboxv1alpha1.ExposedService, bool) {
	for _, entry := range ws.Status.ExposedServices {
		if entry.Name == name {
			return entry, true
		}
	}
	return joczboxv1alpha1.ExposedService{}, false
}

// conditionMessage is the message of a condition, or a marker when absent.
func conditionMessage(ws *joczboxv1alpha1.Workspace, conditionType string) string {
	condition := meta.FindStatusCondition(ws.Status.Conditions, conditionType)
	if condition == nil {
		return "condition is absent"
	}
	return fmt.Sprintf("%s: %s", condition.Reason, condition.Message)
}

// readExposureObjects loads both exposure objects, failing on the first that is
// absent.
func readExposureObjects(ctx context.Context, reader client.Reader, namespace, sandboxName string) (*unstructured.Unstructured, *unstructured.Unstructured, error) {
	if namespace == "" {
		return nil, nil, fmt.Errorf("status.gateway.namespace is empty; cannot locate the route objects")
	}
	route := &unstructured.Unstructured{}
	route.SetGroupVersionKind(controller.HTTPRouteGVK)
	if err := reader.Get(ctx, types.NamespacedName{Namespace: namespace, Name: sandboxName + "-services"}, route); err != nil {
		return nil, nil, fmt.Errorf("read HTTPRoute %s/%s-services: %w", namespace, sandboxName, err)
	}
	policy := &unstructured.Unstructured{}
	policy.SetGroupVersionKind(controller.BackendTrafficPolicyGVK)
	if err := reader.Get(ctx, types.NamespacedName{Namespace: namespace, Name: sandboxName + "-streaming"}, policy); err != nil {
		if apierrors.IsNotFound(err) {
			// Reported by the caller as a missing policy rather than a read error.
			return route, &unstructured.Unstructured{}, nil
		}
		return nil, nil, fmt.Errorf("read BackendTrafficPolicy %s/%s-streaming: %w", namespace, sandboxName, err)
	}
	return route, policy, nil
}

// routeAccepted reports whether any parent has Accepted and ResolvedRefs true.
func routeAccepted(route *unstructured.Unstructured) bool {
	parents, _, _ := unstructured.NestedSlice(route.Object, "status", "parents")
	for _, entry := range parents {
		parent, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		conditions, _, _ := unstructured.NestedSlice(parent, "conditions")
		accepted, resolved := false, false
		for _, raw := range conditions {
			condition, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			if condition["type"] == "Accepted" && condition["status"] == "True" {
				accepted = true
			}
			if condition["type"] == "ResolvedRefs" && condition["status"] == "True" {
				resolved = true
			}
		}
		if accepted && resolved {
			return true
		}
	}
	return false
}

// verifyPairing returns ok, missing, stale or invalid.
func verifyPairing(ctx context.Context, reader client.Reader, ws *joczboxv1alpha1.Workspace) string {
	secret := &corev1.Secret{}
	key := types.NamespacedName{Namespace: ws.Namespace, Name: controller.PairingSecretPrefix + ws.Name}
	if err := reader.Get(ctx, key, secret); err != nil {
		if apierrors.IsNotFound(err) {
			return "missing"
		}
		return "invalid"
	}
	if len(secret.Data[controller.PairingKeyURL]) == 0 {
		return "invalid"
	}
	stamp := secret.Annotations[controller.PairingExpiresAnnotation]
	if stamp == "" {
		return "invalid"
	}
	expires, err := time.Parse(time.RFC3339, stamp)
	if err != nil {
		return "invalid"
	}
	if time.Now().After(expires) {
		return "stale"
	}
	return "ok"
}

// probeHost requests the public root and returns its status.
func probeHost(ctx context.Context, httpClient *http.Client, host string) (int, error) {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 10 * time.Second}
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+host+"/", nil)
	if err != nil {
		return 0, err
	}
	response, err := httpClient.Do(request)
	if err != nil {
		return 0, err
	}
	defer response.Body.Close()
	return response.StatusCode, nil
}
