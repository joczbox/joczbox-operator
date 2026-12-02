package task

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

// fakeTransfer is an in-memory FileTransfer.
type fakeTransfer struct {
	uploads   []upload
	downloads []download
	content   map[string][]byte
	uploadErr error
	downErr   error
}

type upload struct {
	local, remote string
	data          []byte
}

type download struct {
	remote, local string
}

func (f *fakeTransfer) Upload(_ context.Context, _ string, localPath, remotePath string) error {
	if f.uploadErr != nil {
		return f.uploadErr
	}
	data, err := os.ReadFile(localPath)
	if err != nil {
		return err
	}
	f.uploads = append(f.uploads, upload{local: localPath, remote: remotePath, data: data})
	if f.content == nil {
		f.content = map[string][]byte{}
	}
	f.content[remotePath] = data
	return nil
}

func (f *fakeTransfer) Download(_ context.Context, _ string, remotePath, localPath string) error {
	if f.downErr != nil {
		return f.downErr
	}
	data, ok := f.content[remotePath]
	if !ok {
		return errors.New("not found")
	}
	f.downloads = append(f.downloads, download{remote: remotePath, local: localPath})
	return os.WriteFile(localPath, data, 0o600)
}

func testPayload(t *testing.T) Payload {
	t.Helper()
	payload, err := BuildPayload("repo", "change-1", 1, 600)
	if err != nil {
		t.Fatalf("build payload: %v", err)
	}
	return payload
}

// TestGatewayRunnerLaunch pins the delivery order: the attempt token first, then
// the payload, both canonical.
func TestGatewayRunnerLaunch(t *testing.T) {
	transfer := &fakeTransfer{}
	runner := GatewayRunner{Files: transfer}
	payload := testPayload(t)

	if err := runner.Launch(context.Background(), "sandbox", payload); err != nil {
		t.Fatalf("launch: %v", err)
	}
	if len(transfer.uploads) != 2 {
		t.Fatalf("uploads = %d, want 2", len(transfer.uploads))
	}
	if got := transfer.uploads[0].remote; got != PathAttempt {
		t.Fatalf("first upload = %q, want %q", got, PathAttempt)
	}
	if got := strings.TrimSpace(string(transfer.uploads[0].data)); got != "1" {
		t.Fatalf("attempt token = %q, want 1", got)
	}
	if got := transfer.uploads[1].remote; got != PathPayload {
		t.Fatalf("second upload = %q, want %q", got, PathPayload)
	}
	want, err := payload.Encode()
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	if string(transfer.uploads[1].data) != string(want) {
		t.Fatalf("payload bytes drifted\n got: %s\nwant: %s", transfer.uploads[1].data, want)
	}
}

func TestGatewayRunnerLaunchErrors(t *testing.T) {
	if err := (GatewayRunner{}).Launch(context.Background(), "sandbox", testPayload(t)); err == nil {
		t.Fatal("expected an error without a transfer")
	}
	transfer := &fakeTransfer{uploadErr: errors.New("gateway down")}
	runner := GatewayRunner{Files: transfer}
	if err := runner.Launch(context.Background(), "sandbox", testPayload(t)); err == nil {
		t.Fatal("expected the upload error to surface")
	}
}

// TestGatewayRunnerCollect parses a delivered result.
func TestGatewayRunnerCollect(t *testing.T) {
	body := `{"schema":"joczbox.task-result/v1","attempt":1,"exitCode":0,"timedOut":false,"failureKind":"none","commit":"0123456789abcdef0123456789abcdef01234567","finishedAt":"2026-12-01T00:00:00Z"}`
	transfer := &fakeTransfer{content: map[string][]byte{PathResult: []byte(body)}}
	runner := GatewayRunner{Files: transfer}

	result, err := runner.Collect(context.Background(), "sandbox")
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if result.Commit != "0123456789abcdef0123456789abcdef01234567" {
		t.Fatalf("unexpected result: %+v", result)
	}
	if len(transfer.downloads) != 1 || transfer.downloads[0].remote != PathResult {
		t.Fatalf("downloads = %+v", transfer.downloads)
	}
}

// TestGatewayRunnerCollectUnreadable pins FR-017: a document that came back and
// cannot be parsed is ErrInvalidResult, which is not a "wait longer" signal.
func TestGatewayRunnerCollectUnreadable(t *testing.T) {
	cases := map[string]string{
		"not json":      `{`,
		"wrong schema":  `{"schema":"joczbox.task-result/v2","attempt":1,"exitCode":0,"failureKind":"none","finishedAt":"2026-12-01T00:00:00Z"}`,
		"bad field":     `{"schema":"joczbox.task-result/v1","attempt":1,"exitCode":0,"failureKind":"weird","finishedAt":"2026-12-01T00:00:00Z"}`,
		"unknown field": `{"schema":"joczbox.task-result/v1","attempt":1,"exitCode":0,"failureKind":"none","finishedAt":"2026-12-01T00:00:00Z","extra":1}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			transfer := &fakeTransfer{content: map[string][]byte{PathResult: []byte(body)}}
			runner := GatewayRunner{Files: transfer}
			_, err := runner.Collect(context.Background(), "sandbox")
			if !errors.Is(err, ErrInvalidResult) {
				t.Fatalf("err = %v, want ErrInvalidResult", err)
			}
			if errors.Is(err, ErrNoResult) {
				t.Fatal("an unreadable result must not read as not-ready-yet")
			}
		})
	}
}

// TestGatewayRunnerCollectMissing pins that an absent result is ErrNoResult, not
// a failure.
func TestGatewayRunnerCollectMissing(t *testing.T) {
	runner := GatewayRunner{Files: &fakeTransfer{}}
	if _, err := runner.Collect(context.Background(), "sandbox"); !errors.Is(err, ErrNoResult) {
		t.Fatalf("err = %v, want ErrNoResult", err)
	}
	if _, err := (GatewayRunner{}).Collect(context.Background(), "sandbox"); err == nil {
		t.Fatal("expected an error without a transfer")
	}
}

// TestPayloadTimeout covers the effective budget.
func TestPayloadTimeout(t *testing.T) {
	payload := testPayload(t)
	if payload.Timeout() != 600*time.Second {
		t.Fatalf("timeout = %s", payload.Timeout())
	}
	payload.TimeoutSeconds = 0
	if payload.Timeout() != time.Duration(DefaultTimeoutSeconds)*time.Second {
		t.Fatalf("default timeout = %s", payload.Timeout())
	}
}
