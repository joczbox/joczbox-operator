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
	"reflect"
	"strings"
	"testing"
)

// TestInterfaceHasNoWriteMethods proves the read-only guarantee structurally:
// a write method must be added to a different interface in a later increment,
// which this test (and the CI guard) rejects.
func TestInterfaceHasNoWriteMethods(t *testing.T) {
	gatewayType := reflect.TypeOf((*Gateway)(nil)).Elem()

	allowed := map[string]bool{
		"Status":                   true,
		"GetSandbox":               true,
		"ListSandboxes":            true,
		"OpenShellWorkspaceExists": true,
		"ProviderExists":           true,
		"ListProviders":            true,
		"ListServices":             true,
		"PolicyStatus":             true,
	}

	for i := 0; i < gatewayType.NumMethod(); i++ {
		name := gatewayType.Method(i).Name
		if !allowed[name] {
			t.Errorf("Gateway gained method %q; S0 is read-only", name)
		}
		for _, prefix := range []string{"Create", "Update", "Patch", "Delete", "Apply", "Set", "Put"} {
			if strings.HasPrefix(name, prefix) {
				t.Errorf("Gateway method %q looks like a write", name)
			}
		}
	}

	if gatewayType.NumMethod() != len(allowed) {
		t.Errorf("Gateway has %d methods, want %d; update this test deliberately", gatewayType.NumMethod(), len(allowed))
	}
}
