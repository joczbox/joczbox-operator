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
	"sync"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	joczboxv1alpha1 "github.com/joczbox/joczbox-operator/api/v1alpha1"
	"github.com/joczbox/joczbox-operator/internal/gateway"
	"github.com/joczbox/joczbox-operator/internal/hypershell"
)

// sequencedDiscovery returns records in order, then repeats the last one. It
// models a platform whose gateway moved.
type sequencedDiscovery struct {
	mu          sync.Mutex
	records     []hypershell.Gateway
	errs        []error
	calls       int
	invalidated bool
}

func (d *sequencedDiscovery) FindGateway(_ context.Context, _ string) (hypershell.Gateway, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	index := d.calls
	d.calls++
	if index < len(d.errs) && d.errs[index] != nil {
		return hypershell.Gateway{}, d.errs[index]
	}
	if len(d.records) == 0 {
		return hypershell.Gateway{}, hypershell.ErrNotFound
	}
	if index >= len(d.records) {
		index = len(d.records) - 1
	}
	return d.records[index], nil
}

func (d *sequencedDiscovery) Invalidate() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.invalidated = true
}

func (d *sequencedDiscovery) callsCount() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.calls
}

var _ = Describe("Gateway re-discovery (FR-004, FR-005)", func() {
	// A gateway reprovisioned into a new namespace and route.
	movedRecord := hypershell.Gateway{
		ID:        "gw-2",
		Name:      "openshell",
		Namespace: "openshell-reprovisioned",
		Endpoint:  "grpcs://gw-openshell-reprovisioned.gw.example.com:443",
		Address:   "gw-openshell-reprovisioned.gw.example.com:443",
		Version:   "0.1.7-rhaiv.1",
		Phase:     "Ready",
	}

	It("follows a reprovisioned gateway after a failed read, without a restart", func() {
		gw := readyGateway()
		failures := 1
		gw.StatusFn = func(context.Context) (gateway.Status, error) {
			if failures > 0 {
				failures--
				return gateway.Status{}, gateway.ErrUnavailable
			}
			return gateway.Status{Version: gatewayVersion, Reachable: true, AuthMode: "oidc"}, nil
		}
		discovery := &sequencedDiscovery{records: []hypershell.Gateway{movedRecord}}

		workspace := createWorkspace("moved-gateway", adopting(adoptedSandbox))
		reconciler := newTestReconciler(gw)
		reconciler.UseAdapters(discovery, gw, gatewayRecord)

		// First pass: the old endpoint is unreachable, so the condition records
		// the failure and asks for re-discovery.
		reconcileOnce(reconciler, workspace)
		failed := fetchWorkspace(workspace)
		expectCondition(failed, joczboxv1alpha1.ConditionGatewayReachable, metav1.ConditionFalse, joczboxv1alpha1.ReasonGatewayUnreachable)

		// Second pass: re-discovery returns the new record, the adapter retargets,
		// and the read succeeds — no process restart, no manual reconfiguration.
		reconciler.lastResolve = time.Time{}
		reconcileOnce(reconciler, workspace)
		got := fetchWorkspace(workspace)
		Expect(got.Status.Gateway.Endpoint).To(Equal(movedRecord.Endpoint))
		Expect(got.Status.Gateway.Address).To(Equal(movedRecord.Address))
		Expect(got.Status.Gateway.Namespace).To(Equal(movedRecord.Namespace))
		Expect(gw.Retargets).To(ContainElement(movedRecord.Endpoint))
		expectCondition(got, joczboxv1alpha1.ConditionGatewayReachable, metav1.ConditionTrue, joczboxv1alpha1.ReasonGatewayReady)
		Expect(got.Status.Phase).To(Equal(joczboxv1alpha1.WorkspacePhaseReady))
		Expect(discovery.callsCount()).To(Equal(1))
	})

	It("re-reads the gateway record on the resolve interval while reads succeed", func() {
		gw := readyGateway()
		discovery := &sequencedDiscovery{records: []hypershell.Gateway{movedRecord}}

		workspace := createWorkspace("periodic-resolve", adopting(adoptedSandbox))
		reconciler := newTestReconciler(gw)
		reconciler.UseAdapters(discovery, gw, gatewayRecord)
		reconciler.ResolveInterval = time.Nanosecond

		reconcileOnce(reconciler, workspace)
		got := fetchWorkspace(workspace)
		Expect(got.Status.Gateway.Endpoint).To(Equal(movedRecord.Endpoint))
		Expect(got.Status.Gateway.Address).To(Equal(movedRecord.Address))
		Expect(gw.Retargets).To(Equal([]string{movedRecord.Endpoint}))
		Expect(got.Status.Phase).To(Equal(joczboxv1alpha1.WorkspacePhaseReady))
	})

	It("drops the platform token when discovery rejects it, and keeps reporting", func() {
		gw := readyGateway()
		discovery := &sequencedDiscovery{errs: []error{hypershell.ErrUnauthenticated}}

		workspace := createWorkspace("platform-token", adopting(adoptedSandbox))
		reconciler := newTestReconciler(gw)
		reconciler.UseAdapters(discovery, gw, gatewayRecord)
		reconciler.ResolveInterval = time.Nanosecond

		reconcileOnce(reconciler, workspace)
		Expect(discovery.invalidated).To(BeTrue(), "a rejected platform token must not be replayed")

		// Re-discovery is best effort: the gateway read still produced status.
		got := fetchWorkspace(workspace)
		Expect(got.Status.Phase).To(Equal(joczboxv1alpha1.WorkspacePhaseReady))
		expectCondition(got, joczboxv1alpha1.ConditionGatewayReachable, metav1.ConditionTrue, joczboxv1alpha1.ReasonGatewayReady)
	})

	It("does not hammer the platform while a refresh is failing", func() {
		gw := readyGateway()
		discovery := &sequencedDiscovery{errs: []error{
			hypershell.ErrUnavailable,
			hypershell.ErrUnavailable,
			hypershell.ErrUnavailable,
		}}

		workspace := createWorkspace("refresh-backoff", adopting(adoptedSandbox))
		reconciler := newTestReconciler(gw)
		reconciler.UseAdapters(discovery, gw, gatewayRecord)
		reconciler.ResolveInterval = time.Nanosecond
		reconciler.MinResolveInterval = time.Hour

		reconcileOnce(reconciler, workspace)
		reconcileOnce(reconciler, workspace)
		Expect(discovery.callsCount()).To(Equal(1), "the minimum interval must bound failure-driven re-discovery")
	})
})
