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

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	joczboxv1alpha1 "github.com/joczbox/joczbox-operator/api/v1alpha1"
)

func devcontainerWorkspace(name string) *joczboxv1alpha1.Workspace {
	return &joczboxv1alpha1.Workspace{
		ObjectMeta: metav1.ObjectMeta{Name: "agent", Namespace: "joczbox"},
		Spec: joczboxv1alpha1.WorkspaceSpec{
			Org:          "github.com/joczbox",
			Devcontainer: joczboxv1alpha1.DevcontainerSpec{Name: name},
		},
	}
}

func TestValidateSpecDevcontainer(t *testing.T) {
	if err := ValidateSpec(devcontainerWorkspace("jumpstarter-dev")); err != nil {
		t.Fatalf("valid devcontainer rejected: %v", err)
	}
	if err := ValidateSpec(devcontainerWorkspace("")); err != nil {
		t.Fatalf("an absent devcontainer must be valid: %v", err)
	}

	tooLong := devcontainerWorkspace(strings.Repeat("a", maxSandboxName+1))
	expectValidationReason(t, ValidateSpec(tooLong), joczboxv1alpha1.ReasonValidationFailed)

	notADNSLabel := devcontainerWorkspace("Jumpstarter_Dev")
	expectValidationReason(t, ValidateSpec(notADNSLabel), joczboxv1alpha1.ReasonValidationFailed)

	self := devcontainerWorkspace("agent")
	expectValidationReason(t, ValidateSpec(self), joczboxv1alpha1.ReasonValidationFailed)
}
