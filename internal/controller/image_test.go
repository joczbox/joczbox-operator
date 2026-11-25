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
	"context"
	"errors"
	"strings"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	joczboxv1alpha1 "github.com/joczbox/joczbox-operator/api/v1alpha1"
)

func imageStream(name, namespace, reference string) *unstructured.Unstructured {
	image := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "image.openshift.io/v1",
		"kind":       "ImageStream",
		"metadata": map[string]any{
			"name":      name,
			"namespace": namespace,
		},
		"status": map[string]any{
			"tags": []any{
				map[string]any{
					"tag":   "latest",
					"items": []any{map[string]any{"dockerImageReference": reference}},
				},
			},
		},
	}}
	image.SetGroupVersionKind(imageStreamGVK)
	return image
}

func workspaceWithImage(digest, stream string) *joczboxv1alpha1.Workspace {
	return &joczboxv1alpha1.Workspace{
		ObjectMeta: metav1.ObjectMeta{Name: "acme", Namespace: "joczbox"},
		Spec: joczboxv1alpha1.WorkspaceSpec{
			Org:   "github.com/acme",
			Image: joczboxv1alpha1.ImageSpec{Digest: digest, Stream: stream},
		},
	}
}

func TestResolveImage(t *testing.T) {
	const resolved = "registry.example.com/joczbox/joczbox-image@sha256:abc"
	client := fake.NewClientBuilder().
		WithObjects(imageStream("joczbox-image", "joczbox", resolved)).
		Build()

	cases := []struct {
		name    string
		digest  string
		stream  string
		def     string
		want    string
		wantErr string
	}{
		{name: "full reference wins", digest: "quay.io/acme/image@sha256:def", want: "quay.io/acme/image@sha256:def"},
		{name: "bare digest with stream", digest: "sha256:def", stream: "joczbox-image",
			want: "registry.example.com/joczbox/joczbox-image@sha256:def"},
		{name: "bare digest without stream", digest: "sha256:def", wantErr: joczboxv1alpha1.ReasonValidationFailed},
		{name: "stream resolves", stream: "joczbox-image", want: resolved},
		{name: "stream missing", stream: "nope", wantErr: joczboxv1alpha1.ReasonValidationFailed},
		{name: "default image", def: "quay.io/acme/default@sha256:0123", want: "quay.io/acme/default@sha256:0123"},
		{name: "nothing configured", wantErr: joczboxv1alpha1.ReasonValidationFailed},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reconciler := NewWorkspaceReconciler(client, client.Scheme())
			reconciler.APIReader = client
			reconciler.DefaultImage = tc.def

			got, err := reconciler.resolveImage(context.Background(), workspaceWithImage(tc.digest, tc.stream))
			if tc.wantErr != "" {
				if err == nil {
					t.Fatalf("expected an error, got %q", got)
				}
				conditionErr, ok := AsConditionError(err)
				if !ok || conditionErr.ConditionReason() != tc.wantErr {
					t.Fatalf("reason = %v, want %s", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("resolveImage: %v", err)
			}
			if got != tc.want {
				t.Fatalf("resolved %q, want %q", got, tc.want)
			}
		})
	}
}

func TestResolveImageStreamWithoutDigestIsTransient(t *testing.T) {
	empty := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "image.openshift.io/v1",
		"kind":       "ImageStream",
		"metadata":   map[string]any{"name": "pending", "namespace": "joczbox"},
		"status":     map[string]any{"tags": []any{}},
	}}
	empty.SetGroupVersionKind(imageStreamGVK)
	client := fake.NewClientBuilder().WithObjects(empty).Build()

	reconciler := NewWorkspaceReconciler(client, client.Scheme())
	reconciler.APIReader = client
	_, err := reconciler.resolveImage(context.Background(), workspaceWithImage("", "pending"))
	if err == nil {
		t.Fatal("expected a transient error")
	}
	if strings.Contains(err.Error(), "not found") {
		t.Fatalf("a pending stream must not look missing: %v", err)
	}
}

func TestResolveImageStreamReadFailureIsTransient(t *testing.T) {
	boom := errors.New("api unavailable")
	reader := fake.NewClientBuilder().
		WithInterceptorFuncs(interceptor.Funcs{
			Get: func(context.Context, client.WithWatch, client.ObjectKey, client.Object, ...client.GetOption) error {
				return boom
			},
		}).
		Build()

	reconciler := NewWorkspaceReconciler(reader, reader.Scheme())
	reconciler.APIReader = reader
	_, err := reconciler.resolveImage(context.Background(), workspaceWithImage("", "joczbox-image"))
	if err == nil {
		t.Fatal("expected a read error")
	}
	conditionErr, ok := AsConditionError(err)
	if !ok || conditionErr.ConditionReason() != joczboxv1alpha1.ReasonReadFailed {
		t.Fatalf("reason = %v, want %s", err, joczboxv1alpha1.ReasonReadFailed)
	}
	if !errors.Is(err, boom) {
		t.Fatalf("error %v does not wrap the cause", err)
	}
	if apierrors.IsNotFound(err) {
		t.Fatal("a read failure must not be reported as not-found")
	}
}
