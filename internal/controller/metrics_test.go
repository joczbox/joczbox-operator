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
