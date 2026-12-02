package task

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
)

// GatewayRunner implements Runner over the gateway file transfer. It writes the
// attempt token before the payload and reads the result back; it never execs.
type GatewayRunner struct {
	Files FileTransfer
}

// Launch writes the attempt token and then the payload into the sandbox.
func (g GatewayRunner) Launch(ctx context.Context, sandbox string, payload Payload) error {
	if g.Files == nil {
		return errors.New("task: no file transfer configured")
	}
	body, err := payload.Encode()
	if err != nil {
		return err
	}
	if err := g.upload(ctx, sandbox, []byte(strconv.Itoa(int(payload.Attempt))+"\n"), PathAttempt); err != nil {
		return fmt.Errorf("write attempt token: %w", err)
	}
	if err := g.upload(ctx, sandbox, body, PathPayload); err != nil {
		return fmt.Errorf("write payload: %w", err)
	}
	return nil
}

// Collect reads the current result. ErrNoResult means "not ready yet".
func (g GatewayRunner) Collect(ctx context.Context, sandbox string) (Result, error) {
	if g.Files == nil {
		return Result{}, errors.New("task: no file transfer configured")
	}
	name, err := tempPath("joczbox-task-result-*")
	if err != nil {
		return Result{}, err
	}
	defer os.Remove(name)
	if err := g.Files.Download(ctx, sandbox, PathResult, name); err != nil {
		return Result{}, fmt.Errorf("%w: %v", ErrNoResult, err)
	}
	data, err := os.ReadFile(name)
	if err != nil {
		return Result{}, fmt.Errorf("read collected result: %w", err)
	}
	result, err := ParseResult(data)
	if err != nil {
		// The document came back and is not usable: retrying cannot fix it.
		return Result{}, fmt.Errorf("%w: %v", ErrInvalidResult, err)
	}
	return result, nil
}

// upload writes data to a temporary file and hands the path to the gateway.
func (g GatewayRunner) upload(ctx context.Context, sandbox string, data []byte, remote string) error {
	name, err := tempPath("joczbox-task-*")
	if err != nil {
		return err
	}
	defer os.Remove(name)
	if err := os.WriteFile(name, data, 0o600); err != nil {
		return err
	}
	return g.Files.Upload(ctx, sandbox, name, remote)
}

// tempPath creates an empty temporary file and returns its path.
func tempPath(pattern string) (string, error) {
	file, err := os.CreateTemp("", pattern)
	if err != nil {
		return "", fmt.Errorf("temp file: %w", err)
	}
	name := file.Name()
	if err := file.Close(); err != nil {
		os.Remove(name)
		return "", err
	}
	return name, nil
}
