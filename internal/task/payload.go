package task

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// changeRE bounds an OpenSpec change name. It is the same shape the CRD
// enforces on TaskSpec.Change (see data-model.md).
var changeRE = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// hashRE matches the payload content hash.
var hashRE = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)

// Payload is the joczbox.task/v1 document the operator writes into the sandbox.
type Payload struct {
	Schema         string `json:"schema"`
	Repo           string `json:"repo"`
	Change         string `json:"change"`
	Branch         string `json:"branch"`
	Attempt        int32  `json:"attempt"`
	TimeoutSeconds int32  `json:"timeoutSeconds"`
	PayloadHash    string `json:"payloadHash"`
}

// BranchFor derives the task branch from a change name. It is the single source
// of the branch; nothing else may set it.
func BranchFor(change string) string { return "opsx/" + change }

// BuildPayload validates the inputs, derives the branch and returns the
// canonical document with its content hash set.
func BuildPayload(repo, change string, attempt, timeoutSeconds int32) (Payload, error) {
	p := Payload{
		Schema:         SchemaPayload,
		Repo:           strings.TrimSpace(repo),
		Change:         strings.TrimSpace(change),
		Attempt:        attempt,
		TimeoutSeconds: timeoutSeconds,
	}
	if p.TimeoutSeconds == 0 {
		p.TimeoutSeconds = DefaultTimeoutSeconds
	}
	p.Branch = BranchFor(p.Change)
	if err := p.Validate(); err != nil {
		return Payload{}, err
	}
	hash, err := p.computeHash()
	if err != nil {
		return Payload{}, err
	}
	p.PayloadHash = hash
	return p, nil
}

// Timeout is the effective run budget.
func (p Payload) Timeout() time.Duration {
	seconds := p.TimeoutSeconds
	if seconds <= 0 {
		seconds = DefaultTimeoutSeconds
	}
	return time.Duration(seconds) * time.Second
}

// Validate enforces the schema bounds in contracts/task-payload.schema.json.
func (p Payload) Validate() error {
	if p.Schema != SchemaPayload {
		return fmt.Errorf("unsupported payload schema %q", p.Schema)
	}
	if p.Repo == "" || len(p.Repo) > 63 {
		return fmt.Errorf("payload repo must be 1-63 characters")
	}
	if !changeRE.MatchString(p.Change) || len(p.Change) > 63 {
		return fmt.Errorf("payload change %q is not a kebab-case change name", p.Change)
	}
	if p.Branch != BranchFor(p.Change) {
		return fmt.Errorf("payload branch %q does not match change %q", p.Branch, p.Change)
	}
	if p.Attempt < 1 || p.Attempt > MaxAttempt {
		return fmt.Errorf("payload attempt %d is outside 1..%d", p.Attempt, MaxAttempt)
	}
	if p.TimeoutSeconds < MinTimeoutSeconds || p.TimeoutSeconds > MaxTimeoutSeconds {
		return fmt.Errorf("payload timeoutSeconds %d is outside %d..%d",
			p.TimeoutSeconds, MinTimeoutSeconds, MaxTimeoutSeconds)
	}
	if p.PayloadHash != "" && !hashRE.MatchString(p.PayloadHash) {
		return fmt.Errorf("payload hash %q is not sha256:<hex>", p.PayloadHash)
	}
	return nil
}

// computeHash hashes the canonical document with the hash field empty.
func (p Payload) computeHash() (string, error) {
	canonical := p
	canonical.PayloadHash = ""
	body, err := json.Marshal(canonical)
	if err != nil {
		return "", fmt.Errorf("encode payload: %w", err)
	}
	sum := sha256.Sum256(body)
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

// Encode returns the canonical payload bytes, hash included.
func (p Payload) Encode() ([]byte, error) {
	if err := p.Validate(); err != nil {
		return nil, err
	}
	want, err := p.computeHash()
	if err != nil {
		return nil, err
	}
	if p.PayloadHash != want {
		return nil, fmt.Errorf("payload hash %q does not match its content", p.PayloadHash)
	}
	body, err := json.Marshal(p)
	if err != nil {
		return nil, fmt.Errorf("encode payload: %w", err)
	}
	return body, nil
}

// ParsePayload decodes and validates a payload, rejecting unknown fields and a
// content hash that does not match the document.
func ParsePayload(data []byte) (Payload, error) {
	var p Payload
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&p); err != nil {
		return Payload{}, fmt.Errorf("parse payload: %w", err)
	}
	if err := p.Validate(); err != nil {
		return Payload{}, err
	}
	want, err := p.computeHash()
	if err != nil {
		return Payload{}, err
	}
	if p.PayloadHash != want {
		return Payload{}, fmt.Errorf("payload hash %q does not match its content", p.PayloadHash)
	}
	return p, nil
}
