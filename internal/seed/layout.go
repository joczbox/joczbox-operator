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
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"path"
)

// Layout is the org layout the seed step writes: the agent instructions live at
// the org root (written by the seed Job's oczjflow init), the project config
// points OpenCode at the worktree directory, and the worktree root exists.
type Layout struct {
	Org          string
	SrcRoot      string
	WorktreeRoot string
	OpenCodeJSON string
}

// opencodeProjectConfig is the org-root opencode.json content.
type opencodeProjectConfig struct {
	Worktree struct {
		Directory string `json:"directory"`
	} `json:"worktree"`
}

// BuildLayout renders the layout for an org. Paths are workspace paths, not
// host paths.
func BuildLayout(org, srcRoot, worktreeRoot string) Layout {
	if srcRoot == "" {
		srcRoot = DefaultSrcRoot
	}
	if worktreeRoot == "" {
		worktreeRoot = DefaultWorktreeRoot
	}
	var config opencodeProjectConfig
	config.Worktree.Directory = path.Join(worktreeRoot, org)
	encoded, _ := json.MarshalIndent(config, "", "  ")
	return Layout{
		Org:          org,
		SrcRoot:      srcRoot,
		WorktreeRoot: worktreeRoot,
		OpenCodeJSON: string(encoded) + "\n",
	}
}

// AgentsMDPath is where the org instructions live.
func (l Layout) AgentsMDPath() string {
	return path.Join(l.SrcRoot, l.Org, "AGENTS.md")
}

// ProjectPath is the org root an agent session starts in.
func (l Layout) ProjectPath() string {
	return path.Join(l.SrcRoot, l.Org)
}

// WorktreePath is the worktree directory for this org.
func (l Layout) WorktreePath() string {
	return path.Join(l.WorktreeRoot, l.Org)
}

// Hash is a stable identity for the generated layout, so re-applying it is a
// no-op until the content changes.
func (l Layout) Hash() string {
	payload, _ := json.Marshal([]string{l.Org, l.SrcRoot, l.WorktreeRoot, l.OpenCodeJSON})
	sum := sha256.Sum256(payload)
	return "sha256:" + hex.EncodeToString(sum[:])
}
