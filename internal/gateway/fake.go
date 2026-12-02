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
	"sort"
)

// Fake is an in-memory Gateway for unit and envtest use.
type Fake struct {
	// Endpoint and Retargets record re-discovery: the controller must retarget
	// the adapter when the platform reports a new gateway address.
	Endpoint  string
	Retargets []string
	// Providers is the attached provider set per sandbox, returned by
	// ListProviders.
	Providers map[string][]string

	StatusFn         func(ctx context.Context) (Status, error)
	GetSandboxFn     func(ctx context.Context, name string) (Sandbox, error)
	ListSandboxesFn  func(ctx context.Context) ([]Sandbox, error)
	ListServicesFn   func(ctx context.Context, sandbox string) ([]Service, error)
	ListProvidersFn  func(ctx context.Context, sandbox string) ([]string, error)
	ProviderExistsFn func(ctx context.Context, name string) (bool, error)
	// WorkspaceExistsFn overrides whether a scope exists; absent, every scope
	// exists so existing fixtures need no change.
	WorkspaceExistsFn func(ctx context.Context, name string) (bool, error)
	PolicyStatusFn    func(ctx context.Context, sandbox string) (PolicyStatus, error)
}

func (f *Fake) Status(ctx context.Context) (Status, error) {
	if f.StatusFn != nil {
		return f.StatusFn(ctx)
	}
	return Status{Version: "fake", Reachable: true, AuthMode: "oidc"}, nil
}

func (f *Fake) GetSandbox(ctx context.Context, name string) (Sandbox, error) {
	if f.GetSandboxFn != nil {
		return f.GetSandboxFn(ctx, name)
	}
	return Sandbox{Name: name, Phase: "Ready"}, nil
}

func (f *Fake) ListSandboxes(ctx context.Context) ([]Sandbox, error) {
	if f.ListSandboxesFn != nil {
		return f.ListSandboxesFn(ctx)
	}
	return nil, nil
}

// OpenShellWorkspaceExists reports whether a scope exists. Absent a hook, every
// scope is assumed to exist.
func (f *Fake) OpenShellWorkspaceExists(ctx context.Context, name string) (bool, error) {
	if f.WorkspaceExistsFn != nil {
		return f.WorkspaceExistsFn(ctx, name)
	}
	return true, nil
}

// ProviderExists reports whether a provider is defined. Absent a hook, a
// provider is assumed to exist so existing fixtures do not need to declare one.
func (f *Fake) ProviderExists(ctx context.Context, name string) (bool, error) {
	if f.ProviderExistsFn != nil {
		return f.ProviderExistsFn(ctx, name)
	}
	return true, nil
}

// ListProviders returns the attached providers recorded for a sandbox.
func (f *Fake) ListProviders(ctx context.Context, sandbox string) ([]string, error) {
	if f.ListProvidersFn != nil {
		return f.ListProvidersFn(ctx, sandbox)
	}
	out := append([]string(nil), f.Providers[sandbox]...)
	sort.Strings(out)
	return out, nil
}

func (f *Fake) ListServices(ctx context.Context, sandbox string) ([]Service, error) {
	if f.ListServicesFn != nil {
		return f.ListServicesFn(ctx, sandbox)
	}
	return nil, nil
}

func (f *Fake) PolicyStatus(ctx context.Context, sandbox string) (PolicyStatus, error) {
	if f.PolicyStatusFn != nil {
		return f.PolicyStatusFn(ctx, sandbox)
	}
	return PolicyStatus{}, nil
}

// Retarget implements Retargeter.
func (f *Fake) Retarget(endpoint string) error {
	if endpoint == "" {
		return ErrInvalid
	}
	f.Endpoint = endpoint
	f.Retargets = append(f.Retargets, endpoint)
	return nil
}
