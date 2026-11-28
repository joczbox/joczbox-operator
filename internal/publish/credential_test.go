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

package publish

import (
	"os"
	"strings"
	"testing"
)

// TestForgejoPushProfile pins the stage-3 provider profile: a Forgejo push
// needs the git remote helpers, not only curl, and the credential must be the
// FORGEJO_TOKEN placeholder key.
func TestForgejoPushProfile(t *testing.T) {
	payload, err := os.ReadFile("../../config/bootstrap/forgejo-push-profile.yaml")
	if err != nil {
		t.Fatalf("read profile: %v", err)
	}
	profile := string(payload)
	for _, want := range []string{
		"id: " + ProviderName,
		"FORGEJO_TOKEN",
		"host: forgejo.example.com",
		"port: 443",
		"access: read-write",
		"\"**/git\"",
		"\"**/git-remote-http\"",
		"\"**/git-remote-https\"",
		"\"**/curl\"",
	} {
		if !strings.Contains(profile, want) {
			t.Fatalf("provider profile is missing %q", want)
		}
	}
}

func TestIsPlaceholder(t *testing.T) {
	cases := map[string]bool{
		PlaceholderPrefix + "FORGEJO_TOKEN_abc": true,
		"  " + PlaceholderPrefix + "x  ":        true,
		"real-token-value":                      false,
		"":                                      false,
	}
	for value, want := range cases {
		if got := IsPlaceholder(value); got != want {
			t.Fatalf("IsPlaceholder(%q) = %v, want %v", value, got, want)
		}
	}
}
