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
	"net/url"
	"reflect"
	"regexp"
	"strings"

	joczboxv1alpha1 "github.com/joczbox/joczbox-operator/api/v1alpha1"
)

// maxDNSLabel is the maximum length of a DNS label (RFC 1123).
const maxDNSLabel = 63

// maxSandboxName is the gateway's sandbox-name limit.
const maxSandboxName = 19

// maxServiceName leaves room for the scope and sandbox in a 63-character host
// label: 19 + 2 + 19 + 2 + 21 = 63.
const maxServiceName = 21

// maxExposureServices bounds one workspace's published surfaces.
const maxExposureServices = 8

// Bounds for the seed declaration and the publish request. They mirror the CRD
// markers so a create or publish never carries a value the gateway or git would
// reject.
const (
	maxSeedRepos        = 10
	maxSeedContextPaths = 50
	maxSeedPathLength   = 256
	maxRevisionLength   = 128
	maxBranchLength     = 256
)

var dnsLabelRE = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)

// ownerRE matches a forge owner path segment (Forgejo/GitHub user or org).
var ownerRE = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// ResolveSandboxName returns the sandbox this workspace reports: the pinned
// name when set, otherwise the resource name. The result is never empty for a
// persisted resource.
func ResolveSandboxName(ws *joczboxv1alpha1.Workspace) string {
	if name := strings.TrimSpace(ws.Spec.Sandbox.Name); name != "" {
		return name
	}
	return ws.Name
}

// ValidateSpec checks the parts of the spec the operator depends on. CRD
// schema validation runs first; these checks exist so a malformed object can
// never reach a remote call, and so the confirmed-move rule is enforced.
//
// A failure is terminal for this generation: the controller records Valid=False
// and waits for the spec (or the confirmation annotation) to change.
func ValidateSpec(ws *joczboxv1alpha1.Workspace) error {
	if err := validateMode(ws); err != nil {
		return err
	}

	// The gateway caps a sandbox name at 19 characters. The name is the workspace
	// name (or the pinned one), so a long workspace would reach the gateway and
	// fail there — or, worse, two environments could converge on one sandbox.
	// Truncating is not an option: it would make the name ambiguous.
	if name := ResolveSandboxName(ws); len(name) > maxSandboxName {
		return NewValidationError(joczboxv1alpha1.ReasonSandboxNameTooLong,
			"resolved sandbox name %q is %d characters; the gateway limit is %d",
			name, len(name), maxSandboxName)
	}

	if strings.TrimSpace(ws.Spec.Org) == "" {
		return NewValidationError(joczboxv1alpha1.ReasonValidationFailed, "spec.org is required")
	}

	if err := validateSeed(ws.Spec.Seed); err != nil {
		return err
	}

	if err := validateVolumes(ws.Spec.Volumes); err != nil {
		return err
	}
	if err := validateVolumesImmutability(ws); err != nil {
		return err
	}

	pinned := strings.TrimSpace(ws.Spec.Sandbox.Name)
	if pinned != "" && (len(pinned) > maxDNSLabel || !dnsLabelRE.MatchString(pinned)) {
		return NewValidationError(joczboxv1alpha1.ReasonValidationFailed,
			"spec.sandbox.name %q is not a DNS label", pinned)
	}

	if target := strings.TrimSpace(ws.Spec.Devcontainer.Name); target != "" {
		if len(target) > maxSandboxName || !dnsLabelRE.MatchString(target) {
			return NewValidationError(joczboxv1alpha1.ReasonValidationFailed,
				"spec.devcontainer.name %q is not a DNS label of at most %d characters", target, maxSandboxName)
		}
		if target == ResolveSandboxName(ws) {
			return NewValidationError(joczboxv1alpha1.ReasonValidationFailed,
				"spec.devcontainer.name %q names this workspace's own sandbox", target)
		}
	}

	if port := ws.Spec.Exposure.Port; port != 0 && (port < 1 || port > 65535) {
		return NewValidationError(joczboxv1alpha1.ReasonValidationFailed,
			"spec.exposure.port %d is not a TCP port", port)
	}
	if err := validateExposureServices(ws.Spec.Exposure); err != nil {
		return err
	}

	if err := validateProviders(ws.Spec.Providers); err != nil {
		return err
	}

	if previous := boundSandboxName(ws); previous != "" && pinned != previous {
		if ws.Annotations[joczboxv1alpha1.AnnotationConfirmMove] != pinned {
			return NewValidationError(joczboxv1alpha1.ReasonSandboxMoveUnconfirmed,
				"spec.sandbox.name moves the workspace from %q to %q; annotate %s=%s to confirm the move",
				previous, pinned, joczboxv1alpha1.AnnotationConfirmMove, pinned)
		}
	}

	return nil
}

