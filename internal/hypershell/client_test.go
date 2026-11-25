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
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"
)

// gatewayJSON mirrors the platform Gateway record fields the adapter reads.
type gatewayJSON struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Namespace      string `json:"namespace"`
	Route          string `json:"route,omitempty"`
	RouteAddress   string `json:"route_address,omitempty"`
	GatewayVersion string `json:"gateway_version,omitempty"`
	Phase          string `json:"phase,omitempty"`
}

// fakePlatform serves OIDC discovery, a client-credentials token endpoint and
// the gateway list, so the adapter is exercised end to end without a cluster.
type fakePlatform struct {
	mu            sync.Mutex
	items         []gatewayJSON
	tokenRequests int
	listRequests  int
}

func newFakePlatform(t *testing.T, items []gatewayJSON) (*fakePlatform, *httptest.Server, Credential) {
	t.Helper()

	platform := &fakePlatform{items: items}
	mux := http.NewServeMux()
	var server *httptest.Server

	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, map[string]any{
			"issuer":                 server.URL,
			"authorization_endpoint": server.URL + "/authorize",
			"token_endpoint":         server.URL + "/token",
		})
	})

	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		platform.mu.Lock()
		platform.tokenRequests++
		platform.mu.Unlock()

		if err := r.ParseForm(); err != nil || r.Form.Get("client_secret") != "secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		writeJSON(w, map[string]any{
			"access_token": "platform-token",
			"token_type":   "Bearer",
			"expires_in":   300,
		})
	})

	mux.HandleFunc("/api/hypershell/v1/gateways", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer platform-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		platform.mu.Lock()
		platform.listRequests++
		items := append([]gatewayJSON(nil), platform.items...)
		platform.mu.Unlock()

		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		if page < 1 {
			page = 1
		}
		if page > 1 {
			// The iterator stops when a page is empty; a real API does the same.
			writeJSON(w, map[string]any{"items": []gatewayJSON{}, "total": len(items), "page": page})
			return
		}
		writeJSON(w, map[string]any{"items": items, "total": len(items), "page": 1, "size": len(items)})
	})

	server = httptest.NewServer(mux)
	t.Cleanup(server.Close)

	return platform, server, Credential{
		Issuer:       server.URL,
		ClientID:     "joczbox-operator",
		ClientSecret: "secret",
		Audience:     "hypershell",
	}
}

func TestFindGatewayResolvesOneRecord(t *testing.T) {
	_, server, cred := newFakePlatform(t, []gatewayJSON{{
		ID:             "gw-1",
		Name:           "openshell",
		Namespace:      "openshell-abc",
		Route:          "route.example",
		RouteAddress:   "https://gw.example",
		GatewayVersion: "0.1.10",
		Phase:          "Ready",
	}})

	sdk, err := NewSDK(server.URL, cred)
	if err != nil {
		t.Fatalf("NewSDK: %v", err)
	}

	record, err := sdk.FindGateway(context.Background(), "openshell")
	if err != nil {
		t.Fatalf("FindGateway: %v", err)
	}
	if record.ID != "gw-1" || record.Namespace != "openshell-abc" || record.Version != "0.1.10" {
		t.Fatalf("unexpected record: %+v", record)
	}
	if record.Endpoint != "https://gw.example" {
		t.Fatalf("endpoint = %q, want the platform's published address", record.Endpoint)
	}
	if record.Address != "gw.example:443" {
		t.Fatalf("address = %q, want the dial address", record.Address)
	}
}

func TestFindGatewayMatchesNamespaceAndFallsBackToRoute(t *testing.T) {
	_, server, cred := newFakePlatform(t, []gatewayJSON{{
		ID:        "gw-1",
		Name:      "something-else",
		Namespace: "openshell-abc",
		Route:     "route.example:443",
	}})

	sdk, err := NewSDK(server.URL, cred)
	if err != nil {
		t.Fatalf("NewSDK: %v", err)
	}

	record, err := sdk.FindGateway(context.Background(), "openshell-abc")
	if err != nil {
		t.Fatalf("FindGateway by namespace: %v", err)
	}
	if record.Endpoint != "route.example:443" {
		t.Fatalf("endpoint = %q, want the route fallback", record.Endpoint)
	}
	if record.Address != "route.example:443" {
		t.Fatalf("address = %q, want the dial address", record.Address)
	}
}

