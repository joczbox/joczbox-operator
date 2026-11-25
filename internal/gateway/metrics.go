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

package gateway

import (
	"errors"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"sigs.k8s.io/controller-runtime/pkg/metrics"
)

var (
	// requestDuration isolates gateway latency from API-server latency.
	requestDuration = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "joczbox_gateway_request_duration_seconds",
		Help:    "OpenShell gateway request duration in seconds.",
		Buckets: []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 15},
	}, []string{"operation", "outcome"})

	// authFailures counts rejected credentials. A single failure should be
	// followed by one renewal; a growing rate means the credential itself is
	// wrong.
	authFailures = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "joczbox_gateway_auth_failures_total",
		Help: "OpenShell gateway requests rejected for authentication.",
	})
)

func init() {
	metrics.Registry.MustRegister(requestDuration, authFailures)
}

// observed times one gateway call and classifies its outcome.
func observed[T any](operation string, call func() (T, error)) (T, error) {
	start := time.Now()
	value, err := call()
	requestDuration.WithLabelValues(operation, outcome(err)).Observe(time.Since(start).Seconds())
	if errors.Is(err, ErrUnauthenticated) {
		authFailures.Inc()
	}
	return value, err
}

// outcome maps an adapter error onto a bounded label value.
func outcome(err error) string {
	switch {
	case err == nil:
		return "ok"
	case errors.Is(err, ErrNotFound):
		return "not_found"
	case errors.Is(err, ErrUnauthenticated):
		return "unauthenticated"
	case errors.Is(err, ErrUnavailable):
		return "unavailable"
	case errors.Is(err, ErrInvalid):
		return "invalid"
	case errors.Is(err, ErrAlreadyExists):
		return "already_exists"
	default:
		return "error"
	}
}
