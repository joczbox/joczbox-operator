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

package token

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

type testClock struct{ at time.Time }

func (c *testClock) now() time.Time { return c.at }

// TestSourceRenewsExpiredTokenOnce proves a token is reused while valid and
// renewed once it enters the leeway before expiry.
func TestSourceRenewsExpiredTokenOnce(t *testing.T) {
	clock := &testClock{at: time.Date(2026, 11, 25, 9, 0, 0, 0, time.UTC)}
	mints := 0

	source := New(func(context.Context) (string, time.Time, error) {
		mints++
		return "token-" + string(rune('0'+mints)), clock.now().Add(time.Hour), nil
	})
	source.setClock(clock.now)

	ctx := context.Background()

	first, err := source.Token(ctx)
	if err != nil {
		t.Fatalf("first Token: %v", err)
	}
	if first != "token-1" || mints != 1 {
		t.Fatalf("first call = %q after %d mint(s), want token-1 after 1", first, mints)
	}

	reused, err := source.Token(ctx)
	if err != nil {
		t.Fatalf("cached Token: %v", err)
	}
	if reused != first || mints != 1 {
		t.Fatalf("cached call = %q after %d mint(s), want the same token and one mint", reused, mints)
	}

	clock.at = clock.at.Add(time.Hour - 10*time.Second)
	renewed, err := source.Token(ctx)
	if err != nil {
		t.Fatalf("renewed Token: %v", err)
	}
	if renewed != "token-2" || mints != 2 {
		t.Fatalf("renewed call = %q after %d mint(s), want token-2 after 2", renewed, mints)
	}

	source.Invalidate()
	afterInvalidate, err := source.Token(ctx)
	if err != nil {
		t.Fatalf("Token after Invalidate: %v", err)
	}
	if afterInvalidate != "token-3" || mints != 3 {
		t.Fatalf("post-invalidate call = %q after %d mint(s), want token-3 after 3", afterInvalidate, mints)
	}
}

func TestSourceRenewsTokenWithoutExpiry(t *testing.T) {
	mints := 0
	source := New(func(context.Context) (string, time.Time, error) {
		mints++
		return "token", time.Time{}, nil
	})

	for i := 0; i < 2; i++ {
		if _, err := source.Token(context.Background()); err != nil {
			t.Fatalf("Token: %v", err)
		}
	}
	if mints != 2 {
		t.Fatalf("mints = %d, want 2: a token without expiry is never trusted", mints)
	}
}

func TestSourceRedactsSecretsAndRejectsEmpty(t *testing.T) {
	const secret = "s3cr3t-value"
	failing := New(func(context.Context) (string, time.Time, error) {
		return "", time.Time{}, errors.New("token endpoint rejected client_secret=" + secret)
	}, secret)

	_, err := failing.Token(context.Background())
	if err == nil {
		t.Fatal("expected an error")
	}
	if strings.Contains(err.Error(), secret) {
		t.Fatalf("error leaked the secret: %v", err)
	}

	empty := New(func(context.Context) (string, time.Time, error) {
		return "", time.Now().Add(time.Hour), nil
	})
	if _, err := empty.Token(context.Background()); err == nil {
		t.Fatal("an empty token must be an error")
	}
}

func TestScrub(t *testing.T) {
	if got := scrub("failed with hunter2 here", "hunter2"); strings.Contains(got, "hunter2") {
		t.Fatalf("scrub left the secret in %q", got)
	}
	if got := scrub("plain message", ""); got != "plain message" {
		t.Fatalf("scrub with an empty secret changed the message to %q", got)
	}
}
