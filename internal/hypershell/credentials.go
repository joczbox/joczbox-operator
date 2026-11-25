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

// Secret keys. The gateway credential is the base set; the platform credential
// is optional and overrides it key by key. Values never leave this package:
// errors name the missing key, never a value.
const (
	KeyClientID      = "client-id"
	KeyClientSecret  = "client-secret"
	KeyIssuer        = "issuer"
	KeyAudience      = "audience"
	KeyTokenEndpoint = "token-endpoint"

	KeyPlatformClientID      = "platform-client-id"
	KeyPlatformClientSecret  = "platform-client-secret"
	KeyPlatformIssuer        = "platform-issuer"
	KeyPlatformAudience      = "platform-audience"
	KeyPlatformTokenEndpoint = "platform-token-endpoint"
)

// Credential is an OIDC client credential.
type Credential struct {
	ClientID      string
	ClientSecret  string
	Issuer        string
	Audience      string
	TokenEndpoint string
}

// Credentials are the two grants the operator needs.
//
// They are separate because the audiences are: the platform API accepts only
// tokens whose `aud` names the management API (hypershell-api), while a gateway
// accepts only tokens whose `aud` names that gateway's client. One Keycloak
// client cannot satisfy both — the platform's service-account reconciler owns
// its clients' mappers and removes anything extra — so the deployment carries
// one credential for each.
type Credentials struct {
	// Platform is used for gateway discovery against the management API.
	Platform Credential
	// Gateway is used for sandbox, service and policy reads.
	Gateway Credential
}

// LoadCredentials reads both grants from one Secret. The platform keys are
// optional: when absent, the gateway credential is used for both, which is only
// correct where the platform accepts the gateway audience.
func LoadCredentials(ctx context.Context, reader client.Reader, ref types.NamespacedName) (Credentials, error) {
	secret := &corev1.Secret{}
	if err := reader.Get(ctx, ref, secret); err != nil {
		if client.IgnoreNotFound(err) == nil {
			return Credentials{}, ErrNotFound
		}
		return Credentials{}, errors.Join(ErrUnavailable, err)
	}

	gateway := Credential{
		ClientID:      data(secret, KeyClientID),
		ClientSecret:  data(secret, KeyClientSecret),
		Issuer:        data(secret, KeyIssuer),
		Audience:      data(secret, KeyAudience),
		TokenEndpoint: data(secret, KeyTokenEndpoint),
	}
	if gateway.ClientID == "" || gateway.ClientSecret == "" || gateway.Issuer == "" {
		return Credentials{}, ErrInvalid
	}

	platform := Credential{
		ClientID:      firstNonEmpty(data(secret, KeyPlatformClientID), gateway.ClientID),
		ClientSecret:  firstNonEmpty(data(secret, KeyPlatformClientSecret), gateway.ClientSecret),
		Issuer:        firstNonEmpty(data(secret, KeyPlatformIssuer), gateway.Issuer),
		Audience:      firstNonEmpty(data(secret, KeyPlatformAudience), gateway.Audience),
		TokenEndpoint: firstNonEmpty(data(secret, KeyPlatformTokenEndpoint), gateway.TokenEndpoint),
	}
	if platform.ClientID == "" || platform.ClientSecret == "" || platform.Issuer == "" {
		return Credentials{}, ErrInvalid
	}

	return Credentials{Platform: platform, Gateway: gateway}, nil
}

func data(secret *corev1.Secret, key string) string {
	return string(secret.Data[key])
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}
