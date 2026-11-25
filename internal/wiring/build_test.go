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

package wiring

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/joczbox/joczbox-operator/internal/hypershell"
)

// TestBuildFailsClosed covers the startup self-test: an incomplete
// configuration or an unreadable credential returns an error, which the manager
// logs while leaving the reconciler to report GatewayReachable=False.
func TestBuildFailsClosed(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatalf("add core scheme: %v", err)
	}
	reader := fake.NewClientBuilder().WithScheme(scheme).Build()
	ctx := context.Background()

	cases := map[string]Config{
		"no platform URL":   {GatewayName: "openshell"},
		"no gateway name":   {HypershellURL: "https://api.example"},
		"no credential yet": {HypershellURL: "https://api.example", GatewayName: "openshell"},
	}

	for name, cfg := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := Build(ctx, reader, cfg)
			if err == nil {
				t.Fatal("Build succeeded with an incomplete configuration")
			}
			if name == "no credential yet" && !errors.Is(err, hypershell.ErrNotFound) {
				t.Fatalf("error = %v, want hypershell.ErrNotFound", err)
			}
			if strings.Contains(err.Error(), "client-secret") && name != "no credential yet" {
				t.Fatalf("error leaks a credential key name: %v", err)
			}
		})
	}
}

// TestResolveWithRetryRetriesUntilReady covers the non-blocking startup path:
// failures are reported and retried with growing backoff, then the adapters are
// handed over exactly once.
func TestResolveWithRetryRetriesUntilReady(t *testing.T) {
	attempts := 0
	var delays []time.Duration
	want := &Adapters{}
	var ready *Adapters

	ResolveWithRetry(context.Background(),
		func(context.Context) (*Adapters, error) {
			attempts++
			if attempts < 3 {
				return nil, errors.New("platform unavailable")
			}
			return want, nil
		},
		func(adapters *Adapters) { ready = adapters },
		func(_ error, delay time.Duration) { delays = append(delays, delay) },
		Retry{Initial: time.Millisecond, Max: 5 * time.Millisecond},
	)

	if ready != want {
		t.Fatalf("onReady received %p, want %p", ready, want)
	}
	if attempts != 3 {
		t.Fatalf("attempts = %d, want 3", attempts)
	}
	if len(delays) != 2 || delays[0] != time.Millisecond || delays[1] != 2*time.Millisecond {
		t.Fatalf("delays = %v, want 1ms then 2ms", delays)
	}
}

// TestResolveWithRetryStopsOnCancel asserts a cancelled manager stops the loop
// instead of retrying into a dead process.
func TestResolveWithRetryStopsOnCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	calls := 0
	ResolveWithRetry(ctx,
		func(context.Context) (*Adapters, error) {
			calls++
			return nil, errors.New("platform unavailable")
		},
		nil, nil,
		Retry{Initial: time.Millisecond},
	)

	if calls != 1 {
		t.Fatalf("calls = %d, want 1: cancellation must stop the loop", calls)
	}
}

func TestRetryDefaults(t *testing.T) {
	initial, maxWait := Retry{}.normalized()
	if initial != 2*time.Second || maxWait != 60*time.Second {
		t.Fatalf("defaults = %v/%v, want 2s/60s", initial, maxWait)
	}

	initial, maxWait = Retry{Initial: 5 * time.Second, Max: time.Second}.normalized()
	if initial != 5*time.Second || maxWait != 60*time.Second {
		t.Fatalf("max below initial = %v/%v, want 5s/60s", initial, maxWait)
	}
}

// TestBuildReadsBothGrants proves the credential is fully consumed before the
// platform is contacted: with a readable Secret and an issuer that refuses
// discovery, the failure is the gateway lookup, not the credential.
func TestBuildReadsBothGrants(t *testing.T) {
	issuer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "no discovery here", http.StatusNotFound)
	}))
	defer issuer.Close()

	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatalf("add core scheme: %v", err)
	}
	credential := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "platform", Namespace: "joczbox"},
		Data: map[string][]byte{
			"client-id":     []byte("gateway-client"),
			"client-secret": []byte("gateway-secret"),
			"issuer":        []byte(issuer.URL),
			"audience":      []byte("openshell-gateway"),
		},
	}
	reader := fake.NewClientBuilder().WithScheme(scheme).WithObjects(credential).Build()

	_, err := Build(context.Background(), reader, Config{
		HypershellURL: "https://api.example",
		CredentialRef: types.NamespacedName{Namespace: "joczbox", Name: "platform"},
		GatewayName:   "openshell",
		Timeout:       2 * time.Second,
	})
	if err == nil {
		t.Fatal("Build succeeded without a reachable platform")
	}
	if !strings.Contains(err.Error(), "resolve gateway") {
		t.Fatalf("error = %v, want a gateway resolution failure", err)
	}
	if strings.Contains(err.Error(), "gateway-secret") {
		t.Fatalf("error leaks the client secret: %v", err)
	}
}
