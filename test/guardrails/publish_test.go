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
	"os"
	"reflect"
	"sort"
	"testing"

	"sigs.k8s.io/yaml"
)

const publishRBAC = "../../config/bootstrap/publish-rbac.yaml"

type rbacDocument struct {
	Kind  string `json:"kind"`
	Rules []struct {
		Resources     []string `json:"resources"`
		ResourceNames []string `json:"resourceNames"`
		Verbs         []string `json:"verbs"`
	} `json:"rules"`
}

// TestPublishJobsReadOnlyTheirCredentials pins the least-privilege boundary:
// the seed Job reads only the operator OIDC Secret; the publish Job reads the
// Forgejo Secret and the OIDC Secret. Neither reads the workspace runtime or
// the GitHub Secret.
func TestPublishJobsReadOnlyTheirCredentials(t *testing.T) {
	documents := loadRBAC(t)
	want := map[string][]string{
		"joczbox-seed":    {"joczbox-forgejo-ro", "joczbox-operator-oidc"},
		"joczbox-publish": {"joczbox-forgejo", "joczbox-operator-oidc"},
	}
	for _, document := range documents {
		if document.Kind != "Role" {
			continue
		}
		for _, rule := range document.Rules {
			if !reflect.DeepEqual(rule.Resources, []string{"secrets"}) {
				t.Fatalf("unexpected resource in publish RBAC: %v", rule.Resources)
			}
			if !reflect.DeepEqual(rule.Verbs, []string{"get"}) {
				t.Fatalf("publish RBAC must be get-only, got %v", rule.Verbs)
			}
			names := append([]string(nil), rule.ResourceNames...)
			sort.Strings(names)
			found := false
			for role, expected := range want {
				if reflect.DeepEqual(names, expected) {
					delete(want, role)
					found = true
					break
				}
			}
			if !found {
				t.Fatalf("unexpected Secret grant %v", names)
			}
		}
	}
	if len(want) != 0 {
		t.Fatalf("missing Role grants for %v", want)
	}
}

func loadRBAC(t *testing.T) []rbacDocument {
	t.Helper()
	payload, err := os.ReadFile(publishRBAC)
	if err != nil {
		t.Fatalf("read %s: %v", publishRBAC, err)
	}
	documents := make([]rbacDocument, 0)
	for _, chunk := range splitYAML(payload) {
		var document rbacDocument
		if err := yaml.Unmarshal(chunk, &document); err != nil {
			t.Fatalf("parse %s: %v", publishRBAC, err)
		}
		if document.Kind != "" {
			documents = append(documents, document)
		}
	}
	return documents
}

func splitYAML(payload []byte) [][]byte {
	chunks := make([][]byte, 0)
	current := make([]byte, 0)
	for _, line := range splitLines(string(payload)) {
		if line == "---" {
			if len(current) > 0 {
				chunks = append(chunks, append([]byte(nil), current...))
				current = current[:0]
			}
			continue
		}
		current = append(current, line...)
		current = append(current, '\n')
	}
	if len(current) > 0 {
		chunks = append(chunks, current)
	}
	return chunks
}

func splitLines(value string) []string {
	lines := make([]string, 0)
	start := 0
	for i := 0; i < len(value); i++ {
		if value[i] == '\n' {
			lines = append(lines, value[start:i])
			start = i + 1
		}
	}
	if start < len(value) {
		lines = append(lines, value[start:])
	}
	return lines
}
