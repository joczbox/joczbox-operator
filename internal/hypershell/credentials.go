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

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Secret keys holding the platform credential. Values never leave this
// package: errors name the missing key, never a value.
const (
	KeyClientID      = "client-id"
	KeyClientSecret  = "client-secret"
	KeyIssuer        = "issuer"
	KeyAudience      = "audience"
	KeyTokenEndpoint = "token-endpoint"
)

// Credential is an OIDC client credential for the platform API.
type Credential struct {
	ClientID      string
	ClientSecret  string
	Issuer        string
	Audience      string
	TokenEndpoint string
}

// LoadCredential reads the platform credential from a Kubernetes Secret.
func LoadCredential(ctx context.Context, reader client.Reader, ref types.NamespacedName) (Credential, error) {
	secret := &corev1.Secret{}
	if err := reader.Get(ctx, ref, secret); err != nil {
		if client.IgnoreNotFound(err) == nil {
			return Credential{}, ErrNotFound
		}
		return Credential{}, errors.Join(ErrUnavailable, err)
	}

	cred := Credential{
		ClientID:      string(secret.Data[KeyClientID]),
		ClientSecret:  string(secret.Data[KeyClientSecret]),
		Issuer:        string(secret.Data[KeyIssuer]),
		Audience:      string(secret.Data[KeyAudience]),
		TokenEndpoint: string(secret.Data[KeyTokenEndpoint]),
	}
	if cred.ClientID == "" || cred.ClientSecret == "" || cred.Issuer == "" {
		return Credential{}, ErrInvalid
	}
	return cred, nil
}
