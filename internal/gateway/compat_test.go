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
	"os"
	"testing"
	"time"
)

// TestLiveGatewayCompatibility is the read-only compatibility spike. It runs
// only where a gateway and a credential are reachable, reads everything the
// operator reads, and asserts nothing else. CI skips it; the shadow deployment
// fills the `make compat` target and records the result with the audit.
//
// Environment:
//
//	OPENSHELL_COMPAT_ENDPOINT        gateway address
//	OPENSHELL_COMPAT_ISSUER          OIDC issuer
//	OPENSHELL_COMPAT_CLIENT_ID       service-account client id
//	OPENSHELL_COMPAT_CLIENT_SECRET   service-account client secret
//	OPENSHELL_COMPAT_AUDIENCE        optional audience
func TestLiveGatewayCompatibility(t *testing.T) {
	endpoint := os.Getenv("OPENSHELL_COMPAT_ENDPOINT")
	issuer := os.Getenv("OPENSHELL_COMPAT_ISSUER")
	clientID := os.Getenv("OPENSHELL_COMPAT_CLIENT_ID")
	clientSecret := os.Getenv("OPENSHELL_COMPAT_CLIENT_SECRET")
	if endpoint == "" || issuer == "" || clientID == "" || clientSecret == "" {
		t.Skip("set OPENSHELL_COMPAT_ENDPOINT, _ISSUER, _CLIENT_ID and _CLIENT_SECRET to run the live spike")
	}

	sdk, err := NewSDK(SDKConfig{
		Endpoint:     endpoint,
		Issuer:       issuer,
		ClientID:     clientID,
		ClientSecret: clientSecret,
		Audience:     os.Getenv("OPENSHELL_COMPAT_AUDIENCE"),
		Timeout:      20 * time.Second,
	})
	if err != nil {
		t.Fatalf("build adapter: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	status, err := sdk.Status(ctx)
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if !status.Reachable {
		t.Fatal("Status reported an unreachable gateway")
	}
	t.Logf("gateway version %s (auth %s)", status.Version, status.AuthMode)

	sandboxes, err := sdk.ListSandboxes(ctx)
	if err != nil {
		t.Fatalf("ListSandboxes: %v", err)
	}
	t.Logf("observed %d sandbox(es)", len(sandboxes))

	for _, listed := range sandboxes {
		sandbox, err := sdk.GetSandbox(ctx, listed.Name)
		if err != nil {
			t.Fatalf("GetSandbox(%s): %v", listed.Name, err)
		}
		services, err := sdk.ListServices(ctx, sandbox.Name)
		if err != nil {
			t.Fatalf("ListServices(%s): %v", listed.Name, err)
		}
		policy, err := sdk.PolicyStatus(ctx, sandbox.Name)
		if err != nil && !errors.Is(err, ErrNotFound) {
			t.Fatalf("PolicyStatus(%s): %v", listed.Name, err)
		}
		t.Logf("sandbox %s phase=%s policy=%d services=%d", sandbox.Name, sandbox.Phase, policy.Version, len(services))
	}
}
