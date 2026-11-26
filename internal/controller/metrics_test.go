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
	"testing"

	"sigs.k8s.io/controller-runtime/pkg/metrics"
)

// TestReconcileMetricsAreRegistered proves both series exist on the registry the
// manager serves, so a scrape after deployment finds them.
func TestReconcileMetricsAreRegistered(t *testing.T) {
	observeReconcile("Ready", 0.02, false)
	observeReconcile("", 0.5, true)

	families, err := metrics.Registry.Gather()
	if err != nil {
		t.Fatalf("gather metrics: %v", err)
	}
	found := map[string]bool{}
	for _, family := range families {
		found[family.GetName()] = true
	}
	for _, want := range []string{
		"joczbox_workspace_reconcile_total",
		"joczbox_workspace_reconcile_duration_seconds",
	} {
		if !found[want] {
			t.Errorf("metric %s is not registered", want)
		}
	}
}

// TestSandboxReadyGauge covers the per-workspace readiness series: set, read,
// and removed when the Workspace is deleted.
func TestSandboxReadyGauge(t *testing.T) {
	setSandboxReady("joczbox", "demo", true)
	setSandboxReady("joczbox", "other", false)
	defer clearSandboxReady("joczbox", "other")

	if value, found := gaugeValue(t, "joczbox_workspace_sandbox_ready", map[string]string{"namespace": "joczbox", "name": "demo"}); !found || value != 1 {
		t.Fatalf("demo series = %v (found=%v), want 1", value, found)
	}
	if value, found := gaugeValue(t, "joczbox_workspace_sandbox_ready", map[string]string{"namespace": "joczbox", "name": "other"}); !found || value != 0 {
		t.Fatalf("other series = %v (found=%v), want 0", value, found)
	}

	clearSandboxReady("joczbox", "demo")
	if _, found := gaugeValue(t, "joczbox_workspace_sandbox_ready", map[string]string{"namespace": "joczbox", "name": "demo"}); found {
		t.Fatal("a deleted workspace's series must be removed")
	}
}

func gaugeValue(t *testing.T, family string, labels map[string]string) (float64, bool) {
	t.Helper()
	families, err := metrics.Registry.Gather()
	if err != nil {
		t.Fatalf("gather metrics: %v", err)
	}
	for _, f := range families {
		if f.GetName() != family {
			continue
		}
		for _, metric := range f.GetMetric() {
			got := map[string]string{}
			for _, pair := range metric.GetLabel() {
				got[pair.GetName()] = pair.GetValue()
			}
			matches := true
			for key, want := range labels {
				if got[key] != want {
					matches = false
					break
				}
			}
			if matches {
				return metric.GetGauge().GetValue(), true
			}
		}
	}
	return 0, false
}

// TestWorkspaceExposedGauge covers the exposure series: set, read, and removed
// when the Workspace is deleted.
func TestWorkspaceExposedGauge(t *testing.T) {
	setWorkspaceExposed("joczbox", "demo", true)
	setWorkspaceExposed("joczbox", "quiet", false)
	defer clearWorkspaceExposed("joczbox", "quiet")

	if value, found := gaugeValue(t, "joczbox_workspace_exposed", map[string]string{"namespace": "joczbox", "name": "demo"}); !found || value != 1 {
		t.Fatalf("demo series = %v (found=%v), want 1", value, found)
	}
	if value, found := gaugeValue(t, "joczbox_workspace_exposed", map[string]string{"namespace": "joczbox", "name": "quiet"}); !found || value != 0 {
		t.Fatalf("quiet series = %v (found=%v), want 0", value, found)
	}

	clearWorkspaceExposed("joczbox", "demo")
	if _, found := gaugeValue(t, "joczbox_workspace_exposed", map[string]string{"namespace": "joczbox", "name": "demo"}); found {
		t.Fatal("a deleted workspace's series must be removed")
	}
}

// TestWriteMetricsAreRegistered pins the create and delete counters the write
// path increments, so a scrape finds them after the first action.
func TestWriteMetricsAreRegistered(t *testing.T) {
	observeSandboxCreate("created")
	observeSandboxDelete("deleted")
	setWorkspaceExposed("joczbox", "probe", true)
	defer clearWorkspaceExposed("joczbox", "probe")

	families, err := metrics.Registry.Gather()
	if err != nil {
		t.Fatalf("gather metrics: %v", err)
	}
	found := map[string]bool{}
	for _, family := range families {
		found[family.GetName()] = true
	}
	for _, want := range []string{
		"joczbox_workspace_sandbox_create_total",
		"joczbox_workspace_sandbox_delete_total",
		"joczbox_workspace_exposed",
	} {
		if !found[want] {
			t.Errorf("metric %s is not registered", want)
		}
	}
}
