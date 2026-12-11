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

	joczboxv1alpha1 "github.com/joczbox/joczbox-operator/api/v1alpha1"
)

// reservedVolumeNames are the driver's own volume names; a user-declared
// volume colliding with one of these would produce an invalid pod spec.
var reservedVolumeNames = map[string]bool{
	"openshell-client-tls":          true,
	"openshell-upstream-proxy-auth": true,
	"openshell-sa-token":            true,
	"openshell-spiffe-workload-api": true,
	"sandbox-runtime":               true,
	"sandbox-state":                 true,
	"sandbox-bootstrap":             true,
	"sandbox-pod-identity":          true,
	"sandbox-proxy-ca":              true,
	"workspace":                     true,
}

// protectedMountPrefixes are mount paths the driver reserves for its own
// control trees and the managed workspace. Rejecting them keeps the sandbox
// bootable.
var protectedMountPrefixes = []string{
	"/sandbox",
	"/.openshell",
	"/var/run/secrets/openshell",
	"/run",
	"/proc",
	"/sys",
	"/dev",
	"/etc",
}

func isProtectedMountPath(path string) bool {
	for _, prefix := range protectedMountPrefixes {
		if path == prefix {
			return true
		}
		// "/sandbox" protects /sandbox/src/... etc.; a bare prefix
		// comparison against "/run" protects /run/... too, which is
		// stronger than needed but simpler and always safe.
		if strings.HasPrefix(path, prefix+"/") {
			return true
		}
	}
	return false
}

// validateVolumes checks spec.volumes. Claims are admitted at sandbox create
// by the installation's resource admission policy; the operator cannot and
// should not verify approval labels itself.
func validateVolumes(volumes []joczboxv1alpha1.WorkspaceVolume) error {
	seen := map[string]bool{}
	for i, v := range volumes {
		name := strings.TrimSpace(v.Name)
		if name == "" || len(name) > 63 {
			return NewValidationError(joczboxv1alpha1.ReasonValidationFailed, "spec.volumes[%d].name is required and at most 63 characters", i)
		}
		if reservedVolumeNames[name] {
			return NewValidationError(joczboxv1alpha1.ReasonValidationFailed, "spec.volumes[%d].name %q is reserved by the driver", i, name)
		}
		if seen[name] {
			return NewValidationError(joczboxv1alpha1.ReasonValidationFailed, "spec.volumes[%d].name %q is duplicated", i, name)
		}
		seen[name] = true
		claim := strings.TrimSpace(v.ClaimName)
		if claim == "" || len(claim) > 253 {
			return NewValidationError(joczboxv1alpha1.ReasonValidationFailed, "spec.volumes[%d].claimName is required and at most 253 characters", i)
		}
		mount := v.MountPath
		if !strings.HasPrefix(mount, "/") || strings.Contains(mount, "..") {
			return NewValidationError(joczboxv1alpha1.ReasonValidationFailed, "spec.volumes[%d].mountPath must be an absolute path without parent traversal", i)
		}
		if isProtectedMountPath(mount) {
			return NewValidationError(joczboxv1alpha1.ReasonValidationFailed, "spec.volumes[%d].mountPath %q is reserved by the driver or the system", i, mount)
		}
	}
	return nil
}

// BoundVolumesChanged reports whether the spec's volumes differ from the
// bound spec's volumes. Both pods are compared element-wise in order.
func BoundVolumesChanged(ws *joczboxv1alpha1.Workspace) bool {
	if ws.Status.BoundSpec == nil {
		return false
	}
	if len(ws.Spec.Volumes) != len(ws.Status.BoundSpec.Volumes) {
		return true
	}
	for i := range ws.Spec.Volumes {
		a, b := ws.Spec.Volumes[i], ws.Status.BoundSpec.Volumes[i]
		if a.Name != b.Name || a.ClaimName != b.ClaimName || a.MountPath != b.MountPath || a.ReadOnly != b.ReadOnly {
			return true
		}
	}
	return false
}

// validateVolumesImmutability mirrors the inference rule: attachments are
// fixed at create.
func validateVolumesImmutability(ws *joczboxv1alpha1.Workspace) error {
	if BoundVolumesChanged(ws) {
		return NewValidationError(joczboxv1alpha1.ReasonVolumesImmutable,
			"spec.volumes changed since this workspace was bound; attachments are fixed at create, so delete and recreate the sandbox")
	}
	return nil
}

// driverConfigFor builds the caller driver_config for the sandbox create
// call. Returns nil when no volumes are declared. The envelope is the
// public driver-keyed schema; see the Kubernetes driver's documented
// driver-config contract.
func driverConfigFor(ws *joczboxv1alpha1.Workspace) map[string]any {
	if len(ws.Spec.Volumes) == 0 {
		return nil
	}
	volumes := make([]any, 0, len(ws.Spec.Volumes))
	mounts := make([]any, 0, len(ws.Spec.Volumes))
	for _, v := range ws.Spec.Volumes {
		ro := v.ReadOnly
		volumes = append(volumes, map[string]any{
			"name": v.Name,
			"persistent_volume_claim": map[string]any{
				"claim_name": v.ClaimName,
				"read_only":  ro,
			},
		})
		mounts = append(mounts, map[string]any{
			"name":       v.Name,
			"mount_path": v.MountPath,
			"read_only":  ro,
		})
	}
	kubernetes := map[string]any{
		"volumes": volumes,
		"containers": map[string]any{
			"agent": map[string]any{
				"resources": map[string]any{
					"requests": map[string]any{},
					"limits":   map[string]any{},
				},
				"volume_mounts": mounts,
			},
		},
	}
	return map[string]any{"kubernetes": kubernetes}
}