func TestFindGatewayFailsClosed(t *testing.T) {
	t.Run("no match", func(t *testing.T) {
		_, server, cred := newFakePlatform(t, []gatewayJSON{{ID: "gw-1", Name: "other", Namespace: "other-ns"}})
		sdk, err := NewSDK(server.URL, cred)
		if err != nil {
			t.Fatalf("NewSDK: %v", err)
		}
		if _, err := sdk.FindGateway(context.Background(), "openshell"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("error = %v, want ErrNotFound", err)
		}
	})

	t.Run("two matches", func(t *testing.T) {
		_, server, cred := newFakePlatform(t, []gatewayJSON{
			{ID: "gw-1", Name: "openshell", Namespace: "openshell-a"},
			{ID: "gw-2", Name: "openshell", Namespace: "openshell-b"},
		})
		sdk, err := NewSDK(server.URL, cred)
		if err != nil {
			t.Fatalf("NewSDK: %v", err)
		}
		if _, err := sdk.FindGateway(context.Background(), "openshell"); !errors.Is(err, ErrAmbiguous) {
			t.Fatalf("error = %v, want ErrAmbiguous", err)
		}
	})

	t.Run("one record served twice", func(t *testing.T) {
		_, server, cred := newFakePlatform(t, []gatewayJSON{
			{ID: "gw-1", Name: "openshell", Namespace: "openshell-a"},
			{ID: "gw-1", Name: "openshell", Namespace: "openshell-a"},
		})
		sdk, err := NewSDK(server.URL, cred)
		if err != nil {
			t.Fatalf("NewSDK: %v", err)
		}
		if _, err := sdk.FindGateway(context.Background(), "openshell"); err != nil {
			t.Fatalf("a duplicated record must dedupe, got %v", err)
		}
	})
}

// TestFindGatewayReusesThePlatformToken proves the platform credential is
// renewed on demand rather than minted per call.
func TestFindGatewayReusesThePlatformToken(t *testing.T) {
	platform, server, cred := newFakePlatform(t, []gatewayJSON{{ID: "gw-1", Name: "openshell"}})
	sdk, err := NewSDK(server.URL, cred)
	if err != nil {
		t.Fatalf("NewSDK: %v", err)
	}

	for i := 0; i < 2; i++ {
		if _, err := sdk.FindGateway(context.Background(), "openshell"); err != nil {
			t.Fatalf("FindGateway: %v", err)
		}
	}

	platform.mu.Lock()
	defer platform.mu.Unlock()
	if platform.tokenRequests != 1 {
		t.Fatalf("token requests = %d, want 1 (the token is cached)", platform.tokenRequests)
	}
}

func TestFindGatewayRejectsEmptyNameWithoutNetwork(t *testing.T) {
	sdk, err := NewSDK("http://127.0.0.1:1", Credential{Issuer: "http://127.0.0.1:1", ClientID: "id", ClientSecret: "secret"})
	if err != nil {
		t.Fatalf("NewSDK: %v", err)
	}
	if _, err := sdk.FindGateway(context.Background(), ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("error = %v, want ErrInvalid", err)
	}
}

func TestNewSDKRequiresCompleteConfiguration(t *testing.T) {
	cases := map[string]struct {
		url  string
		cred Credential
	}{
		"no url":    {url: "", cred: Credential{Issuer: "https://issuer", ClientID: "id", ClientSecret: "secret"}},
		"no issuer": {url: "https://api", cred: Credential{ClientID: "id", ClientSecret: "secret"}},
		"no client": {url: "https://api", cred: Credential{Issuer: "https://issuer", ClientSecret: "secret"}},
		"no secret": {url: "https://api", cred: Credential{Issuer: "https://issuer", ClientID: "id"}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := NewSDK(tc.url, tc.cred); !errors.Is(err, ErrInvalid) {
				t.Fatalf("NewSDK error = %v, want ErrInvalid", err)
			}
		})
	}
}

func writeJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(value)
}

func TestNormalizeEndpoint(t *testing.T) {
	cases := map[string]string{
		"grpcs://gw.example:443": "gw.example:443",
		"grpcs://gw.example":     "gw.example:443",
		"https://gw.example":     "gw.example:443",
		"http://gw.example":      "gw.example:80",
		"gw.example:8443":        "gw.example:8443",
		"":                       "",
		"not a url":              "not a url",
	}
	for raw, want := range cases {
		if got := normalizeEndpoint(raw); got != want {
			t.Errorf("normalizeEndpoint(%q) = %q, want %q", raw, got, want)
		}
	}
}
