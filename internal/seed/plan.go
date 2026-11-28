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
	"path"
	"sort"
	"strings"

	joczboxv1alpha1 "github.com/joczbox/joczbox-operator/api/v1alpha1"
)

const (
	// DefaultSrcRoot is where repositories are materialised in the workspace.
	DefaultSrcRoot = "/sandbox/src"
	// DefaultWorktreeRoot is where worktrees live.
	DefaultWorktreeRoot = "/sandbox/worktrees"
	// DefaultGitHubBase is the clone base when the spec names no forge.
	DefaultGitHubBase = "https://github.com"
)

// RepoPlan is the computed work for one repository.
type RepoPlan struct {
	Name             string
	Revision         string
	URL              string
	Dest             string
	RecordedRevision string
	// NeedsSeed is false when the recorded revision already matches the
	// declared one and the last attempt did not fail.
	NeedsSeed bool
}

// DefaultOwner returns the owner used in clone URLs: the last path segment of
// the org (github.com/joczbox -> joczbox).
func DefaultOwner(org string) string {
	trimmed := strings.TrimSuffix(strings.TrimSpace(org), "/")
	if trimmed == "" {
		return ""
	}
	if index := strings.LastIndex(trimmed, "/"); index >= 0 {
		return trimmed[index+1:]
	}
	return trimmed
}

// RepoURL builds the clone URL for one repository. The base is the declared
// forge URL (without a trailing slash) or GitHub; the owner falls back to the
// last segment of the org so a spec that only sets `org` keeps working.
func RepoURL(forgeURL, owner, org, repo string) string {
	base := strings.TrimSuffix(strings.TrimSpace(forgeURL), "/")
	if base == "" {
		base = DefaultGitHubBase
	}
	if owner == "" {
		owner = DefaultOwner(org)
	}
	return base + "/" + owner + "/" + repo + ".git"
}

// Plan is the seed work for a workspace, sorted by repository name so the hash
// and the Job name are stable.
type Plan struct {
	Repos []RepoPlan
}

// Empty reports whether every repository is already at its declared revision.
func (p Plan) Empty() bool {
	for _, repo := range p.Repos {
		if repo.NeedsSeed {
			return false
		}
	}
	return true
}

// Pending reports whether the plan has work.
func (p Plan) Pending() bool { return !p.Empty() }

// Hash is a stable identity for the requested revisions. It is used as the Job
// name suffix, so an unchanged plan never starts a second Job.
func (p Plan) Hash() string {
	lines := make([]string, 0, len(p.Repos))
	for _, repo := range p.Repos {
		lines = append(lines, repo.Name+"@"+repo.Revision+"@"+repo.URL)
	}
	sort.Strings(lines)
	sum := sha256.Sum256([]byte(strings.Join(lines, "\n")))
	return hex.EncodeToString(sum[:])
}

// PlanSeed compares the declared repositories with the recorded seed status.
// A repository needs seeding when it has no recorded commit, when the declared
// revision changed, or when the last attempt failed. Duplicates are ignored so
// the planner is total even if validation was bypassed.
//
// forgeURL and owner select the clone source; both are forge-neutral and do not
// change the destination layout under srcRoot.
func PlanSeed(org string, forgeURL, owner string, declared []joczboxv1alpha1.SeedRepo, recorded []joczboxv1alpha1.SeedRepoStatus, srcRoot string) Plan {
	if srcRoot == "" {
		srcRoot = DefaultSrcRoot
	}
	recordedByName := make(map[string]joczboxv1alpha1.SeedRepoStatus, len(recorded))
	for _, repo := range recorded {
		recordedByName[repo.Name] = repo
	}

	seen := make(map[string]struct{}, len(declared))
	repos := make([]RepoPlan, 0, len(declared))
	for _, repo := range declared {
		if repo.Name == "" {
			continue
		}
		if _, dup := seen[repo.Name]; dup {
			continue
		}
		seen[repo.Name] = struct{}{}

		previous := recordedByName[repo.Name]
		needs := previous.Revision == "" ||
			previous.RequestedRevision != repo.Revision ||
			previous.Result == RepoFailed

		repos = append(repos, RepoPlan{
			Name:             repo.Name,
			Revision:         repo.Revision,
			URL:              RepoURL(forgeURL, owner, org, repo.Name),
			Dest:             path.Join(srcRoot, org, repo.Name),
			RecordedRevision: previous.Revision,
			NeedsSeed:        needs,
		})
	}
	sort.Slice(repos, func(i, j int) bool { return repos[i].Name < repos[j].Name })
	return Plan{Repos: repos}
}

// RepoSpecs converts a plan's pending repositories into the Job input.
func (p Plan) RepoSpecs() []RepoSpec {
	specs := make([]RepoSpec, 0, len(p.Repos))
	for _, repo := range p.Repos {
		if !repo.NeedsSeed {
			continue
		}
		specs = append(specs, RepoSpec{Name: repo.Name, Revision: repo.Revision, URL: repo.URL, Dest: repo.Dest})
	}
	return specs
}
