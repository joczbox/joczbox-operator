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

package gateway

import (
	"context"
	"fmt"
	"time"

	"github.com/ai-openshell/sdk-go/openshell/v1/oidc"

	"github.com/joczbox/joczbox-operator/internal/token"
)

// Credential is an OIDC client-credentials grant for the gateway. Values are
// held in memory only and never logged.
type Credential struct {
	Issuer       string
	ClientID     string
	ClientSecret string
	Audience     string
}

// Auth adapts the shared renewing token source to the SDK's AuthProvider.
//
// It caches the access token and mints a new one once the cached token is
// within the source's leeway of expiry — or immediately, when Invalidate reports
// that the server rejected a token which still looked valid (revocation, clock
// skew, or a rotated secret).
type Auth struct {
	source *token.Source
}

// NewAuth builds the provider from a gateway credential.
func NewAuth(cred Credential) (*Auth, error) {
	if cred.Issuer == "" || cred.ClientID == "" || cred.ClientSecret == "" {
		return nil, ErrInvalid
	}
	return newAuth(defaultMint(cred), cred.ClientSecret), nil
}

// newAuth builds the provider around an injectable mint function. The secret,
// when present, is redacted from every error this provider returns.
func newAuth(mint token.MintFunc, secret string) *Auth {
	return &Auth{source: token.New(mint, secret)}
}

// GetRequestMetadata implements the SDK's AuthProvider interface. The only
// value it ever returns is the bearer token.
func (a *Auth) GetRequestMetadata(ctx context.Context, _ ...string) (map[string]string, error) {
	accessToken, err := a.AccessToken(ctx)
	if err != nil {
		return nil, err
	}
	return map[string]string{"authorization": "Bearer " + accessToken}, nil
}

// RequireTransportSecurity implements the SDK's AuthProvider interface.
func (*Auth) RequireTransportSecurity() bool { return true }

func (*Auth) String() string { return "gateway.Auth" }

// AccessToken returns a valid access token, minting one when the cache is
// empty, expiring, or was invalidated.
func (a *Auth) AccessToken(ctx context.Context) (string, error) {
	accessToken, err := a.source.Token(ctx)
	if err != nil {
		return "", fmt.Errorf("%w: %s", ErrUnauthenticated, err)
	}
	return accessToken, nil
}

// Invalidate drops the cached token so the next call mints a new one.
func (a *Auth) Invalidate() { a.source.Invalidate() }

// defaultMint exchanges client credentials through the SDK. Failure messages are
// redacted by the token source before they leave it.
func defaultMint(cred Credential) token.MintFunc {
	return func(ctx context.Context) (string, time.Time, error) {
		accessToken, err := oidc.ClientCredentials(ctx,
			oidc.WithIssuer(cred.Issuer),
			oidc.WithClientID(cred.ClientID),
			oidc.WithClientSecret(cred.ClientSecret),
			oidc.WithAudience(cred.Audience),
			oidc.WithInMemory(),
		)
		if err != nil {
			return "", time.Time{}, err
		}
		return accessToken.AccessToken, accessToken.Expiry, nil
	}
}
