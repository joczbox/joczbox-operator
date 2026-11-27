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
	"regexp"
	"strings"

	joczboxv1alpha1 "github.com/joczbox/joczbox-operator/api/v1alpha1"
)

// maxDNSLabel is the maximum length of a DNS label (RFC 1123).
const maxDNSLabel = 63

var dnsLabelRE = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)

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
	if strings.TrimSpace(ws.Spec.Org) == "" {
		return NewValidationError(joczboxv1alpha1.ReasonValidationFailed, "spec.org is required")
	}

	pinned := strings.TrimSpace(ws.Spec.Sandbox.Name)
	if pinned != "" && (len(pinned) > maxDNSLabel || !dnsLabelRE.MatchString(pinned)) {
		return NewValidationError(joczboxv1alpha1.ReasonValidationFailed,
			"spec.sandbox.name %q is not a DNS label", pinned)
	}

	if port := ws.Spec.Exposure.Port; port != 0 && (port < 1 || port > 65535) {
		return NewValidationError(joczboxv1alpha1.ReasonValidationFailed,
			"spec.exposure.port %d is not a TCP port", port)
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
