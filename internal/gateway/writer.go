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

import "context"

// RestartPolicy mirrors the gateway's restart policy for a sandbox.
type RestartPolicy string

const (
	RestartNever     RestartPolicy = "Never"
	RestartOnFailure RestartPolicy = "OnFailure"
	RestartAlways    RestartPolicy = "Always"
)

// CreateSpec is everything the operator needs to create a sandbox. It never
// carries a Secret reference: the caller reads values and passes them as
// environment entries.
type CreateSpec struct {
	Image         string
	Command       []string
	RestartPolicy RestartPolicy
	Environment   map[string]string
	Labels        map[string]string
	// Policy is the structured policy document from the profile.
	Policy *Policy
	// Providers are the credential providers attached at creation. A provider
	// contributes placeholder environment variables and egress policy, so the
	// sandbox never holds the real credential.
	Providers []string
	// DriverConfig is the caller driver_config envelope attached to the
	// create request. Nil means no caller driver configuration. The gateway
	// requires driver config to be enabled cluster-wide and the attachment
	// to pass caller resource admission before the sandbox is created.
	DriverConfig map[string]any
}

// Writer is the operator's only path to gateway mutations. It is separate from
// the read-only Gateway interface and is constructed only when writes are
// enabled, so "read-only" stays structural rather than conditional.
// ExposeOptions carries the per-service exposure settings. Empty
// AuthorizationMode means strip, the gateway default.
type ExposeOptions struct {
	AuthorizationMode string
}

type Writer interface {
	CreateSandbox(ctx context.Context, name string, spec CreateSpec) (Sandbox, error)
	DeleteSandbox(ctx context.Context, name string) error
	StopSandbox(ctx context.Context, name string) error
	StartSandbox(ctx context.Context, name string) error
	Expose(ctx context.Context, sandbox, service string, targetPort uint32) (Service, error)
	ExposeWithOptions(ctx context.Context, sandbox, service string, targetPort uint32, opts ExposeOptions) (Service, error)
	Unexpose(ctx context.Context, sandbox, service string) error
	Exec(ctx context.Context, sandbox string, command []string) (string, error)
	// Upload copies a local file into a sandbox. The task contract uses it to
	// deliver a payload; the operator never execs into a sandbox for files.
	Upload(ctx context.Context, sandbox, localPath, remotePath string) error
	// Download copies a file out of a sandbox.
	Download(ctx context.Context, sandbox, remotePath, localPath string) error
	// AttachProvider attaches a configured provider to an existing sandbox.
	// Attaching an already-attached provider is a no-op.
	AttachProvider(ctx context.Context, sandbox, provider string) error
	// Providers lists the providers currently attached to a sandbox.
	Providers(ctx context.Context, sandbox string) ([]string, error)
}
