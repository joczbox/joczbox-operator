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
// only place that knows how a credential becomes a platform and gateway client,
// keeping the controller package free of SDK imports.
package wiring

import (
	"context"
	"fmt"
	"time"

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
	// OpenShellWorkspace is the gateway scope this installation owns. Empty
	// means the gateway default.
	OpenShellWorkspace string
	// EnableWrites constructs the gateway write adapter. False keeps the
	// operator read-only even though the flag exists.
	EnableWrites bool
	// Timeout bounds one build attempt.
	Timeout time.Duration
}

// Adapters are the constructed read-only clients.
type Adapters struct {
	Discovery hypershell.Discovery
	Gateway   gateway.Gateway
	// Writer is nil unless writes are enabled.
	Writer gateway.Writer
	// Record is the gateway record resolved by this build.
	Record hypershell.Gateway
}

// Build loads the credential, resolves the gateway and constructs the OpenShell
// adapter.
//
// Both clients mint their bearer tokens on demand from a renewing source, so a
// long-lived operator keeps working across token expiry and can be re-resolved
// after the gateway is reprovisioned.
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

	creds, err := hypershell.LoadCredentials(ctx, reader, cfg.CredentialRef)
	if err != nil {
		return nil, fmt.Errorf("load credential %s: %w", cfg.CredentialRef, err)
	}

	discovery, err := hypershell.NewSDK(cfg.HypershellURL, creds.Platform)
	if err != nil {
		return nil, fmt.Errorf("platform client: %w", err)
	}

	record, err := discovery.FindGateway(ctx, cfg.GatewayName)
	if err != nil {
		return nil, fmt.Errorf("resolve gateway %q: %w", cfg.GatewayName, err)
	}

	// The gateway is authenticated with its own grant: its audience names the
	// gateway, never the management API.
	gw, err := gateway.NewSDK(gateway.SDKConfig{
		Endpoint:     record.Address,
		Workspace:    cfg.OpenShellWorkspace,
		Issuer:       creds.Gateway.Issuer,
		ClientID:     creds.Gateway.ClientID,
		ClientSecret: creds.Gateway.ClientSecret,
		Audience:     creds.Gateway.Audience,
		Timeout:      15 * time.Second,
		Version:      record.Version,
	})
	if err != nil {
		return nil, fmt.Errorf("gateway client: %w", err)
	}

	var writer gateway.Writer
	if cfg.EnableWrites {
		writer, err = gateway.NewSDKWriter(gateway.SDKConfig{
			Endpoint:     record.Address,
			Workspace:    cfg.OpenShellWorkspace,
			Issuer:       creds.Gateway.Issuer,
			ClientID:     creds.Gateway.ClientID,
			ClientSecret: creds.Gateway.ClientSecret,
			Audience:     creds.Gateway.Audience,
			Timeout:      30 * time.Second,
		})
		if err != nil {
			return nil, fmt.Errorf("gateway write client: %w", err)
		}
	}

	return &Adapters{Discovery: discovery, Gateway: gw, Writer: writer, Record: record}, nil
}

// Retry controls the background resolution loop.
type Retry struct {
	// Initial is the first wait after a failure (default 2s).
	Initial time.Duration
	// Max caps the wait (default 60s).
	Max time.Duration
}

func (r Retry) normalized() (time.Duration, time.Duration) {
	initial := r.Initial
	if initial <= 0 {
		initial = 2 * time.Second
	}
	maxWait := r.Max
	if maxWait < initial {
		maxWait = 60 * time.Second
	}
	return initial, maxWait
}

// ResolveWithRetry builds the adapters until it succeeds, then hands them to
// onReady and returns. It is meant to run in a goroutine: startup must never
// wait for the platform, so the health endpoints answer immediately and a
// failure is reported as a condition instead of a delayed rollout.
//
// build must be safe to call repeatedly; onReady is called exactly once, on the
// goroutine that runs this loop.
func ResolveWithRetry(
	ctx context.Context,
	build func(context.Context) (*Adapters, error),
	onReady func(*Adapters),
	onFailure func(error, time.Duration),
	retry Retry,
) {
	initial, maxWait := retry.normalized()
	delay := initial

	for {
		adapters, err := build(ctx)
		if err == nil {
			if onReady != nil {
				onReady(adapters)
			}
			return
		}
		if ctx.Err() != nil {
			return
		}
		if onFailure != nil {
			onFailure(err, delay)
		}

		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}

		delay *= 2
		if delay > maxWait {
			delay = maxWait
		}
	}
}
