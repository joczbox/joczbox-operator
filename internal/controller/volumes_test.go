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

	joczboxv1alpha1 "github.com/joczbox/joczbox-operator/api/v1alpha1"
)

func volume(name, claim, mount string, readOnly bool) joczboxv1alpha1.WorkspaceVolume {
	return joczboxv1alpha1.WorkspaceVolume{Name: name, ClaimName: claim, MountPath: mount, ReadOnly: readOnly}
}

func TestValidateVolumesOK(t *testing.T) {
	vs := []joczboxv1alpha1.WorkspaceVolume{
		volume("project", "project-jumpstarter", "/wip", false),
		volume("ref", "readonly-ref", "/opt/ref", true),
	}
	if err := validateVolumes(vs); err != nil {
		t.Fatalf("validateVolumes() = %v", err)
	}
}

func TestValidateVolumesRejects(t *testing.T) {
	cases := []struct {
		name string
		vs   []joczboxv1alpha1.WorkspaceVolume
	}{
		{"reserved name", []joczboxv1alpha1.WorkspaceVolume{volume("workspace", "c", "/wip", false)}},
		{"reserved bootstrap", []joczboxv1alpha1.WorkspaceVolume{volume("sandbox-bootstrap", "c", "/wip", false)}},
		{"duplicate name", []joczboxv1alpha1.WorkspaceVolume{volume("a", "c1", "/a", false), volume("a", "c2", "/b", false)}},
		{"empty name", []joczboxv1alpha1.WorkspaceVolume{volume("", "c", "/wip", false)}},
		{"long name", []joczboxv1alpha1.WorkspaceVolume{volume(strings.Repeat("a", 64), "c", "/wip", false)}},
		{"empty claim", []joczboxv1alpha1.WorkspaceVolume{volume("a", "", "/wip", false)}},
		{"relative mount", []joczboxv1alpha1.WorkspaceVolume{volume("a", "c", "wip", false)}},
		{"dotdot mount", []joczboxv1alpha1.WorkspaceVolume{volume("a", "c", "/wip/../etc", false)}},
		{"/sandbox mount", []joczboxv1alpha1.WorkspaceVolume{volume("a", "c", "/sandbox/src", false)}},
		{"/sandbox exact", []joczboxv1alpha1.WorkspaceVolume{volume("a", "c", "/sandbox", false)}},
		{"/run mount", []joczboxv1alpha1.WorkspaceVolume{volume("a", "c", "/run/secrets", false)}},
		{"/.openshell mount", []joczboxv1alpha1.WorkspaceVolume{volume("a", "c", "/.openshell", false)}},
		{"/etc mount", []joczboxv1alpha1.WorkspaceVolume{volume("a", "c", "/etc/foo", false)}},
		{"/.openshell nested", []joczboxv1alpha1.WorkspaceVolume{volume("a", "c", "/.openshell/secret", false)}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := validateVolumes(tc.vs); err == nil {
				t.Fatal("validateVolumes() = nil, want error")
			}
		})
	}
}

func TestDriverConfigForNilWhenNoVolumes(t *testing.T) {
	workspace := testWorkspace()
	if got := driverConfigFor(workspace); got != nil {
		t.Fatalf("driverConfigFor() = %v, want nil", got)
	}
}

func TestDriverConfigForBuildsEnvelope(t *testing.T) {
	workspace := testWorkspace()
	workspace.Spec.Volumes = []joczboxv1alpha1.WorkspaceVolume{
		volume("project", "project-jumpstarter", "/wip", false),
	}
	got := driverConfigFor(workspace)
	if got == nil {
		t.Fatal("driverConfigFor() = nil")
	}
	k8s, ok := got["kubernetes"].(map[string]any)
	if !ok {
		t.Fatalf("driverConfigFor() missing kubernetes key")
	}
	vo, ok := k8s["volumes"].([]any)
	if !ok || len(vo) != 1 {
		t.Fatalf("volumes = %v", k8s["volumes"])
	}
	v := vo[0].(map[string]any)
	if v["name"] != "project" {
		t.Fatalf("volume name = %v", v["name"])
	}
	pvc := v["persistent_volume_claim"].(map[string]any)
	if pvc["claim_name"] != "project-jumpstarter" || pvc["read_only"] != false {
		t.Fatalf("pvc = %v", pvc)
	}
	m := k8s["containers"].(map[string]any)["agent"].(map[string]any)["volume_mounts"].([]any)[0].(map[string]any)
	if m["name"] != "project" || m["mount_path"] != "/wip" || m["read_only"] != false {
		t.Fatalf("mount = %v", m)
	}
}

func TestValidateVolumesImmutability(t *testing.T) {
	workspace := testWorkspace()
	workspace.Spec.Volumes = []joczboxv1alpha1.WorkspaceVolume{volume("project", "claim", "/wip", false)}
	workspace.Status.BoundSpec = &joczboxv1alpha1.WorkspaceSpec{
		Org:     workspace.Spec.Org,
		Volumes: []joczboxv1alpha1.WorkspaceVolume{volume("project", "claim", "/wip", false)},
	}
	if err := validateVolumesImmutability(workspace); err != nil {
		t.Fatalf("validateVolumesImmutability() = %v", err)
	}
	workspace.Spec.Volumes = []joczboxv1alpha1.WorkspaceVolume{volume("project", "other", "/wip", false)}
	if err := validateVolumesImmutability(workspace); err == nil {
		t.Fatal("validateVolumesImmutability() = nil, want error")
	}
}
