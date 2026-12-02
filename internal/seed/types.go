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

// Package seed models the deterministic seed step: materialise the declared
// repositories, layout and context into a workspace before an agent works in
// it.
package seed

import (
	"context"
	"errors"
)

// ErrNotFound means the Job no longer exists.
var ErrNotFound = errors.New("job not found")

// Phase is the lifecycle of a seed Job as the operator observes it.
type Phase string

const (
	PhasePending   Phase = "Pending"
	PhaseRunning   Phase = "Running"
	PhaseSucceeded Phase = "Succeeded"
	PhaseFailed    Phase = "Failed"
)

// RepoSpec is one repository the Job materialises.
type RepoSpec struct {
	Name     string `json:"name"`
	Revision string `json:"revision,omitempty"`
	URL      string `json:"url"`
	Dest     string `json:"dest"`
}

// JobSpec is everything the seed Job needs. It carries the name of the Secret
// it reads for the gateway token, never the credential itself.
type JobSpec struct {
	Name           string
	Org            string
	Sandbox        string
	Workspace      string
	Repos          []RepoSpec
	Image          string
	ServiceAccount string
	OIDCSecret     string
	// ReadSecret holds a read-only Forgejo token (key FORGEJO_TOKEN) for
	// cloning a private repository. It is optional: public repos clone without
	// it, and a missing Secret leaves the variable unset.
	ReadSecret      string
	GatewayName     string
	GatewayEndpoint string
	// OpenShellWorkspace is the gateway scope the Job's CLI calls target.
	// Empty means the gateway default.
	OpenShellWorkspace      string
	ResultPath              string
	LayoutHash              string
	ActiveDeadlineSeconds   int64
	TTLSecondsAfterFinished int32
	BackoffLimit            int32
}

// RepoResult is the observed outcome for one repository.
type RepoResult struct {
	Name          string `json:"name"`
	Revision      string `json:"revision,omitempty"`
	DefaultBranch string `json:"defaultBranch,omitempty"`
	Result        string `json:"result"`
	Message       string `json:"message,omitempty"`
}

// Result is the Job's self-describing outcome (schema joczbox.seed/v1).
type Result struct {
	Schema     string       `json:"schema"`
	LayoutHash string       `json:"layoutHash,omitempty"`
	Repos      []RepoResult `json:"repos"`
}

const (
	// Schema is the result schema identifier.
	Schema = "joczbox.seed/v1"
	// RepoSeeded, RepoSkipped and RepoFailed are the per-repository outcomes.
	RepoSeeded  = "Seeded"
	RepoSkipped = "Skipped"
	RepoFailed  = "Failed"
)

// Complete reports whether at least one repository seeded and none failed.
func (r Result) Complete() bool {
	if len(r.Repos) == 0 {
		return false
	}
	for _, repo := range r.Repos {
		if repo.Result == RepoFailed {
			return false
		}
	}
	return true
}

// Runner creates and observes seed Jobs.
type Runner interface {
	Create(ctx context.Context, spec JobSpec) (string, error)
	Status(ctx context.Context, name string) (Phase, error)
	Result(ctx context.Context, name string) (Result, error)
	Delete(ctx context.Context, name string) error
}
