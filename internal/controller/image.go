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
	"fmt"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	joczboxv1alpha1 "github.com/joczbox/joczbox-operator/api/v1alpha1"
)

// defaultImageRegistry is the in-cluster registry prefix for project streams.
const defaultImageRegistry = "registry.example.com"

// imageStreamGVK is read as unstructured to avoid depending on the OpenShift API
// module for one status field.
var imageStreamGVK = schema.GroupVersionKind{Group: "image.openshift.io", Version: "v1", Kind: "ImageStream"}

// resolveImage applies the documented order: a full digest reference, a bare
// digest combined with the declared stream, the ImageStream's latest digest,
// then the configured default.
func (r *WorkspaceReconciler) resolveImage(ctx context.Context, workspace *joczboxv1alpha1.Workspace) (string, error) {
	digest := strings.TrimSpace(workspace.Spec.Image.Digest)
	stream := strings.TrimSpace(workspace.Spec.Image.Stream)

	if digest != "" {
		// A reference that already names a repository (contains "@" or a path
		// separator) is used verbatim.
		if strings.Contains(digest, "@") || strings.Contains(digest, "/") {
			return digest, nil
		}
		if !strings.HasPrefix(digest, "sha256:") {
			return "", NewValidationError(joczboxv1alpha1.ReasonValidationFailed,
				"spec.image.digest %q is neither an image reference nor a sha256 digest", digest)
		}
		if stream == "" {
			return "", NewValidationError(joczboxv1alpha1.ReasonValidationFailed,
				"spec.image.digest is a bare digest; spec.image.stream is required")
		}
		return fmt.Sprintf("%s/%s/%s@%s", defaultImageRegistry, workspace.Namespace, stream, digest), nil
	}

	if stream != "" {
		return r.imageStreamReference(ctx, workspace.Namespace, stream)
	}

	if r.DefaultImage != "" {
		return r.DefaultImage, nil
	}

	return "", NewValidationError(joczboxv1alpha1.ReasonValidationFailed,
		"spec.image needs a digest or a stream, or the operator needs --default-image")
}

// uncachedReader returns the reader for objects read once per create. Using the
// cache would start an informer, and an informer needs list/watch permission
// the operator deliberately does not hold for ImageStreams or ConfigMaps.
func (r *WorkspaceReconciler) uncachedReader() client.Reader {
	if r.APIReader != nil {
		return r.APIReader
	}
	return r.Client
}

// imageStreamReference reads the latest tag's pull reference from an
// ImageStream.
func (r *WorkspaceReconciler) imageStreamReference(ctx context.Context, namespace, name string) (string, error) {
	reader := r.uncachedReader()

	imageStream := &unstructured.Unstructured{}
	imageStream.SetGroupVersionKind(imageStreamGVK)
	if err := reader.Get(ctx, types.NamespacedName{Namespace: namespace, Name: name}, imageStream); err != nil {
		if apierrors.IsNotFound(err) {
			return "", NewValidationError(joczboxv1alpha1.ReasonValidationFailed,
				"image stream %s/%s was not found; an installation outside the image namespace must name spec.image.digest instead of a stream",
				namespace, name)
		}
		return "", NewTransientErrorWithCause(joczboxv1alpha1.ReasonReadFailed, err,
			"read image stream %s/%s", namespace, name)
	}

	tags, found, err := unstructured.NestedSlice(imageStream.Object, "status", "tags")
	if err != nil || !found {
		return "", NewTransientError(joczboxv1alpha1.ReasonReadFailed,
			"image stream %s/%s has no status yet", namespace, name)
	}
	for _, entry := range tags {
		tag, ok := entry.(map[string]any)
		if !ok || tag["tag"] != "latest" {
			continue
		}
		items, ok := tag["items"].([]any)
		if !ok || len(items) == 0 {
			break
		}
		if item, ok := items[0].(map[string]any); ok {
			if reference, _ := item["dockerImageReference"].(string); reference != "" {
				return reference, nil
			}
		}
	}
	return "", NewTransientError(joczboxv1alpha1.ReasonReadFailed,
		"image stream %s/%s has no digest for tag latest yet", namespace, name)
}
