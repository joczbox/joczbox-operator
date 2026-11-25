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

// Package token provides a renewing bearer-token source shared by the platform
// and gateway clients. It caches a token until it is close to expiry, renews it
// on demand, and never lets a secret appear in an error message.
package token

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"
)

// DefaultLeeway renews a token this long before it expires, so an in-flight
// request never uses a token that expires mid-call.
const DefaultLeeway = 30 * time.Second

// MintFunc exchanges a credential for an access token and its expiry.
type MintFunc func(ctx context.Context) (token string, expiry time.Time, err error)

// Source is a lazily minted, renewing token.
//
// It mints under the lock: S0 reconciles serially, so serialising the exchange
// is simpler and safer than a second concurrency mechanism.
type Source struct {
	mu     sync.Mutex
	mint   MintFunc
	now    func() time.Time
	leeway time.Duration
	token  string
	expiry time.Time
	// redact lists values that must never appear in an error message.
	redact []string
}

// New builds a source around a mint function. Any secrets are redacted from
// every error this source returns.
func New(mint MintFunc, secrets ...string) *Source {
	return &Source{mint: mint, now: time.Now, leeway: DefaultLeeway, redact: append([]string(nil), secrets...)}
}

// Token returns a valid access token, minting one when the cache is empty,
// expiring, or was invalidated. A token minted without an expiry is renewed on
// every use rather than trusted indefinitely.
func (s *Source) Token(ctx context.Context) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.token != "" && s.now().Add(s.leeway).Before(s.expiry) {
		return s.token, nil
	}

	token, expiry, err := s.mint(ctx)
	if err != nil {
		// The cause is not wrapped: an exchange error can quote the request,
		// and only a redacted message may leave this package.
		return "", fmt.Errorf("token exchange failed: %s", scrub(err.Error(), s.redact...))
	}
	if token == "" {
		return "", fmt.Errorf("token exchange returned an empty token")
	}
	s.token = token
	s.expiry = expiry
	return token, nil
}

// Invalidate drops the cached token so the next call mints a new one.
func (s *Source) Invalidate() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.token = ""
	s.expiry = time.Time{}
}

// setClock replaces the time source (tests).
func (s *Source) setClock(now func() time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.now = now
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
