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
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	osdk "github.com/ai-openshell/sdk-go/openshell/v1"
	oserr "github.com/ai-openshell/sdk-go/openshell/v1/types"
)

// SDKWriter adapts ai-openshell/sdk-go to the Writer interface. It mirrors the
// read adapter's credential handling and retargeting and never logs a value.
type SDKWriter struct {
	workspace string
	mu        sync.RWMutex
	client    *osdk.Client
	auth      *Auth
	endpoint  string
	timeout   time.Duration
}

// NewSDKWriter builds the write adapter. It shares the same credential shape as
// NewSDK; the caller constructs it only when writes are enabled.
func NewSDKWriter(cfg SDKConfig) (*SDKWriter, error) {
	if cfg.Endpoint == "" || cfg.Issuer == "" || cfg.ClientID == "" || cfg.ClientSecret == "" {
		return nil, ErrInvalid
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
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
	client, err := osdk.NewClient(osdk.Config{Address: cfg.Endpoint, Auth: auth, Timeout: timeout})
	if err != nil {
		return nil, fmt.Errorf("%w: gateway write client", ErrInvalid)
	}
	return &SDKWriter{workspace: workspace, client: client, auth: auth,
		endpoint: cfg.Endpoint, timeout: timeout}, nil
}

// Retarget rebuilds the client for a new endpoint (gateway reprovisioning).
func (w *SDKWriter) Retarget(endpoint string) error {
	if endpoint == "" {
		return ErrInvalid
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if endpoint == w.endpoint && w.client != nil {
		return nil
	}
	client, err := osdk.NewClient(osdk.Config{Address: endpoint, Auth: w.auth, Timeout: w.timeout})
	if err != nil {
		return fmt.Errorf("%w: gateway write client", ErrInvalid)
	}
	w.client = client
	w.endpoint = endpoint
	return nil
}

// Endpoint reports the address in use.
func (w *SDKWriter) Endpoint() string {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.endpoint
}

func (w *SDKWriter) clientSnapshot() *osdk.Client {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.client
}

// fail maps an SDK error and drops a rejected token.
func (w *SDKWriter) fail(err error) error {
	mapped := mapErr(err)
	if mapped == ErrUnauthenticated && w.auth != nil {
		w.auth.Invalidate()
	}
	return mapped
}

// toSDKSpec converts the operator's create intent into the SDK request. It is a
// pure function so the mapping (including the providers that decide whether the
// sandbox sees placeholders or raw credentials) is pinned by a test.
func toSDKSpec(spec CreateSpec) *osdk.SandboxSpec {
	template := &osdk.SandboxTemplate{Image: spec.Image}
	if len(spec.DriverConfig) > 0 {
		template.DriverConfig = spec.DriverConfig
	}
	return &osdk.SandboxSpec{
		Template:      template,
		Command:       append([]string(nil), spec.Command...),
		RestartPolicy: oserr.SandboxRestartPolicy(spec.RestartPolicy),
		Environment:   copyStringMap(spec.Environment),
		Policy:        toSDKPolicy(spec.Policy),
		Providers:     append([]string(nil), spec.Providers...),
	}
}

func (w *SDKWriter) CreateSandbox(ctx context.Context, name string, spec CreateSpec) (Sandbox, error) {
	return observed("CreateSandbox", func() (Sandbox, error) {
		sdkSpec := toSDKSpec(spec)
		var options []osdk.CreateOption
		if len(spec.Labels) > 0 {
			options = append(options, osdk.WithLabels(copyStringMap(spec.Labels)))
		}
		created, err := w.clientSnapshot().Sandboxes().Create(ctx, w.workspace, name, sdkSpec, options...)
		if err != nil {
			return Sandbox{}, w.fail(err)
		}
		return toSandbox(created), nil
	})
}

func (w *SDKWriter) DeleteSandbox(ctx context.Context, name string) error {
	_, err := observed("DeleteSandbox", func() (struct{}, error) {
		_, err := w.clientSnapshot().Sandboxes().Delete(ctx, w.workspace, name, oserr.DeleteOptions{AllowMissing: true})
		if err != nil {
			return struct{}{}, w.fail(err)
		}
		return struct{}{}, nil
	})
	return err
}

func (w *SDKWriter) StopSandbox(ctx context.Context, name string) error {
	_, err := observed("StopSandbox", func() (struct{}, error) {
		if _, err := w.clientSnapshot().Sandboxes().Stop(ctx, w.workspace, name); err != nil {
			return struct{}{}, w.fail(err)
		}
		return struct{}{}, nil
	})
	return err
}

func (w *SDKWriter) StartSandbox(ctx context.Context, name string) error {
	_, err := observed("StartSandbox", func() (struct{}, error) {
		if _, err := w.clientSnapshot().Sandboxes().Start(ctx, w.workspace, name); err != nil {
			return struct{}{}, w.fail(err)
		}
		return struct{}{}, nil
	})
	return err
}

func (w *SDKWriter) Expose(ctx context.Context, sandbox, service string, targetPort uint32) (Service, error) {
	return w.ExposeWithOptions(ctx, sandbox, service, targetPort, ExposeOptions{})
}

func (w *SDKWriter) ExposeWithOptions(ctx context.Context, sandbox, service string, targetPort uint32, opts ExposeOptions) (Service, error) {
	return observed("Expose", func() (Service, error) {
		mode, err := exposeAuthorizationMode(opts.AuthorizationMode)
		if err != nil {
			return Service{}, err
		}
		endpoint, err := w.clientSnapshot().Services().Expose(ctx, w.workspace, sandbox, service, targetPort, true,
			osdk.ExposeServiceOptions{AuthorizationMode: mode})
		if err != nil {
			return Service{}, w.fail(err)
		}
		return Service{
			Name:              endpoint.Name,
			TargetPort:        endpoint.TargetPort,
			URL:               endpoint.URL,
			AuthorizationMode: authMode(endpoint.AuthorizationMode),
		}, nil
	})
}

// exposeAuthorizationMode maps the CRD value to the SDK's enum.
func exposeAuthorizationMode(value string) (osdk.ServiceAuthorizationMode, error) {
	switch value {
	case "", "strip":
		return osdk.ServiceAuthorizationModeStrip, nil
	case "bearer":
		return osdk.ServiceAuthorizationModeBearerPassthrough, nil
	default:
		return 0, fmt.Errorf("unknown authorization mode %q", value)
	}
}

func (w *SDKWriter) Unexpose(ctx context.Context, sandbox, service string) error {
	_, err := observed("Unexpose", func() (struct{}, error) {
		if _, err := w.clientSnapshot().Services().Delete(ctx, w.workspace, sandbox, service, oserr.DeleteOptions{AllowMissing: true}); err != nil {
			return struct{}{}, w.fail(err)
		}
		return struct{}{}, nil
	})
	return err
}

// Upload copies a local file into a sandbox. The SDK's file transport is a stub
// at the pinned version, so the bytes travel through the gateway Exec channel;
// see transfer.go.
func (w *SDKWriter) Upload(ctx context.Context, sandbox, localPath, remotePath string) error {
	if err := validateRemotePath(remotePath); err != nil {
		return err
	}
	data, err := os.ReadFile(localPath)
	if err != nil {
		return fmt.Errorf("%w: read %s: %v", ErrInvalid, localPath, err)
	}
	_, err = w.Exec(ctx, sandbox, []string{"/bin/sh", "-c", uploadScript(data, remotePath)})
	return err
}

// Download copies a file out of a sandbox through the gateway Exec channel.
func (w *SDKWriter) Download(ctx context.Context, sandbox, remotePath, localPath string) error {
	if err := validateRemotePath(remotePath); err != nil {
		return err
	}
	stdout, err := w.Exec(ctx, sandbox, []string{"/bin/sh", "-c", downloadCommand(remotePath)})
	if err != nil {
		return err
	}
	if len(stdout) > maxTransferBytes {
		return errTransferTooLarge
	}
	data, err := decodeDownload(stdout)
	if err != nil {
		return err
	}
	if err := os.WriteFile(localPath, data, 0o600); err != nil {
		return fmt.Errorf("write %s: %w", localPath, err)
	}
	return nil
}

func (w *SDKWriter) Exec(ctx context.Context, sandbox string, command []string) (string, error) {
	return observed("Exec", func() (string, error) {
		result, err := w.clientSnapshot().Exec().Run(ctx, w.workspace, sandbox, command)
		if err != nil {
			return "", w.fail(err)
		}
		if result.ExitCode != 0 {
			stderr := strings.TrimSpace(string(result.Stderr))
			if len(stderr) > 400 {
				stderr = stderr[:400]
			}
			return "", fmt.Errorf("%w: command exited %d: %s", ErrInvalid, result.ExitCode, stderr)
		}
		return strings.TrimSpace(string(result.Stdout)), nil
	})
}

func (w *SDKWriter) AttachProvider(ctx context.Context, sandbox, provider string) error {
	_, err := observed("AttachProvider", func() (struct{}, error) {
		result, err := w.clientSnapshot().Sandboxes().AttachProvider(ctx, w.workspace, sandbox, provider, 0)
		if err != nil {
			return struct{}{}, w.fail(err)
		}
		// Attached=false means the provider was already attached: the call is
		// idempotent and the reconcile loop relies on that.
		if result == nil {
			return struct{}{}, fmt.Errorf("%w: attach provider %q returned no result", ErrInvalid, provider)
		}
		return struct{}{}, nil
	})
	return err
}

func (w *SDKWriter) Providers(ctx context.Context, sandbox string) ([]string, error) {
	return observed("Providers", func() ([]string, error) {
		providers, err := w.clientSnapshot().Sandboxes().ListAllProviders(ctx, w.workspace, sandbox)
		if err != nil {
			return nil, w.fail(err)
		}
		names := make([]string, 0, len(providers))
		for _, provider := range providers {
			if provider == nil || provider.Name == "" {
				continue
			}
			names = append(names, provider.Name)
		}
		sort.Strings(names)
		return names, nil
	})
}

// toSDKPolicy converts the operator's policy document into the SDK type.
func toSDKPolicy(policy *Policy) *oserr.SandboxPolicy {
	if policy == nil {
		return nil
	}
	out := &oserr.SandboxPolicy{Version: policy.Version}
	if policy.Filesystem != nil {
		out.Filesystem = &oserr.FilesystemPolicy{
			IncludeWorkdir: policy.Filesystem.IncludeWorkdir,
			ReadOnly:       append([]string(nil), policy.Filesystem.ReadOnly...),
			ReadWrite:      append([]string(nil), policy.Filesystem.ReadWrite...),
		}
	}
	if policy.Landlock != nil {
		out.Landlock = &oserr.LandlockPolicy{Compatibility: policy.Landlock.Compatibility}
	}
	if policy.Process != nil {
		out.Process = &oserr.ProcessPolicy{RunAsUser: policy.Process.RunAsUser, RunAsGroup: policy.Process.RunAsGroup}
	}
	if len(policy.NetworkPolicies) > 0 {
		out.NetworkPolicies = make(map[string]oserr.NetworkPolicyRule, len(policy.NetworkPolicies))
		for key, rule := range policy.NetworkPolicies {
			converted := oserr.NetworkPolicyRule{Name: rule.Name}
			for _, endpoint := range rule.Endpoints {
				converted.Endpoints = append(converted.Endpoints, oserr.PolicyNetworkEndpoint{Host: endpoint.Host, Port: endpoint.Port})
			}
			for _, binary := range rule.Binaries {
				converted.Binaries = append(converted.Binaries, oserr.PolicyNetworkBinary{Path: binary.Path})
			}
			out.NetworkPolicies[key] = converted
		}
	}
	return out
}

func copyStringMap(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for key, value := range in {
		out[key] = value
	}
	return out
}
