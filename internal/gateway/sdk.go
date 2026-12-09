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
	"fmt"
	"io"
	"sort"
	"sync"
	"time"

	osdk "github.com/ai-openshell/sdk-go/openshell/v1"
	oserr "github.com/ai-openshell/sdk-go/openshell/v1/types"
)

// SDKConfig configures the OpenShell SDK adapter. Credential values are held
// only in memory.
type SDKConfig struct {
	Endpoint string
	// Workspace is the OpenShell workspace scope every call targets. Empty
	// means DefaultWorkspace, so an installation that declares none behaves as
	// before.
	Workspace    string
	Issuer       string
	ClientID     string
	ClientSecret string
	Audience     string
	Timeout      time.Duration
	// Version is the platform-reported gateway version. GetGatewayInfo requires
	// the gateway's admin role, which this operator does not hold.
	Version string
}

// SDK adapts ai-openshell/sdk-go to the read-only Gateway interface.
//
// The client is replaceable so a reprovisioned gateway can be followed without a
// restart: Retarget rebuilds it for the new endpoint, keeping the credential.
type SDK struct {
	workspace string
	mu        sync.RWMutex
	client    *osdk.Client
	auth      *Auth
	endpoint  string
	timeout   time.Duration
	version   string
}

// NewSDK builds the adapter with a renewing in-memory client-credentials
// source.
func NewSDK(cfg SDKConfig) (*SDK, error) {
	if cfg.Endpoint == "" || cfg.Issuer == "" || cfg.ClientID == "" || cfg.ClientSecret == "" {
		return nil, ErrInvalid
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	workspace := cfg.Workspace
	if workspace == "" {
		workspace = DefaultWorkspace
	}

	auth, err := NewAuth(Credential{
		Issuer:       cfg.Issuer,
		ClientID:     cfg.ClientID,
		ClientSecret: cfg.ClientSecret,
		Audience:     cfg.Audience,
	})
	if err != nil {
		return nil, err
	}

	client, err := osdk.NewClient(osdk.Config{
		Address: cfg.Endpoint,
		Auth:    auth,
		Timeout: timeout,
	})
	if err != nil {
		return nil, fmt.Errorf("%w: gateway client", ErrInvalid)
	}
	return &SDK{client: client, auth: auth, endpoint: cfg.Endpoint, timeout: timeout,
		version: cfg.Version, workspace: workspace}, nil
}

// Retarget rebuilds the client for a new endpoint. It is a no-op when the
// endpoint is unchanged, so a periodic re-discovery costs nothing.
func (s *SDK) Retarget(endpoint string) error {
	if endpoint == "" {
		return ErrInvalid
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if endpoint == s.endpoint && s.client != nil {
		return nil
	}

	client, err := osdk.NewClient(osdk.Config{
		Address: endpoint,
		Auth:    s.auth,
		Timeout: s.timeout,
	})
	if err != nil {
		return fmt.Errorf("%w: gateway client", ErrInvalid)
	}
	s.client = client
	s.endpoint = endpoint
	return nil
}

// Endpoint reports the gateway address the adapter currently uses.
func (s *SDK) Endpoint() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.endpoint
}

// clientSnapshot returns the current client; a concurrent Retarget swaps it
// without disturbing an in-flight call.
func (s *SDK) clientSnapshot() *osdk.Client {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.client
}

// Status reports gateway version and reachability.
//
// Reachability is proven by a sandbox listing — a read the operator's gateway
// role actually grants. Health().GetGatewayInfo requires the gateway's admin
// role, so it must not be the liveness probe for a read-only identity; the
// version comes from the platform's Gateway record instead.
func (s *SDK) Status(ctx context.Context) (Status, error) {
	return observed("Status", func() (Status, error) {
		if _, err := s.clientSnapshot().Sandboxes().ListAll(ctx, s.workspace); err != nil {
			return Status{}, s.fail(err)
		}
		return Status{Version: s.version, Reachable: true, AuthMode: "oidc"}, nil
	})
}

// GetSandbox reads one sandbox.
func (s *SDK) GetSandbox(ctx context.Context, name string) (Sandbox, error) {
	return observed("GetSandbox", func() (Sandbox, error) {
		sb, err := s.clientSnapshot().Sandboxes().Get(ctx, s.workspace, name)
		if err != nil {
			return Sandbox{}, s.fail(err)
		}
		return toSandbox(sb), nil
	})
}

// ListSandboxes lists sandboxes in the workspace.
func (s *SDK) ListSandboxes(ctx context.Context) ([]Sandbox, error) {
	return observed("ListSandboxes", func() ([]Sandbox, error) {
		list, err := s.clientSnapshot().Sandboxes().ListAll(ctx, s.workspace)
		if err != nil {
			return nil, s.fail(err)
		}
		out := make([]Sandbox, 0, len(list))
		for _, sb := range list {
			if sb == nil {
				continue
			}
			out = append(out, toSandbox(sb))
		}
		return out, nil
	})
}

// OpenShellWorkspaceExists reports whether a scope exists.
func (s *SDK) OpenShellWorkspaceExists(ctx context.Context, name string) (bool, error) {
	return observed("OpenShellWorkspaceExists", func() (bool, error) {
		_, err := s.clientSnapshot().Workspaces().Get(ctx, name)
		if err == nil {
			return true, nil
		}
		if mapped := s.fail(err); errors.Is(mapped, ErrNotFound) {
			return false, nil
		}
		return false, s.fail(err)
	})
}

// ProviderExists reports whether a provider is defined in the scope.
func (s *SDK) ProviderExists(ctx context.Context, name string) (bool, error) {
	return observed("ProviderExists", func() (bool, error) {
		_, err := s.clientSnapshot().Providers().Get(ctx, s.workspace, name)
		if err == nil {
			return true, nil
		}
		if mapped := s.fail(err); errors.Is(mapped, ErrNotFound) {
			return false, nil
		}
		return false, s.fail(err)
	})
}

// ListProviders lists the providers attached to a sandbox.
func (s *SDK) ListProviders(ctx context.Context, sandbox string) ([]string, error) {
	return observed("ListProviders", func() ([]string, error) {
		list, err := s.clientSnapshot().Sandboxes().ListAllProviders(ctx, s.workspace, sandbox)
		if err != nil {
			return nil, s.fail(err)
		}
		out := make([]string, 0, len(list))
		for _, provider := range list {
			if provider == nil {
				continue
			}
			out = append(out, provider.Name)
		}
		sort.Strings(out)
		return out, nil
	})
}

// ListServices lists exposed services for a sandbox.
func (s *SDK) ListServices(ctx context.Context, sandbox string) ([]Service, error) {
	return observed("ListServices", func() ([]Service, error) {
		list, err := s.clientSnapshot().Services().ListAll(ctx, s.workspace, sandbox)
		if err != nil {
			return nil, s.fail(err)
		}
		out := make([]Service, 0, len(list))
		for _, svc := range list {
			if svc == nil {
				continue
			}
			out = append(out, Service{
				Name:              svc.Name,
				TargetPort:        svc.TargetPort,
				URL:               svc.URL,
				AuthorizationMode: authMode(svc.AuthorizationMode),
			})
		}
		return out, nil
	})
}

// PolicyStatus reads the loaded policy revision.
func (s *SDK) PolicyStatus(ctx context.Context, sandbox string) (PolicyStatus, error) {
	return observed("PolicyStatus", func() (PolicyStatus, error) {
		st, err := s.clientSnapshot().Policy().GetStatus(ctx, s.workspace, sandbox)
		if err != nil {
			return PolicyStatus{}, s.fail(err)
		}
		return PolicyStatus{
			Version: st.ActiveVersion,
			Hash:    st.Revision.PolicyHash,
			Loaded:  st.Revision.Status == oserr.PolicyLoadStatusLoaded,
		}, nil
	})
}

// SSHTunnel forwards a new TCP stream to the sandbox's SSH service. The
// session token is created and revoked inside the SDK; it is never returned to
// the caller, so it cannot reach a log or an argv.
//
// The caller owns the returned stream and must close it. Closing it revokes the
// underlying SSH session.
func (s *SDK) SSHTunnel(ctx context.Context, sandbox string, port uint32) (io.ReadWriteCloser, error) {
	client := s.clientSnapshot()
	if client == nil {
		return nil, ErrUnavailable
	}
	if port == 0 {
		port = 22
	}
	stream, err := client.SSH().Tunnel(ctx, s.workspace, sandbox, port)
	if err != nil {
		return nil, s.fail(err)
	}
	return stream, nil
}

func toSandbox(sb *osdk.Sandbox) Sandbox {
	conds := make([]Condition, 0, len(sb.Status.Conditions))
	for _, c := range sb.Status.Conditions {
		conds = append(conds, Condition{
			Type:    c.Type,
			Status:  c.Status,
			Reason:  c.Reason,
			Message: c.Message,
		})
	}
	return Sandbox{
		ID:                     sb.ID,
		Name:                   sb.Name,
		Phase:                  string(sb.Status.Phase),
		Conditions:             conds,
		PolicyVersion:          sb.Status.CurrentPolicyVersion,
		Labels:                 sb.Labels,
		MainProcessStartedAtMs: sb.Status.MainProcessStartedAtMs,
		HostKeyFingerprint:     sb.HostKeyFingerprint,
	}
}

func authMode(m oserr.ServiceAuthorizationMode) string {
	switch m {
	case oserr.ServiceAuthorizationModeStrip:
		return "strip"
	case oserr.ServiceAuthorizationModeBearerPassthrough:
		return "bearer-passthrough"
	default:
		return "unspecified"
	}
}

// fail maps an SDK error and drops a cached token the server rejected, so the
// next call mints a fresh one instead of replaying a token that still looks
// valid locally.
func (s *SDK) fail(err error) error {
	mapped := mapErr(err)
	if mapped == ErrUnauthenticated && s.auth != nil {
		s.auth.Invalidate()
	}
	return mapped
}

// mapErr converts SDK status errors into the adapter's sentinels. The original
// error is kept in the chain: the sentinel drives conditions, the cause explains
// them (dial, TLS, audience, DNS). It carries no credential material.
func mapErr(err error) error {
	var se *oserr.StatusError
	if errors.As(err, &se) {
		sentinel := ErrUnknown
		switch se.Code {
		case oserr.ErrorNotFound:
			sentinel = ErrNotFound
		case oserr.ErrorUnauthenticated, oserr.ErrorPermissionDenied:
			sentinel = ErrUnauthenticated
		case oserr.ErrorUnavailable, oserr.ErrorDeadlineExceeded, oserr.ErrorCancelled:
			sentinel = ErrUnavailable
		case oserr.ErrorAlreadyExists:
			sentinel = ErrAlreadyExists
		case oserr.ErrorInvalidArgument, oserr.ErrorConflict:
			sentinel = ErrInvalid
		}
		return errors.Join(sentinel, err)
	}
	return errors.Join(ErrUnknown, err)
}
