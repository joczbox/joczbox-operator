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

package publish

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// newGitRepo creates a repository with one commit on main and returns its path.
func newGitRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	runGit(t, dir, "init", "-q", "-b", "main")
	runGit(t, dir, "config", "user.email", "test@example.com")
	runGit(t, dir, "config", "user.name", "test")
	writeFile(t, dir, "README.md", "initial\n")
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-qm", "initial")
	return dir
}

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	command := exec.Command("git", append([]string{"-C", dir}, args...)...)
	command.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, output)
	}
	return strings.TrimSpace(string(output))
}

func writeFile(t *testing.T, dir, name, content string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestSanitiseRemovesHooksGraftsAndReplaceRefs(t *testing.T) {
	repo := newGitRepo(t)
	gitDir := filepath.Join(repo, ".git")

	hook := filepath.Join(gitDir, "hooks", "pre-commit")
	if err := os.MkdirAll(filepath.Dir(hook), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hook, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	grafts := filepath.Join(gitDir, "info", "grafts")
	if err := os.MkdirAll(filepath.Dir(grafts), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(grafts, []byte("deadbeef\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	commit := runGit(t, repo, "rev-parse", "HEAD")
	runGit(t, repo, "update-ref", "refs/replace/"+commit, commit)

	if err := Sanitise(context.Background(), repo); err != nil {
		t.Fatalf("Sanitise: %v", err)
	}

	if _, err := os.Stat(hook); !os.IsNotExist(err) {
		t.Fatal("hook survived sanitisation")
	}
	if entries, err := os.ReadDir(filepath.Join(gitDir, "hooks")); err != nil || len(entries) != 0 {
		t.Fatalf("hooks directory = %v, %v", entries, err)
	}
	if _, err := os.Stat(grafts); !os.IsNotExist(err) {
		t.Fatal("grafts survived sanitisation")
	}
	if refs := runGit(t, repo, "for-each-ref", "--format=%(refname)", "refs/replace"); refs != "" {
		t.Fatalf("replace refs survived: %q", refs)
	}
	if graph := runGit(t, repo, "config", "core.commitGraph"); graph != "false" {
		t.Fatalf("core.commitGraph = %q", graph)
	}
	if replace := runGit(t, repo, "config", "core.useReplaceRefs"); replace != "false" {
		t.Fatalf("core.useReplaceRefs = %q", replace)
	}
}

func TestSanitiseRejectsEscapingSymlinks(t *testing.T) {
	cases := map[string]string{
		"absolute": "/etc/passwd",
		"escaping": "../../etc/passwd",
	}
	for name, target := range cases {
		t.Run(name, func(t *testing.T) {
			repo := newGitRepo(t)
			if err := os.Symlink(target, filepath.Join(repo, "link")); err != nil {
				t.Fatal(err)
			}
			if err := Sanitise(context.Background(), repo); err == nil {
				t.Fatal("escaping symlink accepted")
			}
		})
	}
}

func TestSanitiseAllowsInternalSymlinks(t *testing.T) {
	repo := newGitRepo(t)
	writeFile(t, repo, "docs/target.md", "target\n")
	if err := os.Symlink("docs/target.md", filepath.Join(repo, "link")); err != nil {
		t.Fatal(err)
	}
	if err := Sanitise(context.Background(), repo); err != nil {
		t.Fatalf("internal symlink rejected: %v", err)
	}
}

func TestSanitiseRejectsNonRepository(t *testing.T) {
	if err := Sanitise(context.Background(), t.TempDir()); err == nil {
		t.Fatal("a directory that is not a repository was accepted")
	}
}

func TestStripTrailers(t *testing.T) {
	message := "feat: change\n\nBody line.\n\nSigned-off-by: Agent <agent@example.com>\nCo-authored-by: Agent <agent@example.com>\nAssisted-by: Model\n"
	got := StripTrailers(message)
	want := "feat: change\n\nBody line."
	if got != want {
		t.Fatalf("StripTrailers = %q, want %q", got, want)
	}
}
