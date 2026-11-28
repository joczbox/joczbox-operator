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

// Package guardrails holds the tests that prove S0's read-only, single-namespace
// claim from the shipped artifacts rather than from the code meant to honour it.
package guardrails

import (
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"
)

const (
	roleFile         = "../../config/rbac/role.yaml"
	configDir        = "../../config"
	defaultKustomize = "../../config/default/kustomization.yaml"
	controllerFile   = "../../internal/controller/workspace_controller.go"
	projectNamespace = "joczbox"
)

type policyRule struct {
	APIGroups       []string `json:"apiGroups"`
	Resources       []string `json:"resources"`
	Verbs           []string `json:"verbs"`
	NonResourceURLs []string `json:"nonResourceURLs"`
}

type roleManifest struct {
	Kind  string       `json:"kind"`
	Rules []policyRule `json:"rules"`
}

// readOnlyVerbs are the verbs a read-only operator may hold on any resource.
var readOnlyVerbs = map[string]bool{"get": true, "list": true, "watch": true}

// clusterScopedResources cannot be granted by a Role, so their presence in the
// generated role would mean the namespaced model silently does not hold.
var clusterScopedResources = map[string]bool{
	"namespaces":                true,
	"nodes":                     true,
	"persistentvolumes":         true,
	"customresourcedefinitions": true,
	"clusterroles":              true,
	"clusterrolebindings":       true,
	"tokenreviews":              true,
	"subjectaccessreviews":      true,
	"storageclasses":            true,
}

