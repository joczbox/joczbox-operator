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

// Package gateway is the operator's only path to the OpenShell gateway. In S0
// it exposes reads only; write methods arrive with later increments behind a
// separate interface, so the read-only guarantee is structural.
package gateway

import "context"

// DefaultWorkspace is the OpenShell workspace scope used when an installation
// does not declare one. Scope names are permanent: the gateway has no rename.
const DefaultWorkspace = "default"

// Sentinel errors mapped by the controller onto conditions.
type Error string

func (e Error) Error() string { return string(e) }

const (
	ErrNotFound        Error = "gateway: not found"
	ErrUnauthenticated Error = "gateway: unauthenticated"
	ErrUnavailable     Error = "gateway: unavailable"
	ErrInvalid         Error = "gateway: invalid request"
	ErrAlreadyExists   Error = "gateway: already exists"
	ErrUnknown         Error = "gateway: unknown error"
)

// Status is gateway health and identity.
type Status struct {
	Version   string
	Reachable bool
	AuthMode  string
}

// Condition mirrors a gateway-reported condition.
type Condition struct {
	Type    string
	Status  string
	Reason  string
	Message string
}

// Sandbox is the observed sandbox state.
type Sandbox struct {
	ID            string
	Name          string
	Phase         string
	Conditions    []Condition
	PolicyVersion uint32
	Labels        map[string]string
	// MainProcessStartedAtMs is the gateway-reported start time of the
	// sandbox's main process. It changes when the runtime restarts: a
	// container restart, a stop/start, or a pod recreation. Process-delivered
	// state (the provider environment) does not survive that, so this is the
	// delivery key's runtime component. Zero when the gateway does not report
	// it, which keeps the key stable for older gateways.
	MainProcessStartedAtMs int64
	// HostKeyFingerprint is the sandbox's stable SSH host identity in OpenSSH
	// SHA256:<base64> form. It is empty only for legacy runtimes. It is public
	// data (a fingerprint, not a key) and is safe to report in status.
	HostKeyFingerprint string
}

// Service is one exposed service endpoint.
type Service struct {
	Name              string
	TargetPort        uint32
	URL               string
	AuthorizationMode string
}

// PolicyStatus is the loaded policy revision.
type PolicyStatus struct {
	Version uint32
	Hash    string
	Loaded  bool
}

// Retargeter is implemented by adapters whose endpoint changes when the platform
// reprovisions the gateway. It is deliberately separate from Gateway so the
// read-only surface stays minimal and a retarget never looks like a write.
type Retargeter interface {
	Retarget(endpoint string) error
}

// Gateway is the read-only surface used by S0. It intentionally has no
// create/update/delete methods.
type Gateway interface {
	Status(ctx context.Context) (Status, error)
	GetSandbox(ctx context.Context, name string) (Sandbox, error)
	ListSandboxes(ctx context.Context) ([]Sandbox, error)
	// OpenShellWorkspaceExists reports whether a workspace scope exists. A
	// missing scope is an installation problem the operator reports, never
	// creates (that needs the admin role).
	OpenShellWorkspaceExists(ctx context.Context, name string) (bool, error)
	// ProviderExists reports whether a provider is defined in the workspace
	// scope. The operator attaches by name, so a missing definition is an
	// installation gap it can only report, not fix (creating one needs admin).
	ProviderExists(ctx context.Context, name string) (bool, error)
	// ListProviders lists the providers attached to a sandbox, sorted by name.
	ListProviders(ctx context.Context, sandbox string) ([]string, error)
	// ListServices lists exposed services for a sandbox.
	ListServices(ctx context.Context, sandbox string) ([]Service, error)
	PolicyStatus(ctx context.Context, sandbox string) (PolicyStatus, error)
}