// validateExposureServices checks the additive service list and the
// single-service sugar. It cannot check the composed host label: that needs the
// installation's scope, so exposureTargetFor does it.
func validateExposureServices(exposure joczboxv1alpha1.Exposure) error {
	if len(exposure.Services) == 0 {
		if name := strings.TrimSpace(exposure.ServiceName); name != "" {
			if len(name) > maxServiceName || !dnsLabelRE.MatchString(name) {
				return NewValidationError(joczboxv1alpha1.ReasonValidationFailed,
					"spec.exposure.serviceName %q is not a DNS label of at most %d characters", name, maxServiceName)
			}
		}
		return nil
	}
	if len(exposure.Services) > maxExposureServices {
		return NewValidationError(joczboxv1alpha1.ReasonValidationFailed,
			"spec.exposure.services has %d entries; the limit is %d", len(exposure.Services), maxExposureServices)
	}
	seen := make(map[string]struct{}, len(exposure.Services))
	for i, service := range exposure.Services {
		name := strings.TrimSpace(service.Name)
		if name == "" {
			return NewValidationError(joczboxv1alpha1.ReasonValidationFailed,
				"spec.exposure.services[%d].name is required", i)
		}
		if len(name) > maxServiceName || !dnsLabelRE.MatchString(name) {
			return NewValidationError(joczboxv1alpha1.ReasonValidationFailed,
				"spec.exposure.services[%d].name %q is not a DNS label of at most %d characters", i, name, maxServiceName)
		}
		if _, duplicate := seen[name]; duplicate {
			return NewValidationError(joczboxv1alpha1.ReasonValidationFailed,
				"spec.exposure.services has duplicate name %q", name)
		}
		seen[name] = struct{}{}
		if service.Port < 1 || service.Port > 65535 {
			return NewValidationError(joczboxv1alpha1.ReasonValidationFailed,
				"spec.exposure.services[%d].port %d is not a TCP port", i, service.Port)
		}
		if origin := strings.TrimSpace(service.Origin); origin != "" {
			parsed, err := url.Parse(origin)
			if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
				return NewValidationError(joczboxv1alpha1.ReasonValidationFailed,
					"spec.exposure.services[%d].origin %q is not an http(s) URL", i, origin)
			}
		}
		switch service.AuthorizationMode {
		case "", "strip", "bearer":
		default:
			return NewValidationError(joczboxv1alpha1.ReasonValidationFailed,
				"spec.exposure.services[%d].authorizationMode %q is not strip or bearer", i, service.AuthorizationMode)
		}
	}
	return nil
}

// boundSandboxName is the sandbox recorded by the last validated spec.
func boundSandboxName(ws *joczboxv1alpha1.Workspace) string {
	if ws.Status.BoundSpec == nil {
		return ""
	}
	return strings.TrimSpace(ws.Status.BoundSpec.Sandbox.Name)
}

// validateProviders checks the declared provider names. The CRD enforces the
// same shape, but a create must never carry a name the gateway would reject,
// and the check also runs for an object admitted before the field existed.
func validateProviders(providers []string) error {
	if len(providers) > maxProviders {
		return NewValidationError(joczboxv1alpha1.ReasonValidationFailed,
			"spec.providers has %d entries; at most %d may be attached", len(providers), maxProviders)
	}
	for _, name := range providers {
		if name == "" {
			return NewValidationError(joczboxv1alpha1.ReasonValidationFailed,
				"spec.providers contains an empty provider name")
		}
		if len(name) > maxDNSLabel || !dnsLabelRE.MatchString(name) {
			return NewValidationError(joczboxv1alpha1.ReasonValidationFailed,
				"spec.providers entry %q is not a DNS label", name)
		}
	}
	return nil
}

// validateMode checks the declared purpose. Only interactive is implemented;
// task is reserved and rejected by name so the intent is visible.
func validateMode(ws *joczboxv1alpha1.Workspace) error {
	switch ws.Spec.Mode {
	case "", joczboxv1alpha1.WorkspaceModeInteractive:
		if !taskSpecEmpty(ws.Spec.Task) {
			return NewValidationError(joczboxv1alpha1.ReasonValidationFailed,
				"spec.task is only valid with mode %q", joczboxv1alpha1.WorkspaceModeTask)
		}
		return nil
	case joczboxv1alpha1.WorkspaceModeTask:
		return validateTask(ws)
	default:
		return NewValidationError(joczboxv1alpha1.ReasonValidationFailed,
			"spec.mode %q is not %q or %q", ws.Spec.Mode, joczboxv1alpha1.WorkspaceModeInteractive, joczboxv1alpha1.WorkspaceModeTask)
	}
}

