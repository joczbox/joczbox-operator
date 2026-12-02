package gateway

import (
	"encoding/base64"
	"fmt"
	"path"
	"strings"
)

// The pinned SDK (ai-openshell/sdk-go v0.1.7, unchanged through v0.1.10) ships a
// file transport that is a stub: defaultSSHTransport.available() returns false,
// so Files().Upload and Files().Download always fail with
// ErrTransportNotAvailable. The gateway's Exec channel does work, and the
// publish path already uses it, so file transfer is expressed as a small shell
// script: base64 in, base64 out. The documents that cross this boundary are
// bounded by the task contract (a payload and a 1 KiB result tail), so the
// command line stays small.

// shellQuote wraps a value for /bin/sh. Single quotes keep every byte literal;
// an embedded quote is closed, escaped and reopened.
func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}

// uploadScript renders the command that writes data to remotePath atomically:
// the runner must never observe a half-written payload.
func uploadScript(data []byte, remotePath string) string {
	encoded := base64.StdEncoding.EncodeToString(data)
	target := shellQuote(remotePath)
	temporary := shellQuote(remotePath + ".tmp")
	return fmt.Sprintf("mkdir -p %s && printf '%%s' '%s' | base64 -d > %s && mv %s %s",
		shellQuote(path.Dir(remotePath)), encoded, temporary, temporary, target)
}

// downloadCommand renders the command that prints a file as base64.
func downloadCommand(remotePath string) string {
	return "base64 -w0 " + shellQuote(remotePath)
}

// decodeDownload turns the command output back into bytes. A command that wrote
// nothing yields an empty file rather than an error.
func decodeDownload(stdout string) ([]byte, error) {
	trimmed := strings.TrimSpace(stdout)
	if trimmed == "" {
		return nil, nil
	}
	data, err := base64.StdEncoding.DecodeString(trimmed)
	if err != nil {
		return nil, fmt.Errorf("decode downloaded file: %w", err)
	}
	return data, nil
}

// errTransferTooLarge guards the operator's memory: a result document is
// bounded by the contract, so an outsized read means the sandbox wrote
// something unexpected.
var errTransferTooLarge = fmt.Errorf("%w: downloaded file exceeds the transfer cap", ErrInvalid)

// maxTransferBytes caps one downloaded file.
const maxTransferBytes = 16 << 20

// validateRemotePath rejects a path that is not absolute or that carries a
// directory traversal segment. Callers pass contract constants; this keeps a
// future caller honest.
func validateRemotePath(remotePath string) error {
	if !strings.HasPrefix(remotePath, "/") {
		return fmt.Errorf("%w: remote path %q is not absolute", ErrInvalid, remotePath)
	}
	if cleaned := path.Clean(remotePath); cleaned != remotePath {
		return fmt.Errorf("%w: remote path %q is not clean", ErrInvalid, remotePath)
	}
	return nil
}
