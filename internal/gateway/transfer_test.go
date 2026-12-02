package gateway

import (
	"encoding/base64"
	"errors"
	"path"
	"strings"
	"testing"
)

// TestShellQuote pins that a path cannot break out of the command.
func TestShellQuote(t *testing.T) {
	cases := map[string]string{
		"/sandbox/task/payload.json": "'/sandbox/task/payload.json'",
		"/sandbox/it's here":         `'/sandbox/it'\''s here'`,
		"$(rm -rf /)":                "'$(rm -rf /)'",
		"`id`":                       "'`id`'",
		"":                           "''",
	}
	for value, want := range cases {
		if got := shellQuote(value); got != want {
			t.Fatalf("shellQuote(%q) = %q, want %q", value, got, want)
		}
	}
}

// TestUploadScript pins the shape: create the directory, decode into a sibling
// temporary file, then move it into place so a reader never sees a partial file.
func TestUploadScript(t *testing.T) {
	data := []byte(`{"schema":"joczbox.task/v1"}`)
	script := uploadScript(data, "/sandbox/task/payload.json")

	if !strings.HasPrefix(script, "mkdir -p '/sandbox/task' && ") {
		t.Fatalf("the parent directory is not created: %s", script)
	}
	if !strings.Contains(script, base64.StdEncoding.EncodeToString(data)) {
		t.Fatalf("the payload is not base64 encoded into the command: %s", script)
	}
	if !strings.Contains(script, "> '/sandbox/task/payload.json.tmp'") {
		t.Fatalf("the write is not staged: %s", script)
	}
	if !strings.HasSuffix(script, "mv '/sandbox/task/payload.json.tmp' '/sandbox/task/payload.json'") {
		t.Fatalf("the staged file is not moved into place: %s", script)
	}
}

func TestDownloadCommand(t *testing.T) {
	if got, want := downloadCommand("/sandbox/task/result.json"),
		"base64 -w0 '/sandbox/task/result.json'"; got != want {
		t.Fatalf("downloadCommand = %q, want %q", got, want)
	}
}

// TestDecodeDownload round-trips a document and tolerates the newline a shell
// may append.
func TestDecodeDownload(t *testing.T) {
	data := []byte("{\"schema\":\"joczbox.task-result/v1\"}\n")
	encoded := base64.StdEncoding.EncodeToString(data)

	for _, stdout := range []string{encoded, encoded + "\n"} {
		got, err := decodeDownload(stdout)
		if err != nil {
			t.Fatalf("decode: %v", err)
		}
		if string(got) != string(data) {
			t.Fatalf("round trip = %q, want %q", got, data)
		}
	}
	if got, err := decodeDownload("  \n"); err != nil || got != nil {
		t.Fatalf("an empty download = %q/%v, want nil", got, err)
	}
}

func TestDecodeDownloadRejectsGarbage(t *testing.T) {
	if _, err := decodeDownload("not base64!"); err == nil {
		t.Fatal("expected a decode error")
	}
}

// TestValidateRemotePath rejects what would escape the contract's directory.
func TestValidateRemotePath(t *testing.T) {
	good := []string{"/sandbox/task/payload.json", "/sandbox/task/result.json", "/a"}
	for _, remote := range good {
		if err := validateRemotePath(remote); err != nil {
			t.Fatalf("validateRemotePath(%q) = %v", remote, err)
		}
	}
	bad := []string{"", "sandbox/task", "/sandbox/../etc/passwd", "/sandbox/task/./x"}
	for _, remote := range bad {
		err := validateRemotePath(remote)
		if err == nil {
			t.Fatalf("expected %q to be rejected", remote)
		}
		if !errors.Is(err, ErrInvalid) {
			t.Fatalf("%q error = %v, want ErrInvalid", remote, err)
		}
	}
}

// TestTransferPathsAreClean pins the contract paths against the validator, so a
// future constant cannot be rejected at run time.
func TestTransferPathsAreClean(t *testing.T) {
	for _, remote := range []string{"/sandbox/task/attempt", "/sandbox/task/payload.json", "/sandbox/task/result.json"} {
		if path.Clean(remote) != remote {
			t.Fatalf("%q is not clean", remote)
		}
		if err := validateRemotePath(remote); err != nil {
			t.Fatalf("%q: %v", remote, err)
		}
	}
}
