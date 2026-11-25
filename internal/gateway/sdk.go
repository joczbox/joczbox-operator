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
	"time"

	osdk "github.com/ai-openshell/sdk-go/openshell/v1"
	"github.com/ai-openshell/sdk-go/openshell/v1/oidc"
	oserr "github.com/ai-openshell/sdk-go/openshell/v1/types"
)

// SDKConfig configures the OpenShell SDK adapter. Credential values are held
// only in memory.
type SDKConfig struct {
	Endpoint     string
	Issuer       string
	ClientID     string
	ClientSecret string
	Audience     string
	Timeout      time.Duration
}

// SDK adapts ai-openshell/sdk-go to the read-only Gateway interface.
type SDK struct {
	client *osdk.Client
}

// NewSDK builds the adapter with an in-memory client-credentials source.
func NewSDK(cfg SDKConfig) (*SDK, error) {
	if cfg.Endpoint == "" || cfg.Issuer == "" || cfg.ClientID == "" || cfg.ClientSecret == "" {
		return nil, ErrInvalid
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = 15 * time.Second
	}

	auth, err := oidc.NewClientCredentialsAuth(
		oidc.WithIssuer(cfg.Issuer),
		oidc.WithClientID(cfg.ClientID),
		oidc.WithClientSecret(cfg.ClientSecret),
		oidc.WithAudience(cfg.Audience),
		oidc.WithInMemory(),
	)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnauthenticated, err)
	}

	client, err := osdk.NewClient(osdk.Config{
		Address: cfg.Endpoint,
		Auth:    auth,
		Timeout: timeout,
	})
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	return &SDK{client: client}, nil
}

// Status reports gateway version and reachability.
func (s *SDK) Status(ctx context.Context) (Status, error) {
	info, err := s.client.Health().GetGatewayInfo(ctx)
	if err != nil {
		return Status{}, mapErr(err)
	}
	return Status{Version: info.Version, Reachable: true, AuthMode: "oidc"}, nil
}

// GetSandbox reads one sandbox.
func (s *SDK) GetSandbox(ctx context.Context, name string) (Sandbox, error) {
	sb, err := s.client.Sandboxes().Get(ctx, Workspace, name)
	if err != nil {
		return Sandbox{}, mapErr(err)
	}
	return toSandbox(sb), nil
}

// ListSandboxes lists sandboxes in the workspace.
func (s *SDK) ListSandboxes(ctx context.Context) ([]Sandbox, error) {
	list, err := s.client.Sandboxes().ListAll(ctx, Workspace)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]Sandbox, 0, len(list))
	for _, sb := range list {
		if sb == nil {
			continue
		}
		out = append(out, toSandbox(sb))
	}
	return out, nil
}

// ListServices lists exposed services for a sandbox.
func (s *SDK) ListServices(ctx context.Context, sandbox string) ([]Service, error) {
	list, err := s.client.Services().ListAll(ctx, Workspace, sandbox)
	if err != nil {
		return nil, mapErr(err)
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
}

// PolicyStatus reads the loaded policy revision.
func (s *SDK) PolicyStatus(ctx context.Context, sandbox string) (PolicyStatus, error) {
	st, err := s.client.Policy().GetStatus(ctx, Workspace, sandbox)
	if err != nil {
		return PolicyStatus{}, mapErr(err)
	}
	return PolicyStatus{
		Version: st.ActiveVersion,
		Hash:    st.Revision.PolicyHash,
		Loaded:  st.Revision.Status == oserr.PolicyLoadStatusLoaded,
	}, nil
}

func toSandbox(sb *osdk.Sandbox) Sandbox {
	conds := make([]Condition, 0, len(sb.Status.Conditions))
	for _, c := range sb.Status.Conditions {
		conds = append(conds, Condition{
			Type:    c.Type,
			Status:  string(c.Status),
			Reason:  c.Reason,
			Message: c.Message,
		})
	}
	return Sandbox{
		Name:          sb.Name,
		Phase:         string(sb.Status.Phase),
		Conditions:    conds,
		PolicyVersion: sb.Status.CurrentPolicyVersion,
		Labels:        sb.Labels,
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

// mapErr converts SDK status errors into the adapter's sentinels.
func mapErr(err error) error {
	var se *oserr.StatusError
	if errors.As(err, &se) {
		switch se.Code {
		case oserr.ErrorNotFound:
			return ErrNotFound
		case oserr.ErrorUnauthenticated, oserr.ErrorPermissionDenied:
			return ErrUnauthenticated
		case oserr.ErrorUnavailable, oserr.ErrorDeadlineExceeded, oserr.ErrorCancelled:
			return ErrUnavailable
		case oserr.ErrorInvalidArgument, oserr.ErrorAlreadyExists, oserr.ErrorConflict:
			return ErrInvalid
		default:
			return ErrUnknown
		}
	}
	return errors.Join(ErrUnknown, err)
}
