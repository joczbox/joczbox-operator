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

func TestBuildLayout(t *testing.T) {
	layout := BuildLayout("github.com/acme", "", "")
	if layout.ProjectPath() != "/sandbox/src/github.com/acme" {
		t.Fatalf("project path = %q", layout.ProjectPath())
	}
	if layout.AgentsMDPath() != "/sandbox/src/github.com/acme/AGENTS.md" {
		t.Fatalf("agents path = %q", layout.AgentsMDPath())
	}
	if layout.WorktreePath() != "/sandbox/worktrees/github.com/acme" {
		t.Fatalf("worktree path = %q", layout.WorktreePath())
	}

	var config struct {
		Worktree struct {
			Directory string `json:"directory"`
		} `json:"worktree"`
	}
	if err := json.Unmarshal([]byte(layout.OpenCodeJSON), &config); err != nil {
		t.Fatalf("opencode.json is not JSON: %v", err)
	}
	if config.Worktree.Directory != "/sandbox/worktrees/github.com/acme" {
		t.Fatalf("worktree.directory = %q", config.Worktree.Directory)
	}
}

func TestLayoutHashIsStable(t *testing.T) {
	first := BuildLayout("github.com/acme", "/sandbox/src", "/sandbox/worktrees")
	second := BuildLayout("github.com/acme", "/sandbox/src", "/sandbox/worktrees")
	if first.Hash() != second.Hash() {
		t.Fatalf("hash is not stable: %s != %s", first.Hash(), second.Hash())
	}
	if first.Hash() == BuildLayout("github.com/other", "", "").Hash() {
		t.Fatal("hash does not include the org")
	}
	if first.Hash() == BuildLayout("github.com/acme", "/other/src", "/sandbox/worktrees").Hash() {
		t.Fatal("hash does not include the source root")
	}
}
