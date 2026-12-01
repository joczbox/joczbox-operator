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
	"testing"

	joczboxv1alpha1 "github.com/joczbox/joczbox-operator/api/v1alpha1"
)

// taskWorkspace is a valid mode: task declaration.
func taskWorkspace() *joczboxv1alpha1.Workspace {
	workspace := seedWorkspace()
	workspace.Spec.Mode = joczboxv1alpha1.WorkspaceModeTask
	workspace.Spec.Task = joczboxv1alpha1.TaskSpec{Repo: "repo-a", Change: "add-x"}
	return workspace
}

// TestValidateTask pins the task-mode field rules: what must be present, what
// must be derived, and what must already be seeded.
func TestValidateTask(t *testing.T) {
	cases := []struct {
		name    string
		mutate  func(*joczboxv1alpha1.Workspace)
		wantErr bool
	}{
		{name: "valid"},
		{name: "missing repo", mutate: func(w *joczboxv1alpha1.Workspace) { w.Spec.Task.Repo = "" }, wantErr: true},
		{name: "missing change", mutate: func(w *joczboxv1alpha1.Workspace) { w.Spec.Task.Change = "" }, wantErr: true},
		{name: "change is not kebab-case", mutate: func(w *joczboxv1alpha1.Workspace) { w.Spec.Task.Change = "Add_X" }, wantErr: true},
		{name: "repo is not seeded", mutate: func(w *joczboxv1alpha1.Workspace) { w.Spec.Task.Repo = "other" }, wantErr: true},
		{name: "timeout above the bound", mutate: func(w *joczboxv1alpha1.Workspace) { w.Spec.Task.TimeoutSeconds = 7201 }, wantErr: true},
		{name: "timeout below the bound", mutate: func(w *joczboxv1alpha1.Workspace) { w.Spec.Task.TimeoutSeconds = 59 }, wantErr: true},
		{name: "explicit timeout in range", mutate: func(w *joczboxv1alpha1.Workspace) { w.Spec.Task.TimeoutSeconds = 600 }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			workspace := taskWorkspace()
			if tc.mutate != nil {
				tc.mutate(workspace)
			}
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

// TestTaskSpecEmptyCatchesEveryField pins that a new task field cannot silently
// escape the interactive-mode rejection.
func TestTaskSpecEmptyCatchesEveryField(t *testing.T) {
	if !taskSpecEmpty(joczboxv1alpha1.TaskSpec{}) {
		t.Fatal("the zero task block must be empty")
	}
	if taskSpecEmpty(joczboxv1alpha1.TaskSpec{Repo: "x"}) {
		t.Fatal("a repo must make the block non-empty")
	}
	if taskSpecEmpty(joczboxv1alpha1.TaskSpec{Change: "x"}) {
		t.Fatal("a change must make the block non-empty")
	}
	if taskSpecEmpty(joczboxv1alpha1.TaskSpec{TimeoutSeconds: 60}) {
		t.Fatal("a timeout must make the block non-empty")
	}
}
