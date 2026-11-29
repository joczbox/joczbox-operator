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

// Package publish models the deterministic host-side publication step: one
// validated branch of one repository becomes a pull request. The Job carries
// the only write credential and never runs inside the workspace.
package publish

import (
	"errors"
	"time"
)

// ErrNotFound means the Job no longer exists.
var ErrNotFound = errors.New("job not found")

// Phase is the lifecycle of one publish Job as the operator observes it.
type Phase string

const (
	PhasePending   Phase = "Pending"
	PhaseRunning   Phase = "Running"
	PhaseSucceeded Phase = "Succeeded"
	PhaseRefused   Phase = "Refused"
	PhaseFailed    Phase = "Failed"
)

// JobSpec is everything the publish Job needs. It carries the name of the
// Secret holding the push credential, never the credential itself.
type JobSpec struct {
	// Name is the Job name the operator assigns.
	Name string
	// Repo and Branch are the validated target; Base is the repository default
	// observed at seed time.
	Repo   string
	Branch string
	Base   string
	// Org, Owner, Sandbox and Workspace identify the source and the forge
	// namespace the push targets.
	Org       string
	Owner     string
	Sandbox   string
	Workspace string
	// Image is the publish toolchain image (pinned by digest in the overlay).
	Image string
	// ServiceAccount runs the Job; it may read PushSecret and the OIDC Secret.
	ServiceAccount string
	// PushSecret is the Secret holding the write credential (key FORGEJO_TOKEN).
	// It is empty when PushSandbox is set: the sandbox holds the provider
	// placeholder and the Job only prepares the bundle.
	PushSecret string
	// PushSandbox names the short-lived provider sandbox. When set, the Job
	// validates the branch, uploads a bundle and stops; the operator executes
	// the push inside the sandbox.
	PushSandbox string
	// OIDCSecret holds the operator client credentials the Job uses to mint a
	// gateway CLI token for `openshell sandbox download`.
	OIDCSecret string
	// GatewayName and GatewayEndpoint identify the gateway the Job calls.
	GatewayName     string
	GatewayEndpoint string
	// ForgeURL is the clone base, e.g. https://forgejo.example.com/forgejo.
	ForgeURL string
	// ForgeAPIURL is the REST base, e.g. https://forgejo.example.com/api/v1.
	ForgeAPIURL string
	// ResultPath is where the Job writes the result JSON.
	ResultPath string
	// ActiveDeadlineSeconds bounds a publish; the default is 600.
	ActiveDeadlineSeconds int64
	// TTLSecondsAfterFinished lets a completed Job be garbage-collected.
	TTLSecondsAfterFinished int32
	// BackoffLimit is how often a failed Job retries; publish uses 0.
	BackoffLimit int32
	// RequestHash labels the Job for a specific annotation value.
	RequestHash string
}

// Result is the Job's self-describing outcome (schema joczbox.publish/v1).
type Result struct {
	Schema       string    `json:"schema"`
	Repo         string    `json:"repo"`
	Branch       string    `json:"branch"`
	Base         string    `json:"base"`
	Outcome      string    `json:"outcome"`
	Reason       string    `json:"reason"`
	PRURL        string    `json:"prURL,omitempty"`
	Commit       string    `json:"commit,omitempty"`
	FilesChanged int       `json:"filesChanged,omitempty"`
	Message      string    `json:"message,omitempty"`
	FinishedAt   time.Time `json:"finishedAt"`
}

const (
	// Schema is the result schema identifier.
	Schema = "joczbox.publish/v1"
	// OutcomeSucceeded, OutcomeRefused, OutcomeFailed and OutcomePrepared are
	// the result classes. Prepared means the gate Job uploaded a validated
	// bundle to the provider sandbox; the operator still has to push.
	OutcomeSucceeded = "succeeded"
	OutcomeRefused   = "refused"
	OutcomeFailed    = "failed"
	OutcomePrepared  = "prepared"
)

// Reason values mirror the contract's enum.
const (
	ReasonNone              = "none"
	ReasonDefaultBranch     = "default-branch"
	ReasonNotAhead          = "not-ahead"
	ReasonSecretDetected    = "secret-detected"
	ReasonSecretInHistory   = "secret-in-history"
	ReasonPreCommitFailed   = "pre-commit-failed"
	ReasonPathDenied        = "path-denied"
	ReasonDownloadFailed    = "download-failed"
	ReasonSanitiseFailed    = "sanitise-failed"
	ReasonPushRejected      = "push-rejected"
	ReasonPRCreateFailed    = "pr-create-failed"
	ReasonCredentialExpired = "credential-expired"
	// ReasonPrepared is the gate Job's "bundle uploaded" outcome.
	ReasonPrepared = "prepared"
)

// Completed reports whether the result is a success the operator may trust:
// outcome succeeded, reason none and a non-empty PR URL.
func (r Result) Completed() bool {
	return r.Outcome == OutcomeSucceeded && r.Reason == ReasonNone && r.PRURL != ""
}

// Prepared reports whether a gate Job uploaded a validated bundle to the
// provider sandbox and the operator must execute the push.
func (r Result) Prepared() bool {
	return r.Outcome == OutcomePrepared && r.Reason == ReasonPrepared
}
