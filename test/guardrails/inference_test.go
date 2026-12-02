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
	"regexp"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"
)

// bootstrapNamespace holds the remote inference credential. The operator must
// have no path to it: its Role is namespace-scoped to joczbox, and the deploy
// bundle must never add a grant that reaches elsewhere.
const bootstrapNamespace = "joczbox-bootstrap"

// TestNoAccessToBootstrapNamespace walks the deploy bundle for any reference to
// the bootstrap namespace or for a cluster-scoped grant that could reach it.
func TestNoAccessToBootstrapNamespace(t *testing.T) {
	root, err := filepath.Abs(configDir)
	if err != nil {
		t.Fatalf("resolve %s: %v", configDir, err)
	}
	// A cluster-scoped grant on secrets would reach every namespace, including
	// the bootstrap one; the namespaced model forbids it outright.
	clusterGrant := regexp.MustCompile(`(?m)^kind:\s*(ClusterRole|ClusterRoleBinding)\s*$`)
	secretsGrant := regexp.MustCompile(`(?m)^\s*-\s*secrets\s*$`)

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
		body := string(data)
		if strings.Contains(body, bootstrapNamespace) {
			t.Errorf("%s references %s; the operator must have no path to it", path, bootstrapNamespace)
		}
		if clusterGrant.MatchString(body) && secretsGrant.MatchString(body) {
			t.Errorf("%s grants secrets cluster-wide; that would reach %s", path, bootstrapNamespace)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", root, err)
	}
}

// inferenceProfile is the subset of a provider profile the guardrail checks.
type inferenceProfile struct {
	Category         string `json:"category"`
	InferenceCapable bool   `json:"inference_capable"`
	Credentials      []struct {
		EnvVars           []string `json:"env_vars"`
		Secret            bool     `json:"secret"`
		StablePlaceholder bool     `json:"stable_placeholder"`
	} `json:"credentials"`
	Endpoints []struct {
		Host string `json:"host"`
		Port int    `json:"port"`
	} `json:"endpoints"`
}

// TestInferenceProfilesDescribeTheirClass asserts the committed profiles are the
// ones the design expects: an inference-capable local profile with the lab ports
// and no credential, and a remote profile with exactly the one secret
// credential. Neither may carry a real address.
func TestInferenceProfilesDescribeTheirClass(t *testing.T) {
	private := regexp.MustCompile(`(?:^|[^0-9])(?:10\.|192\.168\.|172\.(?:1[6-9]|2[0-9]|3[01])\.)`)
	for _, name := range []string{"joczbox-local-llm-profile.yaml", "joczbox-remote-rh-enmaas-profile.yaml"} {
		path := filepath.Join("..", "..", "config", "bootstrap", name)
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		if private.Match(raw) {
			t.Errorf("%s carries a private address; the endpoint belongs in the site overlay", name)
		}
		if strings.Contains(strings.ToLower(string(raw)), "devshift") {
			t.Errorf("%s carries a real hosted endpoint", name)
		}
		var profile inferenceProfile
		if err := yaml.Unmarshal(raw, &profile); err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		if profile.Category != "Inference" || !profile.InferenceCapable {
			t.Errorf("%s: category=%q inference_capable=%v, want Inference/true", name, profile.Category, profile.InferenceCapable)
		}

		switch {
		case strings.Contains(name, "local"):
			if len(profile.Credentials) != 0 {
				t.Errorf("%s declares a credential; the lab host needs none", name)
			}
			ports := map[int]bool{}
			for _, endpoint := range profile.Endpoints {
				if endpoint.Host != "lab.example.com" {
					t.Errorf("%s: endpoint host %q is not the placeholder", name, endpoint.Host)
				}
				ports[endpoint.Port] = true
			}
			for _, want := range []int{8080, 8090, 11434} {
				if !ports[want] {
					t.Errorf("%s: the model, image-model and embedding ports are required; %d is missing", name, want)
				}
			}
		default:
			if len(profile.Credentials) != 1 ||
				len(profile.Credentials[0].EnvVars) != 1 ||
				profile.Credentials[0].EnvVars[0] != "ENMAAS_API_KEY" ||
				!profile.Credentials[0].Secret ||
				!profile.Credentials[0].StablePlaceholder {
				t.Errorf("%s: want exactly one secret ENMAAS_API_KEY credential with a stable placeholder", name)
			}
			ports := map[int]bool{}
			for _, endpoint := range profile.Endpoints {
				ports[endpoint.Port] = true
			}
			if !ports[443] {
				t.Errorf("%s: the hosted endpoint on 443 is missing", name)
			}
			if !ports[11434] {
				t.Errorf("%s: embeddings stay local in every class; the lab embedding port is missing", name)
			}
			if ports[8080] || ports[8090] {
				t.Errorf("%s: a remote sandbox must not reach the lab model or image-model ports", name)
			}
		}
	}
}
