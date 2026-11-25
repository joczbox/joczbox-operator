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

// Package guardrails holds the tests that prove S0's read-only claim from the
// shipped artifacts rather than from the code that is meant to honour it.
package guardrails

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"
)

// roleFile is the RBAC the operator ships with.
const roleFile = "../../config/rbac/role.yaml"

type policyRule struct {
	APIGroups []string `json:"apiGroups"`
	Resources []string `json:"resources"`
	Verbs     []string `json:"verbs"`
}

type role struct {
	Rules []policyRule `json:"rules"`
}

// readOnlyVerbs are the verbs a read-only operator may hold on any resource.
var readOnlyVerbs = map[string]bool{"get": true, "list": true, "watch": true}

// statusVerbs are the verbs allowed on its own status subresource.
var statusVerbs = map[string]bool{"get": true, "list": true, "watch": true, "update": true, "patch": true}

func loadRole(t *testing.T) role {
	t.Helper()
	path, err := filepath.Abs(roleFile)
	if err != nil {
		t.Fatalf("resolve %s: %v", roleFile, err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v (run make manifests)", path, err)
	}
	var parsed role
	if err := yaml.Unmarshal(data, &parsed); err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	if len(parsed.Rules) == 0 {
		t.Fatalf("%s has no rules", path)
	}
	return parsed
}

// TestRenderedRBACIsReadOnly asserts the shipped ClusterRole grants no write
// verb except on the Workspace status subresource. This is the permission half
// of the US2 audit evidence.
func TestRenderedRBACIsReadOnly(t *testing.T) {
	for _, rule := range loadRole(t).Rules {
		for _, resource := range rule.Resources {
			allowed := readOnlyVerbs
			if resource == "workspaces/status" {
				allowed = statusVerbs
			}
			for _, verb := range rule.Verbs {
				if !allowed[verb] {
					t.Errorf("rule for %v/%s grants %q", rule.APIGroups, resource, verb)
				}
			}
		}
	}
}

// TestOnlyStatusIsWritable pins the exception: the operator may patch/update
// exactly one resource, its own status.
func TestOnlyStatusIsWritable(t *testing.T) {
	var writable []string
	for _, rule := range loadRole(t).Rules {
		for _, resource := range rule.Resources {
			for _, verb := range rule.Verbs {
				if verb == "update" || verb == "patch" || verb == "create" || verb == "delete" {
					writable = append(writable, resource+":"+verb)
				}
			}
		}
	}
	sort.Strings(writable)
	if len(writable) != 2 || writable[0] != "workspaces/status:patch" || writable[1] != "workspaces/status:update" {
		t.Fatalf("writable verbs = %v, want only workspaces/status patch and update", writable)
	}
}

// TestAgentSandboxIsObservedOnly asserts the operator cannot write the
// agent-sandbox Sandbox CR that OpenShell owns.
func TestAgentSandboxIsObservedOnly(t *testing.T) {
	found := false
	for _, rule := range loadRole(t).Rules {
		if !contains(rule.APIGroups, "agents.x-k8s.io") {
			continue
		}
		found = true
		for _, resource := range rule.Resources {
			if resource != "sandboxes" {
				t.Errorf("unexpected agents.x-k8s.io resource %q", resource)
			}
		}
		for _, verb := range rule.Verbs {
			if !readOnlyVerbs[verb] {
				t.Errorf("agents.x-k8s.io/sandboxes grants %q", verb)
			}
		}
	}
	if !found {
		t.Fatal("no agents.x-k8s.io rule: the Sandbox watch needs get/list/watch")
	}
}

// TestNoFinalizerOnWorkspace asserts the CRD carries no finalizer convention in
// the controller: S0 deleting a Workspace must delete nothing.
func TestNoFinalizerOnWorkspace(t *testing.T) {
	source, err := os.ReadFile("../../internal/controller/workspace_controller.go")
	if err != nil {
		t.Fatalf("read controller: %v", err)
	}
	for _, banned := range []string{"AddFinalizer", "RemoveFinalizer", "Finalizer ="} {
		if strings.Contains(string(source), banned) {
			t.Errorf("controller contains %q; S0 must not manage finalizers", banned)
		}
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
