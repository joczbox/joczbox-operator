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

// Command relay is the pre-deployed SSH relay for the two-sandbox link.
//
// It listens for plain TCP connections from an agent sandbox and forwards each
// one to a fixed devcontainer sandbox through the OpenShell SDK SSH tunnel. The
// gateway session token and the OIDC client secret stay in this process: the
// agent only ever sees the relay endpoint and the pinned host key.
package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"os"
	"time"

	"github.com/joczbox/joczbox-operator/internal/gateway"
)

const (
	defaultListen     = ":2222"
	defaultTunnelPort = 22
	tunnelTimeout     = 30 * time.Minute
)

// config is the relay's runtime configuration. The SDK config carries the
// credential; its fields are never logged.
type config struct {
	listen string
	target string
	sdk    gateway.SDKConfig
}

// tunnelOpener is the subset of the gateway adapter the relay needs. The
// interface keeps the forwarding loop testable without a live gateway.
type tunnelOpener interface {
	SSHTunnel(ctx context.Context, sandbox string, port uint32) (io.ReadWriteCloser, error)
}

// configFromEnv reads the relay configuration. It fails closed when the target
// or any gateway credential is missing, so a misconfigured relay never listens
// with a partial identity.
func configFromEnv(getenv func(string) string) (config, error) {
	cfg := config{
		listen: getenv("RELAY_LISTEN"),
		target: getenv("OPENSHELL_TARGET_SANDBOX"),
		sdk: gateway.SDKConfig{
			Endpoint:     getenv("OPENSHELL_ENDPOINT"),
			Issuer:       getenv("OPENSHELL_ISSUER"),
			ClientID:     getenv("OPENSHELL_CLIENT_ID"),
			ClientSecret: getenv("OPENSHELL_CLIENT_SECRET"),
			Audience:     getenv("OPENSHELL_AUDIENCE"),
			Workspace:    getenv("OPENSHELL_WORKSPACE"),
			Timeout:      30 * time.Second,
		},
	}
	if cfg.listen == "" {
		cfg.listen = defaultListen
	}
	if cfg.target == "" {
		return config{}, errors.New("OPENSHELL_TARGET_SANDBOX is required")
	}
	if cfg.sdk.Endpoint == "" || cfg.sdk.Issuer == "" || cfg.sdk.ClientID == "" || cfg.sdk.ClientSecret == "" {
		return config{}, errors.New("OPENSHELL_ENDPOINT, OPENSHELL_ISSUER, OPENSHELL_CLIENT_ID and OPENSHELL_CLIENT_SECRET are required")
	}
	return cfg, nil
}

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	slog.SetDefault(logger)

	cfg, err := configFromEnv(os.Getenv)
	if err != nil {
		logger.Error("relay configuration rejected", "error", err)
		os.Exit(2)
	}

	sdk, err := gateway.NewSDK(cfg.sdk)
	if err != nil {
		logger.Error("relay gateway client rejected", "error", err)
		os.Exit(2)
	}

	listener, err := net.Listen("tcp", cfg.listen)
	if err != nil {
		logger.Error("relay listen failed", "listen", cfg.listen, "error", err)
		os.Exit(1)
	}
	defer listener.Close()
	logger.Info("relay listening", "listen", cfg.listen, "target", cfg.target)

	for {
		conn, err := listener.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			logger.Warn("relay accept failed", "error", err)
			continue
		}
		go handle(conn, sdk, cfg.target, logger)
	}
}

// handle forwards one agent connection to the target sandbox's SSH service.
// The tunnel stream is closed when either direction ends; the SDK revokes the
// session on close.
func handle(conn net.Conn, opener tunnelOpener, target string, logger *slog.Logger) {
	defer conn.Close()

	ctx, cancel := context.WithTimeout(context.Background(), tunnelTimeout)
	defer cancel()

	stream, err := opener.SSHTunnel(ctx, target, defaultTunnelPort)
	if err != nil {
		logger.Warn("relay tunnel failed", "target", target, "error", err)
		return
	}
	defer stream.Close()

	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = io.Copy(stream, conn)
	}()
	_, _ = io.Copy(conn, stream)
	<-done
}
