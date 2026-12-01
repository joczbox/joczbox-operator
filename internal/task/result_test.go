package task

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResultGolden(t *testing.T) {
	golden, err := os.ReadFile(filepath.Join("testdata", "task-result.golden.json"))
	if err != nil {
		t.Fatalf("read golden: %v", err)
	}
	result, err := ParseResult(golden)
	if err != nil {
		t.Fatalf("parse golden: %v", err)
	}
	if result.Attempt != 1 || result.ExitCode != 0 || result.TimedOut || result.FailureKind != FailureNone {
		t.Fatalf("unexpected golden result: %+v", result)
	}
	if len(result.Commit) != 40 {
		t.Fatalf("commit = %q, want a full id", result.Commit)
	}
}

func TestParseResultRejectsInvalidDocuments(t *testing.T) {
	valid := `{"schema":"joczbox.task-result/v1","attempt":1,"exitCode":0,"timedOut":false,"failureKind":"none","commit":"","outputTail":"","finishedAt":"2026-12-01T00:00:00Z"}`
	cases := []struct {
		name string
		body string
	}{
		{"unknown schema", strings.Replace(valid, "joczbox.task-result/v1", "joczbox.task-result/v2", 1)},
		{"attempt zero", strings.Replace(valid, `"attempt":1`, `"attempt":0`, 1)},
		{"attempt too high", strings.Replace(valid, `"attempt":1`, `"attempt":5`, 1)},
		{"exit too high", strings.Replace(valid, `"exitCode":0`, `"exitCode":900`, 1)},
		{"unknown failure kind", strings.Replace(valid, `"failureKind":"none"`, `"failureKind":"weird"`, 1)},
		{"short commit", strings.Replace(valid, `"commit":""`, `"commit":"abc1234"`, 1)},
		{"missing finishedAt", strings.Replace(valid, `"finishedAt":"2026-12-01T00:00:00Z"`, `"finishedAt":"0001-01-01T00:00:00Z"`, 1)},
		{"unknown field", strings.Replace(valid, `"attempt":1`, `"attempt":1,"extra":1`, 1)},
		{"oversized tail", strings.Replace(valid, `"outputTail":""`, `"outputTail":"`+strings.Repeat("x", MaxTailBytes+1)+`"`, 1)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParseResult([]byte(tc.body)); err == nil {
				t.Fatalf("expected an error for %s", tc.name)
			}
		})
	}
}

func TestParseResultAcceptsMinimalDocument(t *testing.T) {
	body := `{"schema":"joczbox.task-result/v1","attempt":2,"exitCode":1,"timedOut":false,"failureKind":"agent","finishedAt":"2026-12-01T00:00:00Z"}`
	result, err := ParseResult([]byte(body))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if result.Attempt != 2 || result.FailureKind != FailureAgent {
		t.Fatalf("unexpected result: %+v", result)
	}
}

func TestTruncateTail(t *testing.T) {
	short := "ok"
	if got := TruncateTail(short); got != short {
		t.Fatalf("short tail changed: %q", got)
	}
	long := strings.Repeat("a", MaxTailBytes+100)
	if got := TruncateTail(long); len(got) != MaxTailBytes {
		t.Fatalf("len = %d, want %d", len(got), MaxTailBytes)
	}
	// A multi-byte rune at the boundary must not be split.
	multi := strings.Repeat("a", MaxTailBytes-1) + "é"
	if got := TruncateTail(multi); len(got) > MaxTailBytes {
		t.Fatalf("len = %d, want <= %d", len(got), MaxTailBytes)
	}
}
