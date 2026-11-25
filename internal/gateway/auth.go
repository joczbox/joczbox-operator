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
	"strings"
	"sync"
	"time"

	"github.com/ai-openshell/sdk-go/openshell/v1/oidc"
)

// credentialLeeway renews a token this long before it expires so an in-flight
// request never uses a token that expires mid-call.
const credentialLeeway = 30 * time.Second

// Credential is an OIDC client-credentials grant for the gateway. Values are
// held in memory only and never logged.
type Credential struct {
	Issuer       string
	ClientID     string
	ClientSecret string
	Audience     string
}

// MintFunc exchanges the credential for an access token and its expiry.
type MintFunc func(ctx context.Context) (token string, expiry time.Time, err error)

// Auth is the renewing OIDC client-credentials provider handed to the SDK.
//
// It caches the access token and mints a new one once the cached token is
// within credentialLeeway of expiry — or immediately, when Invalidate reports
// that the server rejected a token which still looked valid (revocation, clock
// skew, or a rotated secret). A token minted without an expiry is renewed on
// every use rather than trusted indefinitely.
//
// Minting happens under the lock: S0 reconciles serially with a single worker,
// so serialising token exchange is simpler and safer than a second
// concurrency mechanism.
type Auth struct {
	mu     sync.Mutex
	mint   MintFunc
	now    func() time.Time
	leeway time.Duration
	token  string
	expiry time.Time
	// redact lists values that must never appear in an error message.
	redact []string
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
func newAuth(mint MintFunc, secret string) *Auth {
	auth := &Auth{mint: mint, now: time.Now, leeway: credentialLeeway}
	if secret != "" {
		auth.redact = []string{secret}
	}
	return auth
}

// GetRequestMetadata implements the SDK's AuthProvider interface. The only
// value it ever returns is the bearer token.
func (a *Auth) GetRequestMetadata(ctx context.Context, _ ...string) (map[string]string, error) {
	token, err := a.AccessToken(ctx)
	if err != nil {
		return nil, err
	}
	return map[string]string{"authorization": "Bearer " + token}, nil
}

// RequireTransportSecurity implements the SDK's AuthProvider interface.
func (*Auth) RequireTransportSecurity() bool { return true }

func (*Auth) String() string { return "gateway.Auth" }

// AccessToken returns a valid access token, minting one when the cache is
// empty, expiring, or was invalidated.
func (a *Auth) AccessToken(ctx context.Context) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if a.token != "" && a.now().Add(a.leeway).Before(a.expiry) {
		return a.token, nil
	}

	token, expiry, err := a.mint(ctx)
	if err != nil {
		// The cause is not wrapped: an exchange error can quote the request,
		// and only a redacted message may leave this package.
		return "", fmt.Errorf("%w: token exchange failed: %s", ErrUnauthenticated, scrub(err.Error(), a.redact...))
	}
	if token == "" {
		return "", fmt.Errorf("%w: token exchange returned an empty token", ErrUnauthenticated)
	}
	a.token = token
	a.expiry = expiry
	return token, nil
}

// Invalidate drops the cached token so the next call mints a new one.
func (a *Auth) Invalidate() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.token = ""
	a.expiry = time.Time{}
}

// defaultMint exchanges client credentials through the SDK. Failures are
// scrubbed of the client secret before they leave this closure.
func defaultMint(cred Credential) MintFunc {
	return func(ctx context.Context) (string, time.Time, error) {
		token, err := oidc.ClientCredentials(ctx,
			oidc.WithIssuer(cred.Issuer),
			oidc.WithClientID(cred.ClientID),
			oidc.WithClientSecret(cred.ClientSecret),
			oidc.WithAudience(cred.Audience),
			oidc.WithInMemory(),
		)
		if err != nil {
			return "", time.Time{}, err
		}
		return token.AccessToken, token.Expiry, nil
	}
}

// scrub removes secret values from a message. Empty values are skipped so a
// misconfigured credential cannot rewrite the whole message.
func scrub(message string, secrets ...string) string {
	for _, secret := range secrets {
		if secret == "" {
			continue
		}
		message = strings.ReplaceAll(message, secret, "[redacted]")
	}
	if message == "" {
		return "[redacted]"
	}
	return message
}
