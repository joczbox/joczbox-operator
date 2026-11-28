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

package publish

import (
	"context"
	"sync"
)

// FakeRunner is an in-memory Runner for tests. Hooks override behaviour; every
// call is recorded so a test can assert the exact write set.
type FakeRunner struct {
	mu sync.Mutex

	Created []JobSpec
	Deleted []string

	Phase   Phase
	ResultV Result
	ResultE error

	CreateFn func(ctx context.Context, spec JobSpec) (string, error)
	StatusFn func(ctx context.Context, name string) (Phase, error)
	ResultFn func(ctx context.Context, name string) (Result, error)
	DeleteFn func(ctx context.Context, name string) error
}

// Create records the spec and returns its name.
func (f *FakeRunner) Create(ctx context.Context, spec JobSpec) (string, error) {
	f.mu.Lock()
	f.Created = append(f.Created, spec)
	f.mu.Unlock()
	if f.CreateFn != nil {
		return f.CreateFn(ctx, spec)
	}
	return spec.Name, nil
}

// Status returns the configured phase.
func (f *FakeRunner) Status(ctx context.Context, name string) (Phase, error) {
	if f.StatusFn != nil {
		return f.StatusFn(ctx, name)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.Phase, nil
}

// Result returns the configured result.
func (f *FakeRunner) Result(ctx context.Context, name string) (Result, error) {
	if f.ResultFn != nil {
		return f.ResultFn(ctx, name)
	}
	return f.ResultV, f.ResultE
}

// Delete records the name.
func (f *FakeRunner) Delete(ctx context.Context, name string) error {
	f.mu.Lock()
	f.Deleted = append(f.Deleted, name)
	f.mu.Unlock()
	if f.DeleteFn != nil {
		return f.DeleteFn(ctx, name)
	}
	return nil
}
