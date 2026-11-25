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

func TestVerifyRef(t *testing.T) {
	cases := []struct {
		secret    string
		namespace string
		wantNS    string
		wantName  string
	}{
		{"joczbox/joczbox-operator-oidc", "ignored", "joczbox", "joczbox-operator-oidc"},
		{"bare-name", "tenant-a", "tenant-a", "bare-name"},
		{"/leading-slash", "fallback", "fallback", "leading-slash"},
	}
	for _, tc := range cases {
		ref := verifyRef(tc.secret, tc.namespace)
		if ref.Namespace != tc.wantNS || ref.Name != tc.wantName {
			t.Errorf("verifyRef(%q, %q) = %s/%s, want %s/%s",
				tc.secret, tc.namespace, ref.Namespace, ref.Name, tc.wantNS, tc.wantName)
		}
	}
}

// TestRunVerifyRejectsIncompleteArgs covers the usage paths without a cluster.
func TestRunVerifyRejectsIncompleteArgs(t *testing.T) {
	cases := map[string][]string{
		"no platform URL": {"--gateway-name=example-gateway"},
		"no gateway name": {"--hypershell-url=https://api.example"},
		"unknown flag":    {"--nope"},
	}
	for name, args := range cases {
		t.Run(name, func(t *testing.T) {
			if code := runVerify(args); code != 2 {
				t.Fatalf("runVerify(%v) = %d, want 2", args, code)
			}
		})
	}
}
