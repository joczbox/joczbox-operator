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
)

// Runner creates and observes publish Jobs. It is an interface so the
// controller can be tested without a cluster and so a future stage can replace
// the Job with a sandboxed publisher without changing the orchestration.
type Runner interface {
	// Create creates the Job and returns its name.
	Create(ctx context.Context, spec JobSpec) (string, error)
	// Status returns the observed phase of the Job.
	Status(ctx context.Context, name string) (Phase, error)
	// Result reads and validates the Job result; a missing or malformed result
	// is an error, never a success.
	Result(ctx context.Context, name string) (Result, error)
	// Delete removes the Job (best effort, tolerating absence).
	Delete(ctx context.Context, name string) error
}
