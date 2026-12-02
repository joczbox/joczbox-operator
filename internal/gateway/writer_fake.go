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
	"sync"
)

// FakeWriter is an in-memory Writer for tests. Hooks override behaviour; every
// call is recorded so a test can assert the exact write set.
type FakeWriter struct {
	mu sync.Mutex

	Created   []CreateCall
	Deleted   []string
	Stopped   []string
	Started   []string
	Exposed   []ExposeCall
	Unposed   []string
	Execs     []ExecCall
	Uploads   []UploadCall
	Downloads []DownloadCall
	Attached  []AttachCall
	// AttachedProviders is the current attachment set per sandbox.
	AttachedProviders map[string][]string

	CreateFn    func(ctx context.Context, name string, spec CreateSpec) (Sandbox, error)
	DeleteFn    func(ctx context.Context, name string) error
	StopFn      func(ctx context.Context, name string) error
	StartFn     func(ctx context.Context, name string) error
	ExposeFn    func(ctx context.Context, sandbox, service string, port uint32) (Service, error)
	UnexposeFn  func(ctx context.Context, sandbox, service string) error
	ExecFn      func(ctx context.Context, sandbox string, command []string) (string, error)
	UploadFn    func(ctx context.Context, sandbox, localPath, remotePath string) error
	DownloadFn  func(ctx context.Context, sandbox, remotePath, localPath string) error
	AttachFn    func(ctx context.Context, sandbox, provider string) error
	ProvidersFn func(ctx context.Context, sandbox string) ([]string, error)

	// Endpoint/Retargets record re-discovery.
	Endpoint  string
	Retargets []string
}

// UploadCall records one file upload.
type UploadCall struct {
	Sandbox    string
	LocalPath  string
	RemotePath string
}

// DownloadCall records one file download.
type DownloadCall struct {
	Sandbox    string
	RemotePath string
	LocalPath  string
}

// CreateCall records one create.
type CreateCall struct {
	Name string
	Spec CreateSpec
}

// ExposeCall records one expose.
type ExposeCall struct {
	Sandbox           string
	Service           string
	Port              uint32
	AuthorizationMode string
}

// ExecCall records one exec.
type ExecCall struct {
	Sandbox string
	Command []string
}

// AttachCall records one provider attachment.
type AttachCall struct {
	Sandbox  string
	Provider string
}

func (f *FakeWriter) CreateSandbox(ctx context.Context, name string, spec CreateSpec) (Sandbox, error) {
	f.mu.Lock()
	f.Created = append(f.Created, CreateCall{Name: name, Spec: spec})
	f.mu.Unlock()
	if f.CreateFn != nil {
		return f.CreateFn(ctx, name, spec)
	}
	return Sandbox{Name: name, Phase: "Provisioning"}, nil
}

func (f *FakeWriter) DeleteSandbox(ctx context.Context, name string) error {
	f.mu.Lock()
	f.Deleted = append(f.Deleted, name)
	f.mu.Unlock()
	if f.DeleteFn != nil {
		return f.DeleteFn(ctx, name)
	}
	return nil
}

func (f *FakeWriter) StopSandbox(ctx context.Context, name string) error {
	f.mu.Lock()
	f.Stopped = append(f.Stopped, name)
	f.mu.Unlock()
	if f.StopFn != nil {
		return f.StopFn(ctx, name)
	}
	return nil
}

func (f *FakeWriter) StartSandbox(ctx context.Context, name string) error {
	f.mu.Lock()
	f.Started = append(f.Started, name)
	f.mu.Unlock()
	if f.StartFn != nil {
		return f.StartFn(ctx, name)
	}
	return nil
}

func (f *FakeWriter) Expose(ctx context.Context, sandbox, service string, targetPort uint32) (Service, error) {
	return f.ExposeWithOptions(ctx, sandbox, service, targetPort, ExposeOptions{})
}

func (f *FakeWriter) ExposeWithOptions(ctx context.Context, sandbox, service string, targetPort uint32, opts ExposeOptions) (Service, error) {
	f.mu.Lock()
	f.Exposed = append(f.Exposed, ExposeCall{Sandbox: sandbox, Service: service, Port: targetPort, AuthorizationMode: opts.AuthorizationMode})
	f.mu.Unlock()
	if f.ExposeFn != nil {
		return f.ExposeFn(ctx, sandbox, service, targetPort)
	}
	return Service{Name: service, TargetPort: targetPort}, nil
}

func (f *FakeWriter) Unexpose(ctx context.Context, sandbox, service string) error {
	f.mu.Lock()
	f.Unposed = append(f.Unposed, sandbox+"/"+service)
	f.mu.Unlock()
	if f.UnexposeFn != nil {
		return f.UnexposeFn(ctx, sandbox, service)
	}
	return nil
}

// Upload records one file upload.
func (f *FakeWriter) Upload(ctx context.Context, sandbox, localPath, remotePath string) error {
	f.mu.Lock()
	f.Uploads = append(f.Uploads, UploadCall{Sandbox: sandbox, LocalPath: localPath, RemotePath: remotePath})
	fn := f.UploadFn
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, sandbox, localPath, remotePath)
	}
	return nil
}

// Download records one file download.
func (f *FakeWriter) Download(ctx context.Context, sandbox, remotePath, localPath string) error {
	f.mu.Lock()
	f.Downloads = append(f.Downloads, DownloadCall{Sandbox: sandbox, RemotePath: remotePath, LocalPath: localPath})
	fn := f.DownloadFn
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, sandbox, remotePath, localPath)
	}
	return nil
}

func (f *FakeWriter) Exec(ctx context.Context, sandbox string, command []string) (string, error) {
	f.mu.Lock()
	f.Execs = append(f.Execs, ExecCall{Sandbox: sandbox, Command: command})
	f.mu.Unlock()
	if f.ExecFn != nil {
		return f.ExecFn(ctx, sandbox, command)
	}
	return "", nil
}

func (f *FakeWriter) AttachProvider(ctx context.Context, sandbox, provider string) error {
	f.mu.Lock()
	f.Attached = append(f.Attached, AttachCall{Sandbox: sandbox, Provider: provider})
	if f.AttachedProviders == nil {
		f.AttachedProviders = map[string][]string{}
	}
	attached := f.AttachedProviders[sandbox]
	if !containsString(attached, provider) {
		f.AttachedProviders[sandbox] = append(attached, provider)
	}
	f.mu.Unlock()
	if f.AttachFn != nil {
		return f.AttachFn(ctx, sandbox, provider)
	}
	return nil
}

func (f *FakeWriter) Providers(ctx context.Context, sandbox string) ([]string, error) {
	if f.ProvidersFn != nil {
		return f.ProvidersFn(ctx, sandbox)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.AttachedProviders[sandbox]...), nil
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

// Retarget implements Retargeter so re-discovery is observable.
func (f *FakeWriter) Retarget(endpoint string) error {
	if endpoint == "" {
		return ErrInvalid
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Endpoint = endpoint
	f.Retargets = append(f.Retargets, endpoint)
	return nil
}

// Snapshot returns copies of the recorded calls.
func (f *FakeWriter) Snapshot() (created []CreateCall, deleted []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]CreateCall(nil), f.Created...), append([]string(nil), f.Deleted...)
}
