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
	"testing"

	joczboxv1alpha1 "github.com/joczbox/joczbox-operator/api/v1alpha1"
)

func TestPlanSeed(t *testing.T) {
	declared := []joczboxv1alpha1.SeedRepo{
		{Name: "repo-b", Revision: "main"},
		{Name: "repo-a", Revision: "v1.2.0"},
	}

	cases := []struct {
		name     string
		recorded []joczboxv1alpha1.SeedRepoStatus
		want     map[string]bool
	}{
		{
			name: "new repositories need seeding",
			want: map[string]bool{"repo-a": true, "repo-b": true},
		},
		{
			name: "matching revisions are a no-op",
			recorded: []joczboxv1alpha1.SeedRepoStatus{
				{Name: "repo-a", RequestedRevision: "v1.2.0", Revision: "abc", Result: RepoSeeded},
				{Name: "repo-b", RequestedRevision: "main", Revision: "def", Result: RepoSeeded},
			},
			want: map[string]bool{"repo-a": false, "repo-b": false},
		},
		{
			name: "a changed revision re-seeds",
			recorded: []joczboxv1alpha1.SeedRepoStatus{
				{Name: "repo-a", RequestedRevision: "v1.1.0", Revision: "abc", Result: RepoSeeded},
				{Name: "repo-b", RequestedRevision: "main", Revision: "def", Result: RepoSeeded},
			},
			want: map[string]bool{"repo-a": true, "repo-b": false},
		},
		{
			name: "a failed repository retries",
			recorded: []joczboxv1alpha1.SeedRepoStatus{
				{Name: "repo-a", RequestedRevision: "v1.2.0", Revision: "", Result: RepoFailed},
				{Name: "repo-b", RequestedRevision: "main", Revision: "def", Result: RepoSeeded},
			},
			want: map[string]bool{"repo-a": true, "repo-b": false},
		},
		{
			name: "a repository with no recorded commit re-seeds",
			recorded: []joczboxv1alpha1.SeedRepoStatus{
				{Name: "repo-a", RequestedRevision: "v1.2.0", Revision: "", Result: RepoSeeded},
			},
			want: map[string]bool{"repo-a": true, "repo-b": true},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			plan := PlanSeed("github.com/acme", "", "", declared, tc.recorded, "/sandbox/src")
			if len(plan.Repos) != len(tc.want) {
				t.Fatalf("plan = %+v", plan.Repos)
			}
			for _, repo := range plan.Repos {
				if repo.NeedsSeed != tc.want[repo.Name] {
					t.Fatalf("%s: NeedsSeed = %v, want %v", repo.Name, repo.NeedsSeed, tc.want[repo.Name])
				}
				if repo.Dest != "/sandbox/src/github.com/acme/"+repo.Name {
					t.Fatalf("%s: dest = %q", repo.Name, repo.Dest)
				}
			}
			if plan.Empty() != !anyNeeded(tc.want) {
				t.Fatalf("Empty = %v, want %v", plan.Empty(), !anyNeeded(tc.want))
			}
		})
	}
}

func anyNeeded(want map[string]bool) bool {
	for _, needed := range want {
		if needed {
			return true
		}
	}
	return false
}

func TestPlanSeedIsDeterministic(t *testing.T) {
	declared := []joczboxv1alpha1.SeedRepo{
		{Name: "zeta", Revision: "main"},
		{Name: "alpha", Revision: "main"},
	}
	first := PlanSeed("github.com/acme", "", "", declared, nil, "")
	second := PlanSeed("github.com/acme", "", "", []joczboxv1alpha1.SeedRepo{
		{Name: "alpha", Revision: "main"},
		{Name: "zeta", Revision: "main"},
	}, nil, "")
	if first.Hash() != second.Hash() {
		t.Fatalf("hash depends on declaration order: %s != %s", first.Hash(), second.Hash())
	}
	if first.Repos[0].Name != "alpha" {
		t.Fatalf("plan is not sorted: %+v", first.Repos)
	}
}

func TestPlanSeedIgnoresDuplicatesAndBlanks(t *testing.T) {
	declared := []joczboxv1alpha1.SeedRepo{
		{Name: "repo-a", Revision: "main"},
		{Name: "repo-a", Revision: "other"},
		{Name: "", Revision: "main"},
	}
	plan := PlanSeed("github.com/acme", "", "", declared, nil, "")
	if len(plan.Repos) != 1 || plan.Repos[0].Name != "repo-a" {
		t.Fatalf("plan = %+v", plan.Repos)
	}
}

func TestRepoSpecsOnlyPending(t *testing.T) {
	plan := PlanSeed("github.com/acme", "", "", []joczboxv1alpha1.SeedRepo{
		{Name: "repo-a", Revision: "main"},
		{Name: "repo-b", Revision: "main"},
	}, []joczboxv1alpha1.SeedRepoStatus{
		{Name: "repo-a", RequestedRevision: "main", Revision: "abc", Result: RepoSeeded},
	}, "")
	specs := plan.RepoSpecs()
	if len(specs) != 1 || specs[0].Name != "repo-b" {
		t.Fatalf("specs = %+v", specs)
	}
}

func TestDefaultOwner(t *testing.T) {
	cases := map[string]string{
		"github.com/acme":            "acme",
		"github.com/joczbox/":        "joczbox",
		"forgejo.example.com": "forgejo.example.com",
		"":                           "",
	}
	for org, want := range cases {
		if got := DefaultOwner(org); got != want {
			t.Fatalf("DefaultOwner(%q) = %q, want %q", org, got, want)
		}
	}
}

func TestRepoURL(t *testing.T) {
	cases := []struct {
		name  string
		forge string
		owner string
		org   string
		repo  string
		want  string
	}{
		{"forgejo base and explicit owner", "https://forgejo.example.com", "forgejo", "github.com/joczbox", "repo-a",
			"https://forgejo.example.com/forgejo/repo-a.git"},
		{"forgejo base and default owner", "https://forgejo.example.com", "", "github.com/joczbox", "repo-a",
			"https://forgejo.example.com/joczbox/repo-a.git"},
		{"github default", "", "", "github.com/joczbox", "repo-a",
			"https://github.com/joczbox/repo-a.git"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := RepoURL(tc.forge, tc.owner, tc.org, tc.repo); got != tc.want {
				t.Fatalf("RepoURL = %q, want %q", got, tc.want)
			}
		})
	}
}