// taskSpecEmpty reports whether the task block is untouched. Comparing the whole
// struct means a new field cannot silently escape the interactive-mode check.
func taskSpecEmpty(task joczboxv1alpha1.TaskSpec) bool {
	return reflect.DeepEqual(task, joczboxv1alpha1.TaskSpec{})
}

// taskChangeRE bounds an OpenSpec change name; the branch derives from it.
var taskChangeRE = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// validateTask checks a mode: task declaration. The CRD enforces the field
// shape; this rejects what would only fail later, after a sandbox exists.
func validateTask(ws *joczboxv1alpha1.Workspace) error {
	task := ws.Spec.Task
	if strings.TrimSpace(task.Repo) == "" {
		return NewValidationError(joczboxv1alpha1.ReasonValidationFailed,
			"spec.task.repo is required with mode %q", joczboxv1alpha1.WorkspaceModeTask)
	}
	if strings.TrimSpace(task.Change) == "" {
		return NewValidationError(joczboxv1alpha1.ReasonValidationFailed,
			"spec.task.change is required with mode %q", joczboxv1alpha1.WorkspaceModeTask)
	}
	if len(task.Change) > maxDNSLabel || !taskChangeRE.MatchString(task.Change) {
		return NewValidationError(joczboxv1alpha1.ReasonValidationFailed,
			"spec.task.change %q is not a kebab-case change name", task.Change)
	}
	if task.TimeoutSeconds != 0 && (task.TimeoutSeconds < 60 || task.TimeoutSeconds > 7200) {
		return NewValidationError(joczboxv1alpha1.ReasonValidationFailed,
			"spec.task.timeoutSeconds %d is outside 60..7200", task.TimeoutSeconds)
	}
	declared := false
	for _, repo := range ws.Spec.Seed.Repos {
		if repo.Name == task.Repo {
			declared = true
			break
		}
	}
	if !declared {
		return NewValidationError(joczboxv1alpha1.ReasonValidationFailed,
			"spec.task.repo %q is not declared in spec.seed.repos", task.Repo)
	}
	return nil
}

// validateSeed checks the declared repositories and context. The CRD enforces
// the same shape; this runs so a create never carries a value the seed Job
// would have to guess about.
func validateSeed(seed joczboxv1alpha1.SeedSpec) error {
	if forge := strings.TrimSpace(seed.ForgeURL); forge != "" {
		if !strings.HasPrefix(forge, "https://") || strings.HasSuffix(forge, "/") ||
			strings.ContainsAny(forge, " \t\r\n") {
			return NewValidationError(joczboxv1alpha1.ReasonValidationFailed,
				"spec.seed.forgeURL %q must be an https URL without a trailing slash", forge)
		}
	}
	if owner := strings.TrimSpace(seed.Owner); owner != "" {
		if len(owner) > maxRevisionLength || !ownerRE.MatchString(owner) {
			return NewValidationError(joczboxv1alpha1.ReasonValidationFailed,
				"spec.seed.owner %q is not a valid repository owner", owner)
		}
	}
	if len(seed.Repos) > maxSeedRepos {
		return NewValidationError(joczboxv1alpha1.ReasonValidationFailed,
			"spec.seed.repos has %d entries; at most %d may be seeded", len(seed.Repos), maxSeedRepos)
	}
	seen := make(map[string]struct{}, len(seed.Repos))
	for _, repo := range seed.Repos {
		if repo.Name == "" {
			return NewValidationError(joczboxv1alpha1.ReasonValidationFailed,
				"spec.seed.repos contains an empty repository name")
		}
		if len(repo.Name) > maxDNSLabel || !dnsLabelRE.MatchString(repo.Name) {
			return NewValidationError(joczboxv1alpha1.ReasonValidationFailed,
				"spec.seed.repos entry %q is not a DNS label", repo.Name)
		}
		if _, dup := seen[repo.Name]; dup {
			return NewValidationError(joczboxv1alpha1.ReasonValidationFailed,
				"spec.seed.repos declares %q more than once", repo.Name)
		}
		seen[repo.Name] = struct{}{}
		if len(repo.Revision) > maxRevisionLength {
			return NewValidationError(joczboxv1alpha1.ReasonValidationFailed,
				"spec.seed.repos entry %q revision is longer than %d characters", repo.Name, maxRevisionLength)
		}
	}

	if len(seed.Context.Paths) > maxSeedContextPaths {
		return NewValidationError(joczboxv1alpha1.ReasonValidationFailed,
			"spec.seed.context.paths has %d entries; at most %d may be staged", len(seed.Context.Paths), maxSeedContextPaths)
	}
	for _, path := range seed.Context.Paths {
		if path == "" || len(path) > maxSeedPathLength {
			return NewValidationError(joczboxv1alpha1.ReasonValidationFailed,
				"spec.seed.context.paths entry %q is empty or longer than %d characters", path, maxSeedPathLength)
		}
		if !isRelativeRepoPath(path) {
			return NewValidationError(joczboxv1alpha1.ReasonValidationFailed,
				"spec.seed.context.paths entry %q must be relative and stay inside the repository", path)
		}
	}
	return nil
}

