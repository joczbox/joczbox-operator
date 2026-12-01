// Package task defines the contract between the operator and a sandbox
// supervisor for mode: task workspaces.
//
// The operator never execs into a sandbox. It writes a versioned payload into
// the sandbox, the supervisor runs the agent, and the supervisor writes a
// versioned result the operator reads back. Both documents are versioned so the
// two repositories can evolve without silent drift.
package task

import "context"

const (
	// SchemaPayload and SchemaResult version the exchanged documents. A new
	// version is added alongside the old one, never in place of it.
	SchemaPayload = "joczbox.task/v1"
	SchemaResult  = "joczbox.task-result/v1"

	// Dir is the exchange directory inside the sandbox.
	Dir = "/sandbox/task"

	// PathAttempt, PathPayload and PathResult are the files the two sides
	// exchange. The attempt token is written before the payload so the
	// supervisor never sees a new payload without its token.
	PathAttempt = Dir + "/attempt"
	PathPayload = Dir + "/payload.json"
	PathResult  = Dir + "/result.json"

	// DefaultTimeoutSeconds bounds a run when the task does not set one.
	DefaultTimeoutSeconds int32 = 1800
	// MinTimeoutSeconds and MaxTimeoutSeconds bound the declared budget.
	MinTimeoutSeconds int32 = 60
	MaxTimeoutSeconds int32 = 7200

	// MaxAttempt is the initial run plus three retries.
	MaxAttempt int32 = 4

	// MaxTailBytes caps the output excerpt carried in status.
	MaxTailBytes = 1024
)

// FileTransfer is the subset of the gateway write adapter the contract needs.
// gateway.Writer satisfies it; tests can substitute a fake.
type FileTransfer interface {
	Upload(ctx context.Context, sandbox, localPath, remotePath string) error
	Download(ctx context.Context, sandbox, remotePath, localPath string) error
}

// Runner launches a payload in a sandbox and collects its result. The supervisor
// does the running; this seam exists so controller tests observe both
// directions without a cluster.
type Runner interface {
	// Launch writes the attempt token and the payload into the sandbox.
	Launch(ctx context.Context, sandbox string, payload Payload) error
	// Collect reads the current result. It returns ErrNoResult when the
	// supervisor has not written one yet.
	Collect(ctx context.Context, sandbox string) (Result, error)
}
