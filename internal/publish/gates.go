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
	"fmt"
	"os"
	"os/exec"
	"path"
	"regexp"
	"strconv"
	"strings"
)

// GateError is a delivery refusal. It names the contract reason so the operator
// can put it in status without parsing prose.
type GateError struct {
	Reason  string
	Message string
}

func (e *GateError) Error() string { return e.Message }

// DefaultDeniedPaths are repository paths an agent may not publish. Protected
// paths and branch protection are still server-side controls; this is the
// deterministic pre-push floor.
var DefaultDeniedPaths = []string{
	".github/",
	"CODEOWNERS",
	".opencode/",
	".uf/",
}

// GateRequest is the validated publish target and the policy it must satisfy.
type GateRequest struct {
	RepoPath string
	Base     string
	Branch   string
	// AllowedPaths is an allow list of repository-relative prefixes. Empty
	// means every path not denied is allowed.
	AllowedPaths []string
	// DeniedPaths overrides DefaultDeniedPaths when non-empty.
	DeniedPaths []string
}

// SecretScanner reports a secret in the branch history or the final tree.
type SecretScanner interface {
	Scan(ctx context.Context, repoPath, base, branch string) *GateError
}

// PreCommitRunner runs the repository's hooks over the changed files.
type PreCommitRunner interface {
	Run(ctx context.Context, repoPath string, files []string) *GateError
}

// Gates runs the ordered, deterministic checks that precede a push.
type Gates struct {
	Scanner   SecretScanner
	PreCommit PreCommitRunner
}

// ValidateTarget checks the request before any repository work: a branch must
// be a real ref and must not be the default branch.
func ValidateTarget(base, branch string) *GateError {
	if branch == "" {
		return &GateError{Reason: ReasonNotAhead, Message: "publish branch is empty"}
	}
	if base == "" {
		return &GateError{Reason: ReasonDefaultBranch, Message: "the repository default branch was not observed at seed time"}
	}
	if base == branch {
		return &GateError{Reason: ReasonDefaultBranch,
			Message: fmt.Sprintf("branch %q is the repository default; publish a task branch", branch)}
	}
	return nil
}

// CheckPaths rejects denied paths and, when an allow list is set, any path
// outside it.
func CheckPaths(changed, allowed, denied []string) *GateError {
	if len(denied) == 0 {
		denied = DefaultDeniedPaths
	}
	for _, file := range changed {
		clean := path.Clean(strings.TrimSpace(file))
		if clean == "." || clean == "" || strings.HasPrefix(clean, "../") || strings.HasPrefix(clean, "/") {
			return &GateError{Reason: ReasonPathDenied, Message: fmt.Sprintf("changed path %q is not repository-relative", file)}
		}
		for _, prefix := range denied {
			if pathMatches(clean, prefix) {
				return &GateError{Reason: ReasonPathDenied,
					Message: fmt.Sprintf("changed path %q is protected (%s)", clean, prefix)}
			}
		}
		if len(allowed) > 0 {
			permitted := false
			for _, prefix := range allowed {
				if pathMatches(clean, prefix) {
					permitted = true
					break
				}
			}
			if !permitted {
				return &GateError{Reason: ReasonPathDenied,
					Message: fmt.Sprintf("changed path %q is outside the declared allow list", clean)}
			}
		}
	}
	return nil
}

func pathMatches(file, prefix string) bool {
	prefix = strings.TrimSuffix(strings.TrimSpace(prefix), "/")
	return file == prefix || strings.HasPrefix(file, prefix+"/")
}

// CheckAhead requires the branch to contain at least one commit the base does
// not.
func CheckAhead(ctx context.Context, repoPath, base, branch string) *GateError {
	if err := ValidateTarget(base, branch); err != nil {
		return err
	}
	output, err := gitOutput(ctx, repoPath, "rev-list", "--count", base+".."+branch)
	if err != nil {
		return &GateError{Reason: ReasonNotAhead, Message: fmt.Sprintf("inspecting %s..%s: %v", base, branch, err)}
	}
	count, err := strconv.Atoi(strings.TrimSpace(output))
	if err != nil || count <= 0 {
		return &GateError{Reason: ReasonNotAhead,
			Message: fmt.Sprintf("branch %q has no commits ahead of %q", branch, base)}
	}
	return nil
}

// ChangedPaths lists the files the branch changes relative to its merge base
// with the target branch.
func ChangedPaths(ctx context.Context, repoPath, base, branch string) ([]string, error) {
	output, err := gitOutput(ctx, repoPath, "diff", "--name-only", base+"..."+branch)
	if err != nil {
		return nil, err
	}
	files := make([]string, 0)
	for _, line := range strings.Split(output, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			files = append(files, line)
		}
	}
	return files, nil
}

// Check runs every gate in order and returns the first refusal.
func (g Gates) Check(ctx context.Context, request GateRequest) *GateError {
	if err := ValidateTarget(request.Base, request.Branch); err != nil {
		return err
	}
	if err := CheckAhead(ctx, request.RepoPath, request.Base, request.Branch); err != nil {
		return err
	}
	changed, err := ChangedPaths(ctx, request.RepoPath, request.Base, request.Branch)
	if err != nil {
		return &GateError{Reason: ReasonDownloadFailed, Message: "cannot list changed paths: " + err.Error()}
	}
	if err := CheckPaths(changed, request.AllowedPaths, request.DeniedPaths); err != nil {
		return err
	}
	if g.Scanner != nil {
		if err := g.Scanner.Scan(ctx, request.RepoPath, request.Base, request.Branch); err != nil {
			return err
		}
	}
	if g.PreCommit != nil {
		if err := g.PreCommit.Run(ctx, request.RepoPath, changed); err != nil {
			return err
		}
	}
	return nil
}

