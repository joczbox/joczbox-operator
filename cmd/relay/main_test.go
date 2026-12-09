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
	"strings"
	"testing"
)

func relayEnv() map[string]string {
	return map[string]string{
		"OPENSHELL_ENDPOINT":       "grpcs://gateway.example:443",
		"OPENSHELL_ISSUER":         "https://issuer.example/realms/hypershell",
		"OPENSHELL_CLIENT_ID":      "client",
		"OPENSHELL_CLIENT_SECRET":  "super-secret-value",
		"OPENSHELL_AUDIENCE":       "audience",
		"OPENSHELL_WORKSPACE":      "dev",
		"OPENSHELL_TARGET_SANDBOX": "jumpstarter-dev",
	}
}

func envFunc(env map[string]string) func(string) string {
	return func(key string) string { return env[key] }
}

func TestConfigFromEnv(t *testing.T) {
	env := relayEnv()
	cfg, err := configFromEnv(envFunc(env))
	if err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
	if cfg.listen != defaultListen {
		t.Fatalf("listen = %q, want %q", cfg.listen, defaultListen)
	}
	if cfg.target != "jumpstarter-dev" {
		t.Fatalf("target = %q", cfg.target)
	}
	if cfg.sdk.Workspace != "dev" || cfg.sdk.Endpoint != "grpcs://gateway.example:443" {
		t.Fatalf("sdk config = %+v", cfg.sdk)
	}
}

func TestConfigFromEnvCustomListen(t *testing.T) {
	env := relayEnv()
	env["RELAY_LISTEN"] = "127.0.0.1:9999"
	cfg, err := configFromEnv(envFunc(env))
	if err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
	if cfg.listen != "127.0.0.1:9999" {
		t.Fatalf("listen = %q", cfg.listen)
	}
}

func TestConfigFromEnvRejectsMissing(t *testing.T) {
	for _, key := range []string{
		"OPENSHELL_ENDPOINT", "OPENSHELL_ISSUER", "OPENSHELL_CLIENT_ID",
		"OPENSHELL_CLIENT_SECRET", "OPENSHELL_TARGET_SANDBOX",
	} {
		env := relayEnv()
		delete(env, key)
		if _, err := configFromEnv(envFunc(env)); err == nil {
			t.Fatalf("missing %s was accepted", key)
		}
	}
}

func TestConfigFromEnvDoesNotLeakSecret(t *testing.T) {
	env := relayEnv()
	delete(env, "OPENSHELL_ENDPOINT")
	_, err := configFromEnv(envFunc(env))
	if err == nil {
		t.Fatal("expected an error")
	}
	if strings.Contains(err.Error(), env["OPENSHELL_CLIENT_SECRET"]) {
		t.Fatalf("error leaked the client secret: %v", err)
	}
}
