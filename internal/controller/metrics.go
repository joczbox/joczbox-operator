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
	"github.com/prometheus/client_golang/prometheus"
	"sigs.k8s.io/controller-runtime/pkg/metrics"
)

var (
	// reconcileTotal counts reconciles by reported phase ("error" for a failed
	// reconcile). A steady workspace still counts: the resync is a read.
	reconcileTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "joczbox_workspace_reconcile_total",
		Help: "Workspace reconciles by reported phase.",
	}, []string{"phase"})

	// reconcileDuration observes how long a reconcile takes, including remote
	// reads. It is the signal that a slow gateway is the reason status lags.
	// sandboxReady answers "which workspaces are not usable" without parsing
	// status. It is set on every reconcile and removed when the Workspace is.
	sandboxReady = prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: "joczbox_workspace_sandbox_ready",
		Help: "1 when the workspace's sandbox is ready, 0 otherwise.",
	}, []string{"namespace", "name"})

	// workspaceExposed answers "which workspaces publish a service" without
	// parsing status. It is set on every reconcile and removed with the
	// Workspace.
	workspaceExposed = prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: "joczbox_workspace_exposed",
		Help: "1 when the declared service is exposed and its route applied, 0 otherwise.",
	}, []string{"namespace", "name"})

	// seedTotal counts seed attempts by outcome: seeded, partial, failed,
	// skipped.
	seedTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "joczbox_workspace_seed_total",
		Help: "Workspace seed attempts by outcome.",
	}, []string{"result"})

	// publishTotal counts publish attempts by outcome: succeeded, refused,
	// failed.
	publishTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "joczbox_workspace_publish_total",
		Help: "Workspace publish attempts by outcome.",
	}, []string{"result"})

	// publishDuration observes how long a publish Job takes end to end.
	publishDuration = prometheus.NewHistogram(prometheus.HistogramOpts{
		Name:    "joczbox_workspace_publish_duration_seconds",
		Help:    "Workspace publish Job wall time in seconds.",
		Buckets: prometheus.DefBuckets,
	})

	// taskTotal counts task attempts by outcome: succeeded, no-changes,
	// timed-out, model-unavailable, missing-change, agent-failed.
	taskTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "joczbox_workspace_task_total",
		Help: "Workspace task attempts by outcome.",
	}, []string{"result"})

	// taskDuration observes how long a task attempt takes, from the payload
	// delivery to the terminal result. The supervisor owns the run; this is
	// what an operator can see.
	taskDuration = prometheus.NewHistogram(prometheus.HistogramOpts{
		Name:    "joczbox_workspace_task_duration_seconds",
		Help:    "Workspace task attempt wall time in seconds.",
		Buckets: []float64{30, 60, 120, 300, 600, 900, 1800, 3600, 7200},
	})

	// sandboxDeleteTotal counts delete attempts by outcome: deleted, refused,
	// failed.
	sandboxDeleteTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "joczbox_workspace_sandbox_delete_total",
		Help: "Sandbox delete attempts by outcome.",
	}, []string{"outcome"})

	// sandboxCreateTotal counts create attempts by outcome. The outcome set is
	// bounded so the series stays queryable: created, collision, failed,
	// writes_disabled.
	sandboxCreateTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "joczbox_workspace_sandbox_create_total",
		Help: "Sandbox create attempts by outcome.",
	}, []string{"outcome"})

	reconcileDuration = prometheus.NewHistogram(prometheus.HistogramOpts{
		Name:    "joczbox_workspace_reconcile_duration_seconds",
		Help:    "Workspace reconcile duration in seconds.",
		Buckets: []float64{0.01, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30},
	})
)

func init() {
	metrics.Registry.MustRegister(reconcileTotal, reconcileDuration, sandboxReady, workspaceExposed, sandboxCreateTotal, sandboxDeleteTotal,
		seedTotal, publishTotal, publishDuration, taskTotal, taskDuration)
}

// observeSeed records one seed attempt by outcome.
func observeSeed(result string) {
	if result == "" {
		result = "failed"
	}
	seedTotal.WithLabelValues(result).Inc()
}

// observePublish records one publish attempt by outcome and its wall time.
func observePublish(result string, seconds float64) {
	if result == "" {
		result = "failed"
	}
	publishTotal.WithLabelValues(result).Inc()
	if seconds > 0 {
		publishDuration.Observe(seconds)
	}
}

// observeTask records one finished task attempt by outcome and wall time. A
// publish refusal is counted by observePublish, not here: the run succeeded.
func observeTask(result string, seconds float64) {
	if result == "" {
		result = "failed"
	}
	taskTotal.WithLabelValues(result).Inc()
	if seconds > 0 {
		taskDuration.Observe(seconds)
	}
}

// observeReconcile records the outcome of one reconcile.
func observeReconcile(phase string, seconds float64, failed bool) {
	if failed {
		phase = "error"
	}
	if phase == "" {
		phase = "unknown"
	}
	reconcileTotal.WithLabelValues(phase).Inc()
	reconcileDuration.Observe(seconds)
}

// setSandboxReady records the workspace's usability for the gauge.
func setSandboxReady(namespace, name string, ready bool) {
	value := 0.0
	if ready {
		value = 1
	}
	sandboxReady.WithLabelValues(namespace, name).Set(value)
}

// clearSandboxReady drops the series when the Workspace is deleted.
func clearSandboxReady(namespace, name string) {
	sandboxReady.DeleteLabelValues(namespace, name)
}

// setWorkspaceExposed records whether the declared service is published.
func setWorkspaceExposed(namespace, name string, exposed bool) {
	value := 0.0
	if exposed {
		value = 1
	}
	workspaceExposed.WithLabelValues(namespace, name).Set(value)
}

// clearWorkspaceExposed drops the series when the Workspace is deleted.
func clearWorkspaceExposed(namespace, name string) {
	workspaceExposed.DeleteLabelValues(namespace, name)
}

// observeSandboxCreate records one create attempt and how it ended.
func observeSandboxCreate(outcome string) {
	sandboxCreateTotal.WithLabelValues(outcome).Inc()
}

// observeSandboxDelete records one delete attempt and how it ended.
func observeSandboxDelete(outcome string) {
	sandboxDeleteTotal.WithLabelValues(outcome).Inc()
}
