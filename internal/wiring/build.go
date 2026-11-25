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

// Package wiring constructs the external adapters for the manager. It is the
// only place that knows how a credential becomes a gateway client, keeping the
// controller package free of SDK imports.
package wiring

import (
	"context"
	"fmt"
	"time"

	"github.com/ai-openshell/sdk-go/openshell/v1/oidc"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/joczbox/joczbox-operator/internal/gateway"
	"github.com/joczbox/joczbox-operator/internal/hypershell"
)

// Config describes how to build the adapters.
type Config struct {
	// HypershellURL is the platform API base URL. Empty disables adapters.
	HypershellURL string
	// CredentialRef names the Secret holding the platform OIDC credential.
	CredentialRef types.NamespacedName
	// GatewayName is the platform Gateway name (or namespace) to resolve.
	GatewayName string
	// Timeout bounds credential minting and discovery.
	Timeout time.Duration
}

// Adapters are the constructed read-only clients.
type Adapters struct {
	Discovery hypershell.Discovery
	Gateway   gateway.Gateway
	// Gateway record resolved at startup (namespace, endpoint, version).
	Record hypershell.Gateway
}

// Build loads the credential, mints a platform token, resolves the gateway and
// constructs the OpenShell adapter.
//
// The platform token is minted once at startup. Periodic renewal is part of the
// credential increment; S0 only performs startup discovery and per-reconcile
// reads through the OpenShell adapter (which renews in memory).
func Build(ctx context.Context, reader client.Reader, cfg Config) (*Adapters, error) {
	if cfg.HypershellURL == "" {
		return nil, fmt.Errorf("hypershell URL is empty")
	}
	if cfg.GatewayName == "" {
		return nil, fmt.Errorf("gateway name is empty")
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cred, err := hypershell.LoadCredential(ctx, reader, cfg.CredentialRef)
	if err != nil {
		return nil, fmt.Errorf("load credential %s: %w", cfg.CredentialRef, err)
	}

	token, err := oidc.ClientCredentials(ctx,
		oidc.WithIssuer(cred.Issuer),
		oidc.WithClientID(cred.ClientID),
		oidc.WithClientSecret(cred.ClientSecret),
		oidc.WithAudience(cred.Audience),
		oidc.WithInMemory(),
	)
	if err != nil {
		return nil, fmt.Errorf("mint platform token: %w", err)
	}

	discovery, err := hypershell.NewSDK(cfg.HypershellURL, token.AccessToken)
	if err != nil {
		return nil, fmt.Errorf("platform client: %w", err)
	}

	record, err := discovery.FindGateway(ctx, cfg.GatewayName)
	if err != nil {
		return nil, fmt.Errorf("resolve gateway %q: %w", cfg.GatewayName, err)
	}

	gw, err := gateway.NewSDK(gateway.SDKConfig{
		Endpoint:     record.Endpoint,
		Issuer:       cred.Issuer,
		ClientID:     cred.ClientID,
		ClientSecret: cred.ClientSecret,
		Audience:     cred.Audience,
		Timeout:      15 * time.Second,
	})
	if err != nil {
		return nil, fmt.Errorf("gateway client: %w", err)
	}

	return &Adapters{Discovery: discovery, Gateway: gw, Record: record}, nil
}
