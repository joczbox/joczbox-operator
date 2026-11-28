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
	"strings"
	"testing"
)

// taskBranch creates `task/x` from main with one commit changing the given
// files, and returns the repository path.
func taskBranch(t *testing.T, files map[string]string) string {
	t.Helper()
	repo := newGitRepo(t)
	runGit(t, repo, "checkout", "-q", "-b", "task/x")
	for name, content := range files {
		writeFile(t, repo, name, content)
	}
	runGit(t, repo, "add", ".")
	runGit(t, repo, "commit", "-qm", "task change")
	return repo
}

func TestValidateTarget(t *testing.T) {
	cases := []struct {
		name   string
		base   string
		branch string
		reason string
	}{
		{"valid", "main", "task/x", ""},
		{"default branch", "main", "main", ReasonDefaultBranch},
		{"missing base", "", "task/x", ReasonDefaultBranch},
		{"missing branch", "main", "", ReasonNotAhead},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateTarget(tc.base, tc.branch)
			if tc.reason == "" {
				if err != nil {
					t.Fatalf("unexpected refusal: %v", err)
				}
				return
			}
			if err == nil || err.Reason != tc.reason {
				t.Fatalf("reason = %v, want %s", err, tc.reason)
			}
		})
	}
}

func TestCheckAhead(t *testing.T) {
	ctx := context.Background()
	repo := taskBranch(t, map[string]string{"file.txt": "change\n"})
	if err := CheckAhead(ctx, repo, "main", "task/x"); err != nil {
		t.Fatalf("ahead branch refused: %v", err)
	}

	behind := newGitRepo(t)
	runGit(t, behind, "checkout", "-q", "-b", "task/empty")
	if err := CheckAhead(ctx, behind, "main", "task/empty"); err == nil || err.Reason != ReasonNotAhead {
		t.Fatalf("empty branch = %v, want %s", err, ReasonNotAhead)
	}
	if err := CheckAhead(ctx, repo, "main", "main"); err == nil || err.Reason != ReasonDefaultBranch {
		t.Fatalf("default branch = %v, want %s", err, ReasonDefaultBranch)
	}
}

func TestCheckPaths(t *testing.T) {
	cases := []struct {
		name    string
		changed []string
		allowed []string
		denied  []string
		reason  string
	}{
		{"ordinary file", []string{"internal/foo.go"}, nil, nil, ""},
		{"denied workflow", []string{".github/workflows/ci.yml"}, nil, nil, ReasonPathDenied},
		{"denied codeowners", []string{"CODEOWNERS"}, nil, nil, ReasonPathDenied},
		{"allow list hit", []string{"internal/foo.go"}, []string{"internal"}, nil, ""},
		{"outside allow list", []string{"cmd/main.go"}, []string{"internal"}, nil, ReasonPathDenied},
		{"escaping path", []string{"../etc/passwd"}, nil, nil, ReasonPathDenied},
		{"absolute path", []string{"/etc/passwd"}, nil, nil, ReasonPathDenied},
		{"custom deny", []string{"secret.txt"}, nil, []string{"secret.txt"}, ReasonPathDenied},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := CheckPaths(tc.changed, tc.allowed, tc.denied)
			if tc.reason == "" {
				if err != nil {
					t.Fatalf("unexpected refusal: %v", err)
				}
				return
			}
			if err == nil || err.Reason != tc.reason {
				t.Fatalf("reason = %v, want %s", err, tc.reason)
			}
		})
	}
}

func TestBuiltinScannerDetectsTreeSecret(t *testing.T) {
	repo := taskBranch(t, map[string]string{"config.txt": "token = \"ghp_" + strings.Repeat("a", 36) + "\"\n"})
	err := BuiltinScanner{}.Scan(context.Background(), repo, "main", "task/x")
	if err == nil || err.Reason != ReasonSecretDetected {
		t.Fatalf("scan = %v, want %s", err, ReasonSecretDetected)
	}
	if strings.Contains(err.Message, strings.Repeat("a", 36)) {
		t.Fatal("the refusal repeated the secret value")
	}
}

func TestBuiltinScannerDetectsRemovedHistorySecret(t *testing.T) {
	repo := newGitRepo(t)
	runGit(t, repo, "checkout", "-q", "-b", "task/x")
	writeFile(t, repo, "config.txt", "token = \"ghp_"+strings.Repeat("b", 36)+"\"\n")
	runGit(t, repo, "add", ".")
	runGit(t, repo, "commit", "-qm", "add secret")
	writeFile(t, repo, "config.txt", "clean\n")
	runGit(t, repo, "add", ".")
	runGit(t, repo, "commit", "-qm", "remove secret")

	err := BuiltinScanner{}.Scan(context.Background(), repo, "main", "task/x")
	if err == nil || err.Reason != ReasonSecretInHistory {
		t.Fatalf("scan = %v, want %s", err, ReasonSecretInHistory)
	}
}

func TestBuiltinScannerAcceptsCleanBranch(t *testing.T) {
	repo := taskBranch(t, map[string]string{"internal/foo.go": "package foo\n"})
	if err := (BuiltinScanner{}).Scan(context.Background(), repo, "main", "task/x"); err != nil {
		t.Fatalf("clean branch refused: %v", err)
	}
}

type fakeScanner struct{ refusal *GateError }

func (f fakeScanner) Scan(context.Context, string, string, string) *GateError { return f.refusal }

type fakePreCommit struct{ refusal *GateError }

func (f fakePreCommit) Run(context.Context, string, []string) *GateError { return f.refusal }

func TestGatesCheckOrderAndRefusals(t *testing.T) {
	repo := taskBranch(t, map[string]string{"internal/foo.go": "package foo\n"})
	ctx := context.Background()

	if err := (Gates{}).Check(ctx, GateRequest{RepoPath: repo, Base: "main", Branch: "task/x"}); err != nil {
		t.Fatalf("clean request refused: %v", err)
	}

	preexisting := &GateError{Reason: ReasonPreCommitFailed, Message: "hook failed"}
	err := (Gates{PreCommit: fakePreCommit{refusal: preexisting}}).
		Check(ctx, GateRequest{RepoPath: repo, Base: "main", Branch: "task/x"})
	if err == nil || err.Reason != ReasonPreCommitFailed {
		t.Fatalf("pre-commit = %v", err)
	}

	secret := &GateError{Reason: ReasonSecretDetected, Message: "secret"}
	err = (Gates{Scanner: fakeScanner{refusal: secret}}).
		Check(ctx, GateRequest{RepoPath: repo, Base: "main", Branch: "task/x"})
	if err == nil || err.Reason != ReasonSecretDetected {
		t.Fatalf("scanner = %v", err)
	}
}

func TestGatesRefuseDefaultBranchBeforeTouchingTheRepository(t *testing.T) {
	err := (Gates{}).Check(context.Background(), GateRequest{RepoPath: "/does/not/exist", Base: "main", Branch: "main"})
	if err == nil || err.Reason != ReasonDefaultBranch {
		t.Fatalf("default branch = %v", err)
	}
}
