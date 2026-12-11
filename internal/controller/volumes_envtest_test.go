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
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	joczboxv1alpha1 "github.com/joczbox/joczbox-operator/api/v1alpha1"
)

var _ = Describe("Workspace volumes (spec attachments)", func() {
	It("passes the driver config for declared volumes at create", func() {
		harness := newCreateHarness()
		workspace := createWorkspace("volumes-ok", func(workspace *joczboxv1alpha1.Workspace) {
			creating()(workspace)
			workspace.Spec.Volumes = []joczboxv1alpha1.WorkspaceVolume{
				{Name: "project", ClaimName: "project-jumpstarter", MountPath: "/wip", ReadOnly: false},
			}
		})

		reconcileOnce(harness.reconciler(), workspace)

		created, _ := harness.writer.Snapshot()
		Expect(created).To(HaveLen(1))
		dc, ok := created[0].Spec.DriverConfig["kubernetes"].(map[string]any)
		Expect(ok).To(BeTrue(), "DriverConfig must carry the kubernetes envelope: %v", created[0].Spec.DriverConfig)
		vo, ok := dc["volumes"].([]any)
		Expect(ok).To(BeTrue())
		Expect(vo).To(HaveLen(1))
		v := vo[0].(map[string]any)
		Expect(v["name"]).To(Equal("project"))
		claim := v["persistent_volume_claim"].(map[string]any)
		Expect(claim["claim_name"]).To(Equal("project-jumpstarter"))
		Expect(claim["read_only"]).To(Equal(false))
		m := dc["containers"].(map[string]any)["agent"].(map[string]any)["volume_mounts"].([]any)[0].(map[string]any)
		Expect(m["mount_path"]).To(Equal("/wip"))
		Expect(m["read_only"]).To(Equal(false))
	})

	It("passes no driver config when no volumes are declared", func() {
		harness := newCreateHarness()
		workspace := createWorkspace("volumes-none", creating())

		reconcileOnce(harness.reconciler(), workspace)

		created, _ := harness.writer.Snapshot()
		Expect(created).To(HaveLen(1))
		Expect(created[0].Spec.DriverConfig).To(BeNil())
	})

	It("rejects a workspace whose volume spec changed after binding", func() {
		harness := newCreateHarness()
		workspace := createWorkspace("volumes-immutable", func(ws *joczboxv1alpha1.Workspace) {
			creating()(ws)
			ws.Spec.Volumes = []joczboxv1alpha1.WorkspaceVolume{
				{Name: "project", ClaimName: "project-jumpstarter", MountPath: "/wip", ReadOnly: false},
			}
		})
		reconcileOnce(harness.reconciler(), workspace)

		created, _ := harness.writer.Snapshot()
		Expect(created).To(HaveLen(1))

		// Rebind the same attached sandbox with an altered volume spec.
		current := fetchWorkspace(workspace)
		current.Spec.Volumes = []joczboxv1alpha1.WorkspaceVolume{
			{Name: "project", ClaimName: "other-claim", MountPath: "/wip", ReadOnly: false},
		}
		Expect(k8sClient.Update(ctx, current)).To(Succeed())

		reconcileOnce(harness.reconciler(), current)

		got := fetchWorkspace(current)
		expectCondition(got, "Valid", "False", "VolumesImmutable")
	})
})
