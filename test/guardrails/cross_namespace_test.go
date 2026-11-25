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

package guardrails

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"
)

const sandboxGrant = "../../config/cross-namespace/agent-sandbox-reader.yaml"

type grantDocument struct {
	Kind  string `json:"kind"`
	Rules []struct {
		APIGroups []string `json:"apiGroups"`
		Resources []string `json:"resources"`
		Verbs     []string `json:"verbs"`
	} `json:"rules"`
}

// TestSandboxGrantIsInert asserts the opt-in cross-namespace grant is not part
// of any deploy target: no kustomization references it, so `make deploy` cannot
// apply it by accident.
func TestSandboxGrantIsInert(t *testing.T) {
	root, err := filepath.Abs(configDir)
	if err != nil {
		t.Fatalf("resolve %s: %v", configDir, err)
	}
	err = filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() || filepath.Base(path) != "kustomization.yaml" {
			return nil
		}
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		if strings.Contains(string(data), "agent-sandbox-reader.yaml") {
			t.Errorf("%s includes the opt-in sandbox grant", path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", root, err)
	}
}

// TestSandboxGrantIsMinimal asserts that if it is applied, it is a namespaced,
// get-only grant rather than a cluster-wide read.
func TestSandboxGrantIsMinimal(t *testing.T) {
	data, err := os.ReadFile(sandboxGrant)
	if err != nil {
		t.Fatalf("read %s: %v", sandboxGrant, err)
	}
	if !strings.Contains(string(data), "namespace: __SANDBOX_NAMESPACE__") {
		t.Errorf("%s must carry the __SANDBOX_NAMESPACE__ placeholder so the grant names its target", sandboxGrant)
	}

	var kinds []string
	for _, document := range strings.Split(string(data), "\n---\n") {
		var parsed grantDocument
		if err := yaml.Unmarshal([]byte(document), &parsed); err != nil {
			t.Fatalf("parse %s: %v", sandboxGrant, err)
		}
		if parsed.Kind == "" {
			continue
		}
		kinds = append(kinds, parsed.Kind)
		if parsed.Kind != "Role" && parsed.Kind != "RoleBinding" {
			t.Errorf("%s contains a %s; cross-namespace access must stay namespaced", sandboxGrant, parsed.Kind)
		}
		for _, rule := range parsed.Rules {
			for _, verb := range rule.Verbs {
				if verb != "get" {
					t.Errorf("sandbox grant includes verb %q; get is enough for a corroboration read", verb)
				}
			}
			for _, resource := range rule.Resources {
				if resource != "sandboxes" {
					t.Errorf("sandbox grant includes resource %q", resource)
				}
			}
		}
	}

	if len(kinds) != 2 || kinds[0] != "Role" || kinds[1] != "RoleBinding" {
		t.Fatalf("documents = %v, want exactly a Role and a RoleBinding", kinds)
	}
}
