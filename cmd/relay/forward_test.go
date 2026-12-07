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

package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"testing"
	"time"
)

type fakeOpener struct {
	stream io.ReadWriteCloser
	err    error
}

func (f fakeOpener) SSHTunnel(context.Context, string, uint32) (io.ReadWriteCloser, error) {
	return f.stream, f.err
}

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// writeThenRead asserts one direction of the relay copy survives intact.
func writeThenRead(t *testing.T, writer io.Writer, reader io.Reader, payload string) {
	t.Helper()
	writeErr := make(chan error, 1)
	go func() {
		_, err := writer.Write([]byte(payload))
		writeErr <- err
	}()

	buffer := make([]byte, len(payload))
	readErr := make(chan error, 1)
	go func() {
		_, err := io.ReadFull(reader, buffer)
		readErr <- err
	}()
	select {
	case err := <-readErr:
		if err != nil {
			t.Fatalf("read: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for forwarded bytes")
	}
	if got := string(buffer); got != payload {
		t.Fatalf("forwarded %q, want %q", got, payload)
	}
	if err := <-writeErr; err != nil {
		t.Fatalf("write: %v", err)
	}
}

func TestHandleForwardsBothDirections(t *testing.T) {
	agent, server := net.Pipe()
	streamServer, streamClient := net.Pipe()
	defer agent.Close()
	defer streamClient.Close()

	go handle(server, fakeOpener{stream: streamServer}, "target", discardLogger())

	writeThenRead(t, agent, streamClient, "agent-to-target")
	writeThenRead(t, streamClient, agent, "target-to-agent")
}

func TestHandleTunnelErrorClosesConnection(t *testing.T) {
	agent, server := net.Pipe()
	defer agent.Close()

	go handle(server, fakeOpener{err: errors.New("boom")}, "target", discardLogger())

	_ = agent.SetReadDeadline(time.Now().Add(2 * time.Second))
	buffer := make([]byte, 1)
	if _, err := agent.Read(buffer); err == nil {
		t.Fatal("expected the connection to close after a tunnel error")
	}
}
