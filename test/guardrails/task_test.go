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

// secretShapes are the credential forms a task artifact must never carry: the
// payload and result cross into a sandbox, and the result tail lands in status.
var secretShapes = []*regexp.Regexp{
	regexp.MustCompile(`ghp_[A-Za-z0-9]{20,}`),
	regexp.MustCompile(`github_pat_[A-Za-z0-9_]{20,}`),
	regexp.MustCompile(`glpat-[A-Za-z0-9_-]{20,}`),
	regexp.MustCompile(`AKIA[0-9A-Z]{16}`),
	regexp.MustCompile(`sk-[A-Za-z0-9]{20,}`),
	regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----`),
}

// taskTrees are the sources that carry the contract and its status.
var taskTrees = []string{
	"../../internal/task",
	"../../internal/controller",
	"../../api/v1alpha1",
}

// TestTaskArtifactsCarryNoCredential asserts the task contract, its fixtures and
// the controller that writes status never embed a credential.
func TestTaskArtifactsCarryNoCredential(t *testing.T) {
	for _, tree := range taskTrees {
		root, err := filepath.Abs(tree)
		if err != nil {
			t.Fatalf("resolve %s: %v", tree, err)
		}
		err = filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if entry.IsDir() || !strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, ".json") {
				return nil
			}
			data, readErr := os.ReadFile(path)
			if readErr != nil {
				return readErr
			}
			for _, shape := range secretShapes {
				if match := shape.Find(data); match != nil {
					t.Errorf("%s carries a credential shape (%s)", path, shape)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", tree, err)
		}
	}
}

// TestTaskFixturesArePlaceholders asserts the golden documents hold no
// credential and no real endpoint: they are published with the repository.
func TestTaskFixturesArePlaceholders(t *testing.T) {
	entries, err := os.ReadDir("../../internal/task/testdata")
	if err != nil {
		t.Fatalf("read testdata: %v", err)
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		path := filepath.Join("../../internal/task/testdata", entry.Name())
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		if strings.Contains(strings.ToUpper(string(data)), "AUTHORIZATION") {
			t.Errorf("%s carries an authorization header", path)
		}
	}
}