// secretPatterns are high-signal credential shapes. They deliberately avoid a
// bare 40-character hex string: commit ids would match it constantly.
var secretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`-----BEGIN (RSA |EC |OPENSSH )?PRIVATE KEY-----`),
	regexp.MustCompile(`AKIA[0-9A-Z]{16}`),
	regexp.MustCompile(`ghp_[A-Za-z0-9]{36}`),
	regexp.MustCompile(`github_pat_[A-Za-z0-9_]{20,}`),
	regexp.MustCompile(`glpat-[A-Za-z0-9_-]{20,}`),
	regexp.MustCompile(`(?i)(forgejo|gitea)_token\s*[:=]\s*['"]?[A-Za-z0-9]{20,}`),
	regexp.MustCompile(`(?i)(api[_-]?key|secret|token|password)\s*[:=]\s*['"][A-Za-z0-9/+_-]{16,}['"]`),
}

// BuiltinScanner is a dependency-free secret scan used when gitleaks is not
// present in the publish image. It scans the added lines of base..branch and
// the final tree, so a secret committed and later removed is still refused.
type BuiltinScanner struct{}

// Scan implements SecretScanner.
func (BuiltinScanner) Scan(ctx context.Context, repoPath, base, branch string) *GateError {
	history, err := gitOutput(ctx, repoPath, "log", "-p", "--no-color", "--format=commit %H", base+".."+branch)
	if err != nil {
		return &GateError{Reason: ReasonDownloadFailed, Message: "scan history: " + err.Error()}
	}
	historyHit := scanLines(history, true)
	treeHit, err := scanTree(ctx, repoPath, branch)
	if err != nil {
		return &GateError{Reason: ReasonDownloadFailed, Message: "scan tree: " + err.Error()}
	}
	switch {
	case treeHit != "":
		return &GateError{Reason: ReasonSecretDetected, Message: "secret detected in the final tree: " + treeHit}
	case historyHit != "":
		return &GateError{Reason: ReasonSecretInHistory, Message: "secret detected in branch history: " + historyHit}
	}
	return nil
}

// scanTree scans every file in the branch tree with the same patterns. It is
// used instead of `git grep -E` because the patterns need Go's regexp syntax
// (inline case folding and non-capturing groups).
func scanTree(ctx context.Context, repoPath, branch string) (string, error) {
	listing, err := gitOutput(ctx, repoPath, "ls-tree", "-r", "--name-only", branch)
	if err != nil {
		return "", err
	}
	for _, file := range strings.Split(listing, "\n") {
		file = strings.TrimSpace(file)
		if file == "" {
			continue
		}
		content, err := gitOutput(ctx, repoPath, "show", branch+":"+file)
		if err != nil {
			continue
		}
		if strings.ContainsRune(content, '\x00') {
			continue
		}
		for _, line := range strings.Split(content, "\n") {
			for _, pattern := range secretPatterns {
				if pattern.MatchString(line) {
					return redactLine(file + ": " + line), nil
				}
			}
		}
	}
	return "", nil
}

// scanLines returns the first matching line. When addedOnly is set, only diff
// additions are considered (a removed secret line is not a new leak).
func scanLines(text string, addedOnly bool) string {
	for _, line := range strings.Split(text, "\n") {
		if addedOnly && !strings.HasPrefix(line, "+") {
			continue
		}
		candidate := strings.TrimPrefix(line, "+")
		for _, pattern := range secretPatterns {
			if pattern.MatchString(candidate) {
				return redactLine(candidate)
			}
		}
	}
	return ""
}

// redactLine keeps the match class but drops the value, so a refusal message
// never repeats a secret into status, events or logs.
func redactLine(line string) string {
	if len(line) > 120 {
		line = line[:120] + "…"
	}
	for _, pattern := range secretPatterns {
		line = pattern.ReplaceAllString(line, "[redacted]")
	}
	return strings.TrimSpace(line)
}

// ExecPreCommit runs the repository's pre-commit hooks when a configuration is
// present. A missing tool is not a refusal: the image may intentionally omit
// it, and the contract's other gates still apply.
type ExecPreCommit struct{}

// Run implements PreCommitRunner.
func (ExecPreCommit) Run(ctx context.Context, repoPath string, files []string) *GateError {
	if _, err := os.Stat(path.Join(repoPath, ".pre-commit-config.yaml")); err != nil {
		return nil
	}
	binary, err := exec.LookPath("pre-commit")
	if err != nil {
		return nil
	}
	args := append([]string{"run", "--files"}, files...)
	command := exec.CommandContext(ctx, binary, args...)
	command.Dir = repoPath
	output, err := command.CombinedOutput()
	if err != nil {
		message := strings.TrimSpace(string(output))
		if len(message) > 300 {
			message = message[:300]
		}
		return &GateError{Reason: ReasonPreCommitFailed, Message: "pre-commit failed: " + message}
	}
	return nil
}
