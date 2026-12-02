package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// ErrNoResult means the supervisor has not written a result yet. It is not a
// failure: the controller keeps waiting until the deadline expires.
var ErrNoResult = errors.New("task: no result yet")

// ErrInvalidResult means a result document was read but cannot be trusted: bad
// JSON, an unknown schema version, or a field outside the contract. Unlike a
// missing result, it never becomes readable, so the controller fails the
// attempt instead of waiting for the deadline (FR-017).
var ErrInvalidResult = errors.New("task: unreadable result")

// commitRE matches a full SHA-1 commit id.
var commitRE = regexp.MustCompile(`^[a-f0-9]{40}$`)

// FailureKind is the supervisor's structured verdict. It replaces parsing the
// agent's output for a classification the operator must trust.
type FailureKind string

const (
	FailureNone             FailureKind = "none"
	FailureModelUnavailable FailureKind = "model-unavailable"
	FailureAgent            FailureKind = "agent"
	// FailureMissingChange means the supervisor could not find
	// openspec/changes/<change> and refused to run the agent.
	FailureMissingChange FailureKind = "missing-change"
)

// Result is the joczbox.task-result/v1 document the supervisor writes after
// every attempt.
type Result struct {
	Schema      string      `json:"schema"`
	Attempt     int32       `json:"attempt"`
	ExitCode    int32       `json:"exitCode"`
	TimedOut    bool        `json:"timedOut"`
	FailureKind FailureKind `json:"failureKind"`
	Commit      string      `json:"commit,omitempty"`
	OutputTail  string      `json:"outputTail,omitempty"`
	FinishedAt  time.Time   `json:"finishedAt"`
}

// Validate enforces the schema bounds in contracts/task-result.schema.json.
func (r Result) Validate() error {
	if r.Schema != SchemaResult {
		return fmt.Errorf("unsupported result schema %q", r.Schema)
	}
	if r.Attempt < 1 || r.Attempt > MaxAttempt {
		return fmt.Errorf("result attempt %d is outside 1..%d", r.Attempt, MaxAttempt)
	}
	if r.ExitCode < 0 || r.ExitCode > 255 {
		return fmt.Errorf("result exitCode %d is outside 0..255", r.ExitCode)
	}
	switch r.FailureKind {
	case FailureNone, FailureModelUnavailable, FailureAgent, FailureMissingChange:
	default:
		return fmt.Errorf("result failureKind %q is not a known kind", r.FailureKind)
	}
	if r.Commit != "" && !commitRE.MatchString(r.Commit) {
		return fmt.Errorf("result commit %q is not a full commit id", r.Commit)
	}
	if len(r.OutputTail) > MaxTailBytes {
		return fmt.Errorf("result outputTail is %d bytes; the cap is %d", len(r.OutputTail), MaxTailBytes)
	}
	if r.FinishedAt.IsZero() {
		return fmt.Errorf("result finishedAt is missing")
	}
	return nil
}

// ParseResult decodes and validates a result document.
func ParseResult(data []byte) (Result, error) {
	var r Result
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&r); err != nil {
		return Result{}, fmt.Errorf("parse result: %w", err)
	}
	if err := r.Validate(); err != nil {
		return Result{}, err
	}
	return r, nil
}

// Message bounds a status message: one line, at most 512 bytes.
func Message(text string) string {
	text = strings.TrimSpace(strings.NewReplacer("\r", " ", "\n", " ", "\t", " ").Replace(text))
	const maxMessage = 512
	if len(text) > maxMessage {
		cut := maxMessage
		for cut > 0 && !utf8Start(text[cut]) {
			cut--
		}
		text = text[:cut]
	}
	return text
}

// TruncateTail caps an excerpt at MaxTailBytes without splitting a rune.
func TruncateTail(text string) string {
	if len(text) <= MaxTailBytes {
		return text
	}
	cut := MaxTailBytes
	for cut > 0 && !utf8Start(text[cut]) {
		cut--
	}
	return text[:cut]
}

// utf8Start reports whether b begins a UTF-8 sequence.
func utf8Start(b byte) bool { return b&0xC0 != 0x80 }
