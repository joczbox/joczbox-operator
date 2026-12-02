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
	"os"
	"reflect"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"
)

// TestParseShippedPolicyProfile reads the ConfigMap the deployment ships and
// asserts the fields the create call depends on.
func TestParseShippedPolicyProfile(t *testing.T) {
	data, err := os.ReadFile("../../config/bootstrap/policy-profile.yaml")
	if err != nil {
		t.Fatalf("read policy profile: %v", err)
	}
	var configMap struct {
		Data map[string]string `json:"data"`
	}
	if err := yaml.Unmarshal(data, &configMap); err != nil {
		t.Fatalf("parse ConfigMap: %v", err)
	}
	document, ok := configMap.Data["policy.yaml"]
	if !ok || strings.TrimSpace(document) == "" {
		t.Fatal("policy.yaml is missing from the ConfigMap")
	}

	policy, err := ParsePolicyProfile([]byte(document))
	if err != nil {
		t.Fatalf("parse policy: %v", err)
	}
	if policy.Version != 1 {
		t.Fatalf("version = %d, want 1", policy.Version)
	}
	if policy.Filesystem == nil || !policy.Filesystem.IncludeWorkdir {
		t.Fatalf("filesystem policy missing: %+v", policy.Filesystem)
	}
	if !contains(policy.Filesystem.ReadOnly, "/bin") {
		t.Fatalf("read-only paths = %v", policy.Filesystem.ReadOnly)
	}
	// The lab rule is deliberately absent: egress is provider-supplied, so the
	// base profile must not grant it (spec 005 R17).
	if _, ok := policy.NetworkPolicies["lab_inference"]; ok {
		t.Fatal("the base profile must not grant the lab host; the class profile does")
	}
	for _, key := range []string{"github", "forgejo"} {
		rule, ok := policy.NetworkPolicies[key]
		if !ok {
			t.Fatalf("network rule %q missing", key)
		}
		if len(rule.Endpoints) == 0 || len(rule.Binaries) == 0 {
			t.Fatalf("rule %q is not enforceable: %+v", key, rule)
		}
	}
	want := []string{"forgejo", "freshnews", "github"}
	keys := policy.NetworkPolicyKeys()
	if len(keys) != len(want) {
		t.Fatalf("network keys = %v, want %v", keys, want)
	}
	for i := range want {
		if keys[i] != want[i] {
			t.Fatalf("network keys = %v, want %v", keys, want)
		}
	}
}

func TestParsePolicyProfileRejectsInvalidInput(t *testing.T) {
	cases := map[string]string{
		"not yaml":              ": :",
		"no version":            "filesystem_policy:\n  include_workdir: true\n",
		"no sections":           "version: 1\n",
		"endpoint without port": "version: 1\nnetwork_policies:\n  x:\n    endpoints:\n      - host: example.com\n    binaries:\n      - path: /usr/bin/curl\n",
		"rule without binary":   "version: 1\nnetwork_policies:\n  x:\n    endpoints:\n      - host: example.com\n        port: 443\n",
	}
	for name, document := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := ParsePolicyProfile([]byte(document)); err == nil {
				t.Fatal("expected an error")
			}
		})
	}
}

func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

// TestPolicyProfileMatchesImageRepository compares the shipped profile with the
// policy the manual workflow used, field by field. The image repository is a
// sibling checkout, so the test skips where it is not present (CI) rather than
// failing for the wrong reason.
func TestPolicyProfileMatchesImageRepository(t *testing.T) {
	const imagePath = "../../../joczbox-image/scripts/k8s-sandbox-policy.yaml"
	source, err := os.ReadFile(imagePath)
	if err != nil {
		t.Skipf("joczbox-image checkout is not present: %v", err)
	}

	profile, err := os.ReadFile("../../config/bootstrap/policy-profile.yaml")
	if err != nil {
		t.Fatalf("read policy profile: %v", err)
	}
	var configMap struct {
		Data map[string]string `json:"data"`
	}
	if err := yaml.Unmarshal(profile, &configMap); err != nil {
		t.Fatalf("parse ConfigMap: %v", err)
	}

	want, err := ParsePolicyProfile(source)
	if err != nil {
		t.Fatalf("parse image policy: %v", err)
	}
	got, err := ParsePolicyProfile([]byte(configMap.Data["policy.yaml"]))
	if err != nil {
		t.Fatalf("parse shipped profile: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("the shipped profile drifted from %s\n got: %+v\nwant: %+v", imagePath, got, want)
	}
}
