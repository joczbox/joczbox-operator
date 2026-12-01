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

package controller

import (
	"strings"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	joczboxv1alpha1 "github.com/joczbox/joczbox-operator/api/v1alpha1"
)

// seedWorkspace is a workspace whose seed declaration is valid.
func seedWorkspace() *joczboxv1alpha1.Workspace {
	return &joczboxv1alpha1.Workspace{
		ObjectMeta: metav1.ObjectMeta{Name: "acme", Namespace: "joczbox"},
		Spec: joczboxv1alpha1.WorkspaceSpec{
			Org: "github.com/acme",
			Seed: joczboxv1alpha1.SeedSpec{
				Repos: []joczboxv1alpha1.SeedRepo{{Name: "repo-a", Revision: "main"}},
			},
		},
	}
}

func TestValidateMode(t *testing.T) {
	cases := []struct {
		name    string
		mode    joczboxv1alpha1.WorkspaceMode
		task    joczboxv1alpha1.TaskSpec
		wantErr bool
	}{
		{name: "default interactive", mode: ""},
		{name: "interactive", mode: joczboxv1alpha1.WorkspaceModeInteractive},
		{name: "interactive with a task block", mode: joczboxv1alpha1.WorkspaceModeInteractive, task: joczboxv1alpha1.TaskSpec{Repo: "x"}, wantErr: true},
		{name: "task with a seeded repo and change", mode: joczboxv1alpha1.WorkspaceModeTask, task: joczboxv1alpha1.TaskSpec{Repo: "repo-a", Change: "add-x"}},
		{name: "task without a change", mode: joczboxv1alpha1.WorkspaceModeTask, task: joczboxv1alpha1.TaskSpec{Repo: "repo-a"}, wantErr: true},
		{name: "unknown mode", mode: "batch", wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			workspace := seedWorkspace()
			workspace.Spec.Mode = tc.mode
			workspace.Spec.Task = tc.task
			err := validateMode(workspace)
			if tc.wantErr && err == nil {
				t.Fatal("expected a validation error")
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestValidateSeed(t *testing.T) {
	valid := joczboxv1alpha1.SeedSpec{
		Repos: []joczboxv1alpha1.SeedRepo{
			{Name: "repo-a", Revision: "main"},
			{Name: "repo-b"},
		},
		Context: joczboxv1alpha1.SeedContext{
			Ref:   "issue:42",
			Paths: []string{"docs/spec.md", "internal/controller"},
		},
	}

	cases := []struct {
		name    string
		mutate  func(*joczboxv1alpha1.SeedSpec)
		wantErr bool
	}{
		{name: "valid"},
		{name: "empty name", mutate: func(s *joczboxv1alpha1.SeedSpec) { s.Repos[0].Name = "" }, wantErr: true},
		{name: "invalid name", mutate: func(s *joczboxv1alpha1.SeedSpec) { s.Repos[0].Name = "Repo_A" }, wantErr: true},
		{name: "duplicate", mutate: func(s *joczboxv1alpha1.SeedSpec) { s.Repos[1].Name = s.Repos[0].Name }, wantErr: true},
		{name: "long revision", mutate: func(s *joczboxv1alpha1.SeedSpec) {
			s.Repos[0].Revision = strings.Repeat("a", maxRevisionLength+1)
		}, wantErr: true},
		{name: "too many repos", mutate: func(s *joczboxv1alpha1.SeedSpec) {
			s.Repos = make([]joczboxv1alpha1.SeedRepo, maxSeedRepos+1)
			for i := range s.Repos {
				s.Repos[i].Name = "repo-" + string(rune('a'+i))
			}
		}, wantErr: true},
		{name: "too many paths", mutate: func(s *joczboxv1alpha1.SeedSpec) {
			s.Context.Paths = make([]string, maxSeedContextPaths+1)
			for i := range s.Context.Paths {
				s.Context.Paths[i] = "f"
			}
		}, wantErr: true},
		{name: "absolute path", mutate: func(s *joczboxv1alpha1.SeedSpec) { s.Context.Paths[0] = "/etc/passwd" }, wantErr: true},
		{name: "escaping path", mutate: func(s *joczboxv1alpha1.SeedSpec) { s.Context.Paths[0] = "../secret" }, wantErr: true},
		{name: "empty path", mutate: func(s *joczboxv1alpha1.SeedSpec) { s.Context.Paths[0] = "" }, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			seed := valid
			if tc.mutate != nil {
				seed = joczboxv1alpha1.SeedSpec{
					Repos:   append([]joczboxv1alpha1.SeedRepo(nil), valid.Repos...),
					Context: joczboxv1alpha1.SeedContext{Ref: valid.Context.Ref, Paths: append([]string(nil), valid.Context.Paths...)},
				}
				tc.mutate(&seed)
			}
			err := validateSeed(seed)
			if tc.wantErr && err == nil {
				t.Fatal("expected a validation error")
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestValidatePublishRequest(t *testing.T) {
	withSeedStatus := func() *joczboxv1alpha1.Workspace {
		ws := seedWorkspace()
		ws.Status.Seed = &joczboxv1alpha1.SeedStatus{
			Repos: []joczboxv1alpha1.SeedRepoStatus{
				{Name: "repo-a", DefaultBranch: "main", Result: "Seeded"},
			},
		}
		return ws
	}

	cases := []struct {
		name    string
		value   string
		mutate  func(*joczboxv1alpha1.Workspace)
		wantErr bool
	}{
		{name: "empty is no request"},
		{name: "valid", value: "repo-a:task/003-seed"},
		{name: "no colon", value: "repo-a", wantErr: true},
		{name: "extra colon", value: "repo-a:task:more", wantErr: true},
		{name: "bad repo", value: "Repo_A:task/x", wantErr: true},
		{name: "empty branch", value: "repo-a:", wantErr: true},
		{name: "short branch", value: "repo-a:-x", wantErr: true},
		{name: "dots", value: "repo-a:task..x", wantErr: true},
		{name: "space", value: "repo-a:task x", wantErr: true},
		{name: "tilde", value: "repo-a:task~x", wantErr: true},
		{name: "undeclared repo", value: "repo-b:task/x", wantErr: true},
		{name: "default branch refused", value: "repo-a:main", wantErr: true},
		{
			name:  "default branch unknown is allowed until the gate",
			value: "repo-a:main",
			mutate: func(ws *joczboxv1alpha1.Workspace) {
				ws.Status.Seed = nil
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			workspace := withSeedStatus()
			if tc.mutate != nil {
				tc.mutate(workspace)
			}
			err := validatePublishRequest(workspace, tc.value)
			if tc.wantErr && err == nil {
				t.Fatal("expected a validation error")
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}
