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
	"errors"
	"testing"
)

// TestSDKRetarget pins the reprovisioning behaviour: the adapter reports its
// endpoint, ignores a no-op retarget, and rejects an empty one.
func TestSDKRetarget(t *testing.T) {
	sdk, err := NewSDK(SDKConfig{
		Endpoint:     "https://gateway-a.example:443",
		Issuer:       "https://issuer.example",
		ClientID:     "id",
		ClientSecret: "secret",
	})
	if err != nil {
		t.Fatalf("NewSDK: %v", err)
	}
	if got := sdk.Endpoint(); got != "https://gateway-a.example:443" {
		t.Fatalf("Endpoint() = %q", got)
	}

	if err := sdk.Retarget(""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("Retarget(\"\") = %v, want ErrInvalid", err)
	}

	if err := sdk.Retarget("https://gateway-a.example:443"); err != nil {
		t.Fatalf("Retarget to the same endpoint: %v", err)
	}
	if got := sdk.Endpoint(); got != "https://gateway-a.example:443" {
		t.Fatalf("a no-op retarget changed the endpoint to %q", got)
	}

	if err := sdk.Retarget("https://gateway-b.example:443"); err != nil {
		t.Fatalf("Retarget: %v", err)
	}
	if got := sdk.Endpoint(); got != "https://gateway-b.example:443" {
		t.Fatalf("Endpoint() = %q, want the new endpoint", got)
	}
}

func TestNewSDKRejectsIncompleteConfiguration(t *testing.T) {
	cases := map[string]SDKConfig{
		"no endpoint": {Issuer: "https://issuer", ClientID: "id", ClientSecret: "secret"},
		"no issuer":   {Endpoint: "https://gateway", ClientID: "id", ClientSecret: "secret"},
		"no client":   {Endpoint: "https://gateway", Issuer: "https://issuer", ClientSecret: "secret"},
		"no secret":   {Endpoint: "https://gateway", Issuer: "https://issuer", ClientID: "id"},
	}
	for name, cfg := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := NewSDK(cfg); !errors.Is(err, ErrInvalid) {
				t.Fatalf("NewSDK error = %v, want ErrInvalid", err)
			}
		})
	}
}
