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
	"errors"
	"testing"
	"time"
)

// TestAuthProviderReturnsOnlyTheToken pins the adapter contract: metadata holds
// one bearer value and transport security is required. Renewal itself is tested
// in internal/token.
func TestAuthProviderReturnsOnlyTheToken(t *testing.T) {
	auth := newAuth(func(context.Context) (string, time.Time, error) {
		return "abc", time.Now().Add(time.Hour), nil
	}, "")

	metadata, err := auth.GetRequestMetadata(context.Background())
	if err != nil {
		t.Fatalf("GetRequestMetadata: %v", err)
	}
	if len(metadata) != 1 || metadata["authorization"] != "Bearer abc" {
		t.Fatalf("metadata = %v, want only a bearer token", metadata)
	}
	if !auth.RequireTransportSecurity() {
		t.Fatal("RequireTransportSecurity must be true")
	}
	if got := auth.String(); got == "" {
		t.Fatal("String() must identify the provider")
	}
}

// TestAuthWrapsExchangeFailures asserts a mint failure surfaces as
// ErrUnauthenticated so the controller picks the credential condition.
func TestAuthWrapsExchangeFailures(t *testing.T) {
	auth := newAuth(func(context.Context) (string, time.Time, error) {
		return "", time.Time{}, errors.New("issuer unreachable")
	}, "")

	_, err := auth.AccessToken(context.Background())
	if !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("error = %v, want ErrUnauthenticated", err)
	}
}

func TestAuthInvalidateForcesRenewal(t *testing.T) {
	mints := 0
	auth := newAuth(func(context.Context) (string, time.Time, error) {
		mints++
		return "token-" + string(rune('0'+mints)), time.Now().Add(time.Hour), nil
	}, "")

	if _, err := auth.AccessToken(context.Background()); err != nil {
		t.Fatalf("AccessToken: %v", err)
	}
	auth.Invalidate()
	token, err := auth.AccessToken(context.Background())
	if err != nil {
		t.Fatalf("AccessToken after Invalidate: %v", err)
	}
	if token != "token-2" || mints != 2 {
		t.Fatalf("token = %q after %d mint(s), want token-2 after 2", token, mints)
	}
}

func TestAuthRejectsEmptyToken(t *testing.T) {
	auth := newAuth(func(context.Context) (string, time.Time, error) {
		return "", time.Now().Add(time.Hour), nil
	}, "")

	_, err := auth.AccessToken(context.Background())
	if !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("error = %v, want ErrUnauthenticated", err)
	}
}

func TestNewAuthRequiresEveryField(t *testing.T) {
	cases := map[string]Credential{
		"no issuer":    {ClientID: "id", ClientSecret: "secret"},
		"no client id": {Issuer: "https://issuer", ClientSecret: "secret"},
		"no secret":    {Issuer: "https://issuer", ClientID: "id"},
	}
	for name, cred := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := NewAuth(cred); !errors.Is(err, ErrInvalid) {
				t.Fatalf("NewAuth error = %v, want ErrInvalid", err)
			}
		})
	}
}
