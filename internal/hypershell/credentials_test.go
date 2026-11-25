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

package hypershell

import (
	"context"
	"errors"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func credentialClient(t *testing.T, data map[string]string) client.Client {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatalf("add core scheme: %v", err)
	}
	values := map[string][]byte{}
	for key, value := range data {
		values[key] = []byte(value)
	}
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "cred", Namespace: "joczbox"},
		Data:       values,
	}
	return fake.NewClientBuilder().WithScheme(scheme).WithObjects(secret).Build()
}

func TestLoadCredentialsSplitsPlatformAndGateway(t *testing.T) {
	reader := credentialClient(t, map[string]string{
		KeyClientID:              "hs-sa-gateway",
		KeyClientSecret:          "gateway-secret",
		KeyIssuer:                "https://issuer.example/realms/hypershell",
		KeyAudience:              "gateway-client-id",
		KeyTokenEndpoint:         "https://issuer.example/token",
		KeyPlatformClientID:      "joczbox-operator-platform",
		KeyPlatformClientSecret:  "platform-secret",
		KeyPlatformAudience:      "hypershell-api",
		KeyPlatformIssuer:        "https://issuer.example/realms/hypershell",
		KeyPlatformTokenEndpoint: "https://issuer.example/token",
	})

	creds, err := LoadCredentials(context.Background(), reader, types.NamespacedName{Namespace: "joczbox", Name: "cred"})
	if err != nil {
		t.Fatalf("LoadCredentials: %v", err)
	}

	if creds.Gateway.ClientID != "hs-sa-gateway" || creds.Gateway.Audience != "gateway-client-id" {
		t.Fatalf("gateway credential = %+v", creds.Gateway)
	}
	if creds.Platform.ClientID != "joczbox-operator-platform" || creds.Platform.Audience != "hypershell-api" {
		t.Fatalf("platform credential = %+v", creds.Platform)
	}
	if creds.Platform.ClientSecret != "platform-secret" || creds.Gateway.ClientSecret != "gateway-secret" {
		t.Fatal("client secrets were mixed up")
	}
}

func TestLoadCredentialsFallsBackToTheGatewayCredential(t *testing.T) {
	reader := credentialClient(t, map[string]string{
		KeyClientID:     "only-client",
		KeyClientSecret: "only-secret",
		KeyIssuer:       "https://issuer.example",
		KeyAudience:     "aud",
	})

	creds, err := LoadCredentials(context.Background(), reader, types.NamespacedName{Namespace: "joczbox", Name: "cred"})
	if err != nil {
		t.Fatalf("LoadCredentials: %v", err)
	}
	if creds.Platform != creds.Gateway {
		t.Fatalf("platform = %+v, want the gateway credential", creds.Platform)
	}
}

func TestLoadCredentialsFailsClosed(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatalf("add core scheme: %v", err)
	}
	empty := fake.NewClientBuilder().WithScheme(scheme).Build()
	if _, err := LoadCredentials(context.Background(), empty, types.NamespacedName{Namespace: "joczbox", Name: "cred"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing Secret error = %v, want ErrNotFound", err)
	}

	incomplete := credentialClient(t, map[string]string{KeyClientID: "id"})
	if _, err := LoadCredentials(context.Background(), incomplete, types.NamespacedName{Namespace: "joczbox", Name: "cred"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("incomplete Secret error = %v, want ErrInvalid", err)
	}
}
