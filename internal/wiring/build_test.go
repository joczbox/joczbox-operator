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
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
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
