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

// Package hypershell is the operator's only path to the platform API. It
// resolves the gateway that hosts a workspace and mints a platform token on
// demand, so re-discovery works after a gateway is reprovisioned. It never
// returns credentials in errors or logs.
package hypershell

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/ai-openshell/sdk-go/openshell/v1/oidc"
	hsclient "github.com/openshift-online/hypershell/components/sdk-go/client"
	hstypes "github.com/openshift-online/hypershell/components/sdk-go/types"

	"github.com/joczbox/joczbox-operator/internal/token"
)

// Sentinel errors mapped by the controller onto conditions.
var (
	ErrNotFound        = errors.New("hypershell: gateway not found")
	ErrAmbiguous       = errors.New("hypershell: multiple gateways match")
	ErrUnauthenticated = errors.New("hypershell: unauthenticated")
	ErrUnavailable     = errors.New("hypershell: unavailable")
	ErrInvalid         = errors.New("hypershell: invalid configuration")
)

// Gateway is the subset of the platform Gateway record the operator needs.
type Gateway struct {
	ID        string
	Name      string
	Namespace string
	// Endpoint is the address the platform publishes (a URL such as
	// grpcs://host:443). It is what status reports.
	Endpoint string
	// Address is the host:port the gateway client dials. It is derived from
	// Endpoint because the SDK appends its own port.
	Address string
	Version string
	Phase   string
}

// Discovery resolves a gateway by name or namespace. Exactly one match is
// required; zero or many are errors (fail closed).
type Discovery interface {
	FindGateway(ctx context.Context, nameOrNamespace string) (Gateway, error)
}

// SDK is the platform-API-backed Discovery.
//
// The platform token is minted on demand from the credential and cached by a
// renewing source; the REST client is constructed per call from the current
// token. That makes a long-lived operator able to re-discover without a restart.
type SDK struct {
	baseURL string
	tokens  *token.Source
}

// NewSDK builds a discovery client. The credential is used only to mint tokens.
func NewSDK(baseURL string, cred Credential) (*SDK, error) {
	if baseURL == "" || cred.Issuer == "" || cred.ClientID == "" || cred.ClientSecret == "" {
		return nil, ErrInvalid
	}
	return &SDK{baseURL: baseURL, tokens: token.New(platformMint(cred), cred.ClientSecret)}, nil
}

// Invalidate drops the cached platform token so the next discovery mints one.
func (s *SDK) Invalidate() { s.tokens.Invalidate() }

// FindGateway lists gateway records and requires exactly one match by name or
// namespace.
func (s *SDK) FindGateway(ctx context.Context, nameOrNamespace string) (Gateway, error) {
	if nameOrNamespace == "" {
		return Gateway{}, ErrInvalid
	}

	platformToken, err := s.tokens.Token(ctx)
	if err != nil {
		return Gateway{}, fmt.Errorf("%w: %s", ErrUnauthenticated, err)
	}

	client, err := hsclient.NewClient(s.baseURL, platformToken)
	if err != nil {
		return Gateway{}, errors.Join(ErrInvalid, err)
	}

	var matches []Gateway
	seen := map[string]struct{}{}
	// ListAll dereferences its options unconditionally; nil panics. Pass an
	// empty value rather than relying on the SDK's tolerance.
	it := client.Gateways().ListAll(ctx, &hstypes.ListOptions{})
	for it.Next() {
		g := it.Item()
		if g.Name != nameOrNamespace && g.Namespace != nameOrNamespace {
			continue
		}
		if _, ok := seen[g.ID]; ok {
			continue
		}
		seen[g.ID] = struct{}{}
		endpoint := g.RouteAddress
		if endpoint == "" {
			endpoint = g.Route
		}
		matches = append(matches, Gateway{
			ID:        g.ID,
			Name:      g.Name,
			Namespace: g.Namespace,
			Endpoint:  endpoint,
			Address:   normalizeEndpoint(endpoint),
			Version:   g.GatewayVersion,
			Phase:     g.Phase,
		})
	}
	if err := it.Err(); err != nil {
		return Gateway{}, errors.Join(ErrUnavailable, err)
	}

	switch len(matches) {
	case 0:
		return Gateway{}, ErrNotFound
	case 1:
		return matches[0], nil
	default:
		return Gateway{}, ErrAmbiguous
	}
}

// platformMint exchanges the platform credential for an access token. Failures
// carry no secret: the token source redacts the client secret before returning.
func platformMint(cred Credential) token.MintFunc {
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

// normalizeEndpoint converts the platform's route URL into the host:port the
// gateway client dials. The record carries a URL (grpcs://host:443); the SDK
// appends its own port, so passing the URL through produces "too many colons".
func normalizeEndpoint(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if !strings.Contains(raw, "://") {
		return raw
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" {
		return raw
	}
	host := parsed.Hostname()
	if parsed.Port() != "" {
		return net.JoinHostPort(host, parsed.Port())
	}
	port := "443"
	if parsed.Scheme == "http" || parsed.Scheme == "grpc" {
		port = "80"
	}
	return net.JoinHostPort(host, port)
}
