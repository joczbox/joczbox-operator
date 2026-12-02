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
