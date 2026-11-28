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

package seed

import (
	"encoding/json"
	"testing"
)

// TestResultSchema pins the wire shape the operator parses from the Job's
// termination message.
func TestResultSchema(t *testing.T) {
	result := Result{
		Schema:     Schema,
		LayoutHash: "sha256:abc",
		Repos: []RepoResult{{
			Name: "repo-a", Revision: "a982bf9", DefaultBranch: "main", Result: RepoSeeded,
		}},
	}
	data, err := json.Marshal(result)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if decoded["schema"] != "joczbox.seed/v1" {
		t.Fatalf("schema = %v", decoded["schema"])
	}
	repos, ok := decoded["repos"].([]any)
	if !ok || len(repos) != 1 {
		t.Fatalf("repos = %v", decoded["repos"])
	}
	repo := repos[0].(map[string]any)
	for _, key := range []string{"name", "revision", "defaultBranch", "result"} {
		if _, ok := repo[key]; !ok {
			t.Fatalf("repo result is missing %q: %v", key, repo)
		}
	}
	if repo["result"] != RepoSeeded {
		t.Fatalf("result = %v", repo["result"])
	}
}
