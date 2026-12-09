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
	"k8s.io/apimachinery/pkg/api/equality"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	joczboxv1alpha1 "github.com/joczbox/joczbox-operator/api/v1alpha1"
)

// SetCondition sets or updates a condition and stamps the generation. It is a
// thin wrapper over meta.SetStatusCondition so every condition carries
// observedGeneration.
func SetCondition(conditions *[]metav1.Condition, condType string, status metav1.ConditionStatus, reason, message string, generation int64) {
	meta.SetStatusCondition(conditions, metav1.Condition{
		Type:               condType,
		Status:             status,
		Reason:             reason,
		Message:            message,
		ObservedGeneration: generation,
	})
}

// ConditionTrue reports whether the named condition is True.
func ConditionTrue(conditions []metav1.Condition, condType string) bool {
	return meta.IsStatusConditionTrue(conditions, condType)
}

// RemoveCondition removes a condition type. Used when a feature is switched off
// (for example clearing spec.devcontainer) and the condition should not linger.
func RemoveCondition(conditions *[]metav1.Condition, condType string) {
	meta.RemoveStatusCondition(conditions, condType)
}

// SnapshotBoundSpec records the last validated spec. The returned copy is
// independent of the caller's object.
func SnapshotBoundSpec(spec joczboxv1alpha1.WorkspaceSpec) *joczboxv1alpha1.WorkspaceSpec {
	cp := *spec.DeepCopy()
	return &cp
}

// SpecEqual compares two specs semantically, ignoring the bound snapshot.
func SpecEqual(a, b *joczboxv1alpha1.WorkspaceSpec) bool {
	return equality.Semantic.DeepEqual(a, b)
}

// StatusEqual reports whether two statuses are semantically identical. Used to
// make status writes idempotent (no update, no timestamp churn).
func StatusEqual(a, b *joczboxv1alpha1.WorkspaceStatus) bool {
	return equality.Semantic.DeepEqual(a, b)
}
