package task

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPayloadGolden(t *testing.T) {
	golden, err := os.ReadFile(filepath.Join("testdata", "task-payload.golden.json"))
	if err != nil {
		t.Fatalf("read golden: %v", err)
	}
	payload, err := BuildPayload("scratch-repo", "add-secondary-colours", 1, 1800)
	if err != nil {
		t.Fatalf("build payload: %v", err)
	}
	body, err := payload.Encode()
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	if got, want := string(body), strings.TrimSpace(string(golden)); got != want {
		t.Fatalf("payload drifted from the golden fixture\n got: %s\nwant: %s", got, want)
	}
}

func TestPayloadIsDeterministic(t *testing.T) {
	first, err := BuildPayload("repo", "change-1", 2, 0)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	second, err := BuildPayload(" repo ", "change-1", 2, 0)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if first.PayloadHash != second.PayloadHash {
		t.Fatalf("hash is not stable: %q vs %q", first.PayloadHash, second.PayloadHash)
	}
	if first.TimeoutSeconds != DefaultTimeoutSeconds {
		t.Fatalf("default timeout = %d, want %d", first.TimeoutSeconds, DefaultTimeoutSeconds)
	}
}

func TestBuildPayloadRejectsInvalidInput(t *testing.T) {
	cases := []struct {
		name    string
		repo    string
		change  string
		attempt int32
		timeout int32
	}{
		{name: "empty repo", repo: "", change: "ok-name", attempt: 1, timeout: 1800},
		{name: "change not kebab", repo: "r", change: "Bad_Name", attempt: 1, timeout: 1800},
		{name: "change empty", repo: "r", change: "", attempt: 1, timeout: 1800},
		{name: "attempt zero", repo: "r", change: "ok", attempt: 0, timeout: 1800},
		{name: "attempt too high", repo: "r", change: "ok", attempt: 5, timeout: 1800},
		{name: "timeout too small", repo: "r", change: "ok", attempt: 1, timeout: 59},
		{name: "timeout too large", repo: "r", change: "ok", attempt: 1, timeout: 7201},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := BuildPayload(tc.repo, tc.change, tc.attempt, tc.timeout); err == nil {
				t.Fatalf("expected an error for %+v", tc)
			}
		})
	}
}

func TestParsePayloadRoundTrip(t *testing.T) {
	built, err := BuildPayload("repo", "change-1", 3, 600)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	body, err := built.Encode()
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	parsed, err := ParsePayload(body)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if parsed != built {
		t.Fatalf("round trip changed the payload: %+v vs %+v", parsed, built)
	}
}

func TestParsePayloadRejectsTampering(t *testing.T) {
	body := []byte(`{"schema":"joczbox.task/v1","repo":"repo","change":"change-1","branch":"opsx/change-1","attempt":1,"timeoutSeconds":1800,"payloadHash":"sha256:0000000000000000000000000000000000000000000000000000000000000000"}`)
	if _, err := ParsePayload(body); err == nil {
		t.Fatal("expected a hash mismatch")
	}
}

func TestParsePayloadRejectsUnknownFields(t *testing.T) {
	body := []byte(`{"schema":"joczbox.task/v1","repo":"repo","change":"change-1","branch":"opsx/change-1","attempt":1,"timeoutSeconds":1800,"payloadHash":"sha256:1e9a1a974e44e2079e62b0e04a405f7e19095b05f92930fb9b0c1dd397ac8767","extra":true}`)
	if _, err := ParsePayload(body); err == nil {
		t.Fatal("expected unknown fields to be rejected")
	}
}

func TestParsePayloadRejectsWrongBranch(t *testing.T) {
	payload, err := BuildPayload("repo", "change-1", 1, 0)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	payload.Branch = "opsx/other"
	if _, err := payload.Encode(); err == nil {
		t.Fatal("expected a branch mismatch")
	}
}
