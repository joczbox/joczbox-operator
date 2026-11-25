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
	"strings"
	"testing"
	"time"
)

type testClock struct{ at time.Time }

func (c *testClock) now() time.Time { return c.at }

// TestAuthRenewsExpiredTokenOnce proves the credential is renewed when it
// expires and reused while it is valid, so a live adapter recovers without a
// restart (US1 acceptance scenario 4).
func TestAuthRenewsExpiredTokenOnce(t *testing.T) {
	clock := &testClock{at: time.Date(2026, 11, 25, 9, 0, 0, 0, time.UTC)}
	mints := 0

	auth := newAuth(func(context.Context) (string, time.Time, error) {
		mints++
		return "token-" + string(rune('0'+mints)), clock.now().Add(time.Hour), nil
	}, "")
	auth.now = clock.now

	ctx := context.Background()

	first, err := auth.AccessToken(ctx)
	if err != nil {
		t.Fatalf("first AccessToken: %v", err)
	}
	if first != "token-1" || mints != 1 {
		t.Fatalf("first call = %q after %d mint(s), want token-1 after 1", first, mints)
	}

	reused, err := auth.AccessToken(ctx)
	if err != nil {
		t.Fatalf("cached AccessToken: %v", err)
	}
	if reused != first || mints != 1 {
		t.Fatalf("cached call = %q after %d mint(s), want the same token and one mint", reused, mints)
	}

	// Inside the renewal leeway the cached token must not be used.
	clock.at = clock.at.Add(time.Hour - 10*time.Second)
	renewed, err := auth.AccessToken(ctx)
	if err != nil {
		t.Fatalf("renewed AccessToken: %v", err)
	}
	if renewed != "token-2" || mints != 2 {
		t.Fatalf("renewed call = %q after %d mint(s), want token-2 after 2", renewed, mints)
	}

	// A token the server rejected is dropped even when it looks valid.
	auth.Invalidate()
	afterInvalidate, err := auth.AccessToken(ctx)
	if err != nil {
		t.Fatalf("AccessToken after Invalidate: %v", err)
	}
	if afterInvalidate != "token-3" || mints != 3 {
		t.Fatalf("post-invalidate call = %q after %d mint(s), want token-3 after 3", afterInvalidate, mints)
	}
}

func TestAuthRenewsTokenWithoutExpiry(t *testing.T) {
	mints := 0
	auth := newAuth(func(context.Context) (string, time.Time, error) {
		mints++
		return "token", time.Time{}, nil
	}, "")

	for i := 0; i < 2; i++ {
		if _, err := auth.AccessToken(context.Background()); err != nil {
			t.Fatalf("AccessToken: %v", err)
		}
	}
	if mints != 2 {
		t.Fatalf("mints = %d, want 2: a token without expiry is never trusted", mints)
	}
}

func TestAuthErrorsAreTypedAndScrubbed(t *testing.T) {
	const secret = "s3cr3t-value"
	auth := newAuth(func(context.Context) (string, time.Time, error) {
		return "", time.Time{}, errors.New("token endpoint rejected client_secret=" + secret)
	}, secret)

	_, err := auth.AccessToken(context.Background())
	if err == nil {
		t.Fatal("expected an error")
	}
	if !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("error %v is not ErrUnauthenticated", err)
	}
	if strings.Contains(err.Error(), secret) {
		t.Fatalf("error leaked the client secret: %v", err)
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

func TestAuthRequestMetadataCarriesOnlyTheToken(t *testing.T) {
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
}

func TestScrubRemovesTheSecret(t *testing.T) {
	if got := scrub("failed with hunter2 here", "hunter2"); strings.Contains(got, "hunter2") {
		t.Fatalf("scrub left the secret in %q", got)
	}
	if got := scrub("plain message", ""); got != "plain message" {
		t.Fatalf("scrub with an empty secret changed the message to %q", got)
	}
}
