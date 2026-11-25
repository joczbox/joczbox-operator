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

import "testing"

// TestOperatorNamespace pins the default that makes the manager's cache and its
// Role agree: the operator is contained to the namespace it runs in.
func TestOperatorNamespace(t *testing.T) {
	t.Setenv("POD_NAMESPACE", "tenant-a")
	if got := operatorNamespace(); got != "tenant-a" {
		t.Fatalf("operatorNamespace() = %q, want the pod namespace", got)
	}

	t.Setenv("POD_NAMESPACE", "")
	if got := operatorNamespace(); got != "joczbox" {
		t.Fatalf("operatorNamespace() = %q, want the joczbox default", got)
	}
}