func loadRole(t *testing.T) roleManifest {
	t.Helper()
	path, err := filepath.Abs(roleFile)
	if err != nil {
		t.Fatalf("resolve %s: %v", roleFile, err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v (run make manifests)", path, err)
	}
	var parsed roleManifest
	if err := yaml.Unmarshal(data, &parsed); err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	if len(parsed.Rules) == 0 {
		t.Fatalf("%s has no rules", path)
	}
	return parsed
}

// TestManagerRoleIsNamespaced is the load-bearing assertion of the deployment
// model: the shipped permission object is a Role, so it cannot be bound outside
// one namespace.
func TestManagerRoleIsNamespaced(t *testing.T) {
	if kind := loadRole(t).Kind; kind != "Role" {
		t.Fatalf("%s is a %s; the single-namespace model requires a Role (run make manifests)", roleFile, kind)
	}
}

// TestRenderedRBACIsScoped asserts each resource carries at most its declared
// verbs: reads everywhere, the declared writes on secrets/rolebindings/status,
// the seed/publish Jobs the operator owns, and never a delete on a workload.
func TestRenderedRBACIsScoped(t *testing.T) {
	declaredWrites := map[string]map[string]bool{
		"secrets":           {"create": true, "update": true, "patch": true, "delete": true},
		"rolebindings":      {"create": true, "update": true, "patch": true, "delete": true},
		"jobs":              {"create": true, "update": true, "patch": true, "delete": true},
		"workspaces/status": {"update": true, "patch": true},
		"workspaces":        {"update": true},
	}
	for _, rule := range loadRole(t).Rules {
		for _, resource := range rule.Resources {
			for _, verb := range rule.Verbs {
				if readOnlyVerbs[verb] {
					continue
				}
				if declaredWrites[resource][verb] {
					continue
				}
				t.Errorf("rule for %v/%s grants undeclared verb %q", rule.APIGroups, resource, verb)
			}
		}
	}
}

// TestWritesAreLimitedToTheDeclaredSet pins the exact write surface. The seed and
// publish Jobs are the only workload kind the operator creates; they carry an
// owner reference to the Workspace so they cannot outlive it.
func TestWritesAreLimitedToTheDeclaredSet(t *testing.T) {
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
	want := []string{
		"jobs:create", "jobs:delete", "jobs:patch", "jobs:update",
		"rolebindings:create", "rolebindings:delete", "rolebindings:patch", "rolebindings:update",
		"secrets:create", "secrets:delete", "secrets:patch", "secrets:update",
		"workspaces/status:patch", "workspaces/status:update",
		"workspaces:update",
	}
	if len(writable) != len(want) {
		t.Fatalf("writable verbs = %v, want %v", writable, want)
	}
	for i := range want {
		if writable[i] != want[i] {
			t.Fatalf("writable verbs = %v, want %v", writable, want)
		}
	}
}

// TestNoClusterScopedAccess rejects any rule a Role cannot honour, and any
// non-resource URL grant (which only a ClusterRole can carry).
func TestNoClusterScopedAccess(t *testing.T) {
	for _, rule := range loadRole(t).Rules {
		if len(rule.NonResourceURLs) > 0 {
			t.Errorf("rule grants nonResourceURLs %v; a Role cannot", rule.NonResourceURLs)
		}
		for _, resource := range rule.Resources {
			if clusterScopedResources[resource] {
				t.Errorf("rule grants cluster-scoped resource %q", resource)
			}
		}
	}
}

// TestPermissionSurfaceIsMinimal asserts exactly the resources the operator reads or
// writes, so an accidental marker shows up as a test failure.
func TestPermissionSurfaceIsMinimal(t *testing.T) {
	got := map[string][]string{}
	for _, rule := range loadRole(t).Rules {
		for _, resource := range rule.Resources {
			got[resource] = append(got[resource], rule.Verbs...)
		}
	}
	want := map[string]bool{
		"secrets":           true,
		"configmaps":        true,
		"rolebindings":      true,
		"jobs":              true,
		"pods":              true,
		"imagestreams":      true,
		"imagestreamtags":   true,
		"workspaces":        true,
		"workspaces/status": true,
	}
	for resource := range got {
		if !want[resource] {
			t.Errorf("unexpected resource %q in the manager Role", resource)
		}
	}
	for resource := range want {
		if _, ok := got[resource]; !ok {
			t.Errorf("missing resource %q in the manager Role", resource)
		}
	}
}

// TestNoSandboxAccess asserts the operator holds no permission on the
// agent-sandbox CR: it lives outside the operator's namespace, and the gateway
// API is the source of truth for sandbox state.
func TestNoSandboxAccess(t *testing.T) {
	for _, rule := range loadRole(t).Rules {
		for _, group := range rule.APIGroups {
			if group == "agents.x-k8s.io" {
				t.Errorf("manager Role grants agents.x-k8s.io; S0 reads sandbox state from the gateway")
			}
		}
	}
}

// TestNoClusterScopedObjectsInBundle asserts the deploy bundle contains no
// ClusterRole or ClusterRoleBinding at all.
func TestNoClusterScopedObjectsInBundle(t *testing.T) {
	root, err := filepath.Abs(configDir)
	if err != nil {
		t.Fatalf("resolve %s: %v", configDir, err)
	}
	err = filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() || !strings.HasSuffix(path, ".yaml") {
			return nil
		}
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		for _, kind := range []string{"kind: ClusterRole\n", "kind: ClusterRoleBinding\n"} {
			if strings.Contains(string(data), kind) {
				t.Errorf("%s contains %q", path, strings.TrimSpace(kind))
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", root, err)
	}
}

// TestDeploymentTargetsOneNamespace asserts the deploy bundle pins the project
// namespace and leaves CRDs to `make install`.
func TestDeploymentTargetsOneNamespace(t *testing.T) {
	data, err := os.ReadFile(defaultKustomize)
	if err != nil {
		t.Fatalf("read %s: %v", defaultKustomize, err)
	}
	text := string(data)
	if !strings.Contains(text, "namespace: "+projectNamespace+"\n") {
		t.Errorf("%s does not pin namespace %q", defaultKustomize, projectNamespace)
	}
	if strings.Contains(text, "- ../crd") {
		t.Errorf("%s includes the CRDs; a namespaced deploy must not apply cluster-scoped objects", defaultKustomize)
	}
}

// TestNoFinalizerOnWorkspace asserts the controller manages no finalizers: S0
// deleting a Workspace must delete nothing.
func TestNoFinalizerOnWorkspace(t *testing.T) {
	source, err := os.ReadFile(controllerFile)
	if err != nil {
		t.Fatalf("read controller: %v", err)
	}
	for _, banned := range []string{"AddFinalizer", "RemoveFinalizer", "Finalizer ="} {
		if strings.Contains(string(source), banned) {
			t.Errorf("controller contains %q; S0 must not manage finalizers", banned)
		}
	}
}

// TestBootstrapRouteRoleIsRouteOnly asserts the bootstrap grant outside joczbox
// is a Role for the two route kinds, with no sandbox access and no cluster
// scope.
func TestBootstrapRouteRoleIsRouteOnly(t *testing.T) {
	data, err := os.ReadFile("../../config/bootstrap/gateway-route-role.yaml")
	if err != nil {
		t.Fatalf("read bootstrap role: %v", err)
	}
	documents := strings.Split(string(data), "\n---\n")
	var kinds []string
	for _, document := range documents {
		var parsed struct {
			Kind  string `json:"kind"`
			Rules []struct {
				APIGroups []string `json:"apiGroups"`
				Resources []string `json:"resources"`
				Verbs     []string `json:"verbs"`
			} `json:"rules"`
		}
		if err := yaml.Unmarshal([]byte(document), &parsed); err != nil {
			t.Fatalf("parse bootstrap role: %v", err)
		}
		if parsed.Kind == "" {
			continue
		}
		kinds = append(kinds, parsed.Kind)
		if parsed.Kind != "Role" && parsed.Kind != "RoleBinding" {
			t.Errorf("bootstrap contains a %s; the grant must stay namespaced", parsed.Kind)
		}
		for _, rule := range parsed.Rules {
			for _, resource := range rule.Resources {
				switch resource {
				case "httproutes", "backendtrafficpolicies":
				default:
					t.Errorf("bootstrap role grants %q", resource)
				}
			}
			verbs := strings.Join(rule.Verbs, ",")
			if strings.Contains(verbs, "deletecollection") {
				t.Error("bootstrap role must not grant deletecollection")
			}
		}
	}
	if len(kinds) != 2 {
		t.Fatalf("bootstrap documents = %v, want a Role and a RoleBinding", kinds)
	}
}

// TestRouteRBACLivesOnlyInBootstrap ensures the two route kinds are granted
// nowhere in the operator bundle: the grant depends on the dynamic gateway
// namespace and is applied by the bootstrap, not shipped by the operator.
func TestRouteRBACLivesOnlyInBootstrap(t *testing.T) {
	for _, rule := range loadRole(t).Rules {
		for _, resource := range rule.Resources {
			switch resource {
			case "httproutes", "backendtrafficpolicies":
				t.Errorf("manager Role grants %q; the route grant belongs in config/bootstrap only", resource)
			}
		}
	}

	bootstrap, err := os.ReadFile("../../config/bootstrap/gateway-route-role.yaml")
	if err != nil {
		t.Fatalf("read bootstrap role: %v", err)
	}
	for _, resource := range []string{"httproutes", "backendtrafficpolicies"} {
		if !strings.Contains(string(bootstrap), resource) {
			t.Errorf("bootstrap role does not grant %q", resource)
		}
	}
}
