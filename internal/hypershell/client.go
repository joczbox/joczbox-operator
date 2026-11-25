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
// resolves the gateway that hosts a workspace. It never returns credentials
// in errors or logs.
package hypershell

import (
	"context"
	"errors"

	hsclient "github.com/openshift-online/hypershell/components/sdk-go/client"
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
	Endpoint  string
	Version   string
	Phase     string
}

// Discovery resolves a gateway by name or namespace. Exactly one match is
// required; zero or many are errors (fail closed).
type Discovery interface {
	FindGateway(ctx context.Context, nameOrNamespace string) (Gateway, error)
}

// SDK is the platform-API-backed Discovery.
type SDK struct {
	client *hsclient.Client
}

// NewSDK builds a discovery client. token is a platform access token.
func NewSDK(baseURL, token string) (*SDK, error) {
	c, err := hsclient.NewClient(baseURL, token)
	if err != nil {
		return nil, errors.Join(ErrInvalid, err)
	}
	return &SDK{client: c}, nil
}

// FindGateway lists gateway records and requires exactly one match by name or
// namespace.
func (s *SDK) FindGateway(ctx context.Context, nameOrNamespace string) (Gateway, error) {
	if nameOrNamespace == "" {
		return Gateway{}, ErrInvalid
	}

	var matches []Gateway
	seen := map[string]struct{}{}
	it := s.client.Gateways().ListAll(ctx, nil)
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