// isRelativeRepoPath rejects absolute paths and any path segment that escapes
// the repository root.
func isRelativeRepoPath(path string) bool {
	if strings.HasPrefix(path, "/") || strings.HasPrefix(path, "~") {
		return false
	}
	for _, segment := range strings.Split(path, "/") {
		if segment == ".." {
			return false
		}
	}
	return true
}

// validatePublishRequest checks a publish annotation value. It is called from
// the reconcile path (not ValidateSpec) because it depends on the observed seed
// status, not only on the spec.
func validatePublishRequest(ws *joczboxv1alpha1.Workspace, value string) error {
	if value == "" {
		return nil
	}
	parts := strings.Split(value, ":")
	if len(parts) != 2 {
		return NewValidationError(joczboxv1alpha1.ReasonValidationFailed,
			"publish value %q must be <repo>:<branch>", value)
	}
	repo, branch := parts[0], parts[1]
	if len(repo) > maxDNSLabel || !dnsLabelRE.MatchString(repo) {
		return NewValidationError(joczboxv1alpha1.ReasonValidationFailed,
			"publish repo %q is not a DNS label", repo)
	}
	if err := validateBranchRef(branch); err != nil {
		return err
	}
	if !declaredSeedRepo(ws, repo) {
		return NewValidationError(joczboxv1alpha1.ReasonValidationFailed,
			"publish repo %q is not declared in spec.seed.repos", repo)
	}
	if base, ok := observedDefaultBranch(ws, repo); ok && base == branch {
		return NewValidationError(joczboxv1alpha1.ReasonValidationFailed,
			"publish branch %q is the repository default branch; publish a task branch", branch)
	}
	return nil
}

// validateBranchRef applies the ref-name rules git enforces, so the Job never
// receives a ref that git would refuse.
func validateBranchRef(branch string) error {
	if branch == "" || len(branch) > maxBranchLength {
		return NewValidationError(joczboxv1alpha1.ReasonValidationFailed,
			"publish branch is empty or longer than %d characters", maxBranchLength)
	}
	if branch == "HEAD" || strings.HasPrefix(branch, "-") || strings.HasPrefix(branch, "/") || strings.HasSuffix(branch, "/") {
		return NewValidationError(joczboxv1alpha1.ReasonValidationFailed,
			"publish branch %q is not a valid ref", branch)
	}
	for _, forbidden := range []string{"..", " ", "~", "^", ":", "?", "*", "[", "\\", "@{"} {
		if strings.Contains(branch, forbidden) {
			return NewValidationError(joczboxv1alpha1.ReasonValidationFailed,
				"publish branch %q contains %q", branch, forbidden)
		}
	}
	return nil
}

// declaredSeedRepo reports whether the repository is declared for seeding.
func declaredSeedRepo(ws *joczboxv1alpha1.Workspace, name string) bool {
	for _, repo := range ws.Spec.Seed.Repos {
		if repo.Name == name {
			return true
		}
	}
	return false
}

// observedDefaultBranch returns the default branch recorded at seed time.
func observedDefaultBranch(ws *joczboxv1alpha1.Workspace, name string) (string, bool) {
	if ws.Status.Seed == nil {
		return "", false
	}
	for _, repo := range ws.Status.Seed.Repos {
		if repo.Name == name && repo.DefaultBranch != "" {
			return repo.DefaultBranch, true
		}
	}
	return "", false
}
