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
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	joczboxv1alpha1 "github.com/joczbox/joczbox-operator/api/v1alpha1"
)

// retryWorkspace returns a workspace whose publish record is in the given phase.
func retryWorkspace(phase, recordedRetry string) *joczboxv1alpha1.Workspace {
	return &joczboxv1alpha1.Workspace{
		ObjectMeta: metav1.ObjectMeta{Name: "ws", Namespace: "ns"},
		Status: joczboxv1alpha1.WorkspaceStatus{
			Publish: &joczboxv1alpha1.PublishStatus{
				Request: "repo:task/x",
				Retry:   recordedRetry,
				Phase:   phase,
			},
		},
	}
}

// TestPublishRetryRequested pins when a terminal publish record may run again:
// only for a new retry token on the same request.
func TestPublishRetryRequested(t *testing.T) {
	const request = "repo:task/x"
	cases := []struct {
		name  string
		ws    *joczboxv1alpha1.Workspace
		value string
		retry string
		want  bool
	}{
		{
			name:  "no record",
			ws:    &joczboxv1alpha1.Workspace{},
			value: request,
			retry: "2",
			want:  false,
		},
		{
			name:  "different request",
			ws:    retryWorkspace(publishPhaseFailed, "1"),
			value: "repo:task/y",
			retry: "2",
			want:  false,
		},
		{
			name:  "still running",
			ws:    retryWorkspace(publishPhaseRunning, "1"),
			value: request,
			retry: "2",
			want:  false,
		},
		{
			name:  "terminal without a retry token",
			ws:    retryWorkspace(publishPhaseFailed, ""),
			value: request,
			retry: "",
			want:  false,
		},
		{
			name:  "terminal with the same token",
			ws:    retryWorkspace(publishPhaseFailed, "1"),
			value: request,
			retry: "1",
			want:  false,
		},
		{
			name:  "terminal with a new token",
			ws:    retryWorkspace(publishPhaseFailed, "1"),
			value: request,
			retry: "2",
			want:  true,
		},
		{
			name:  "refused is retryable",
			ws:    retryWorkspace(publishPhaseRefused, ""),
			value: request,
			retry: "1",
			want:  true,
		},
		{
			name:  "succeeded is final",
			ws:    retryWorkspace(publishPhaseSucceeded, ""),
			value: request,
			retry: "1",
			want:  false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := publishRetryRequested(tc.ws, tc.value, tc.retry); got != tc.want {
				t.Fatalf("publishRetryRequested = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestPublishNamesIncludeRetry pins that a retry gets fresh resource names and
// that the same token is stable across reconciles.
func TestPublishNamesIncludeRetry(t *testing.T) {
	ws := &joczboxv1alpha1.Workspace{ObjectMeta: metav1.ObjectMeta{Name: "ws", Namespace: "ns"}}
	const request = "repo:task/x"

	firstJob := publishJobName(ws, request, "")
	firstSandbox := publishSandboxName(ws, request, "")

	if got := publishJobName(ws, request, ""); got != firstJob {
		t.Fatalf("job name is not stable: %q then %q", firstJob, got)
	}
	if got := publishSandboxName(ws, request, ""); got != firstSandbox {
		t.Fatalf("sandbox name is not stable: %q then %q", firstSandbox, got)
	}

	retryJob := publishJobName(ws, request, "1")
	retrySandbox := publishSandboxName(ws, request, "1")
	if retryJob == firstJob {
		t.Fatalf("retry reused the job name %q", retryJob)
	}
	if retrySandbox == firstSandbox {
		t.Fatalf("retry reused the sandbox name %q", retrySandbox)
	}
	if len(retrySandbox) > 19 {
		t.Fatalf("sandbox name %q exceeds the 19 character limit", retrySandbox)
	}
}
