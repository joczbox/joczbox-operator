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
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

// SanitiseError is a repository that cannot be made safe to read. It is a
// refusal, never a retry: the content is under agent control.
type SanitiseError struct {
	Path    string
	Message string
}

func (e *SanitiseError) Error() string {
	if e.Path == "" {
		return "repository sanitisation failed: " + e.Message
	}
	return fmt.Sprintf("repository sanitisation failed at %s: %s", e.Path, e.Message)
}

// Sanitise makes a downloaded repository safe to read before any ancestry or
// diff is trusted: it removes executable hooks, grafts, replace refs and
// alternates, disables the commit graph, and rejects symlinks that are absolute
// or escape the repository root.
//
// The runtime publish script performs the same steps; this function is the
// reference implementation and is used by the gate command and its tests.
func Sanitise(ctx context.Context, repoPath string) error {
	gitDir, err := gitOutput(ctx, repoPath, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return &SanitiseError{Path: repoPath, Message: "not a git repository"}
	}
	gitDir = strings.TrimSpace(gitDir)

	// Hooks run on the post host if they survive; remove them entirely.
	if err := os.RemoveAll(filepath.Join(gitDir, "hooks")); err != nil {
		return &SanitiseError{Path: gitDir, Message: "remove hooks: " + err.Error()}
	}
	if err := os.MkdirAll(filepath.Join(gitDir, "hooks"), 0o755); err != nil {
		return &SanitiseError{Path: gitDir, Message: "recreate hooks directory: " + err.Error()}
	}

	// Grafts and alternates redirect ancestry to objects outside the download.
	for _, name := range []string{"info/grafts", "objects/info/alternates"} {
		if err := os.Remove(filepath.Join(gitDir, name)); err != nil && !os.IsNotExist(err) {
			return &SanitiseError{Path: filepath.Join(gitDir, name), Message: err.Error()}
		}
	}

	// Replace refs can rewrite history under git read commands.
	refs, err := gitOutput(ctx, repoPath, "for-each-ref", "--format=%(refname)", "refs/replace")
	if err == nil {
		for _, ref := range strings.Fields(refs) {
			if _, delErr := gitOutput(ctx, repoPath, "update-ref", "-d", ref); delErr != nil {
				return &SanitiseError{Path: ref, Message: "delete replace ref: " + delErr.Error()}
			}
		}
	}

	// Belt and braces: the config itself disables the features even if a ref
	// reappears between the read and the push.
	for key, value := range map[string]string{
		"core.commitGraph":    "false",
		"core.useReplaceRefs": "false",
		"gc.auto":             "0",
	} {
		if _, err := gitOutput(ctx, repoPath, "config", key, value); err != nil {
			return &SanitiseError{Path: key, Message: err.Error()}
		}
	}

	root, err := filepath.Abs(repoPath)
	if err != nil {
		return &SanitiseError{Path: repoPath, Message: err.Error()}
	}
	walkErr := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() && entry.Name() == ".git" {
			return filepath.SkipDir
		}
		if entry.Type()&os.ModeSymlink == 0 {
			return nil
		}
		target, readErr := os.Readlink(path)
		if readErr != nil {
			return readErr
		}
		if unsafeSymlinkTarget(root, path, target) {
			return &SanitiseError{Path: path, Message: "symlink escapes the repository"}
		}
		return nil
	})
	if walkErr != nil {
		if sanitise, ok := walkErr.(*SanitiseError); ok {
			return sanitise
		}
		return &SanitiseError{Path: repoPath, Message: walkErr.Error()}
	}
	return nil
}

// unsafeSymlinkTarget reports whether a symlink points outside the repository.
func unsafeSymlinkTarget(root, linkPath, target string) bool {
	if filepath.IsAbs(target) {
		return true
	}
	resolved := filepath.Clean(filepath.Join(filepath.Dir(linkPath), target))
	root = filepath.Clean(root)
	return resolved != root && !strings.HasPrefix(resolved, root+string(os.PathSeparator))
}

var agentTrailerRE = regexp.MustCompile(`(?i)^(signed-off-by|co-authored-by|assisted-by|generated-by):`)

// StripTrailers removes agent-added identity trailers from a commit message.
// The publish path keeps the human author; an agent must not add a sign-off it
// cannot attest to.
func StripTrailers(message string) string {
	lines := strings.Split(strings.ReplaceAll(message, "\r\n", "\n"), "\n")
	kept := make([]string, 0, len(lines))
	for _, line := range lines {
		if agentTrailerRE.MatchString(strings.TrimSpace(line)) {
			continue
		}
		kept = append(kept, line)
	}
	for len(kept) > 0 && strings.TrimSpace(kept[len(kept)-1]) == "" {
		kept = kept[:len(kept)-1]
	}
	return strings.Join(kept, "\n")
}

// gitOutput runs git in a directory and returns stdout.
func gitOutput(ctx context.Context, dir string, args ...string) (string, error) {
	command := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	command.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_NO_REPLACE_OBJECTS=1")
	output, err := command.Output()
	if err != nil {
		if exit, ok := err.(*exec.ExitError); ok {
			return "", fmt.Errorf("git %s: %s", strings.Join(args, " "), strings.TrimSpace(string(exit.Stderr)))
		}
		return "", err
	}
	return string(output), nil
}
