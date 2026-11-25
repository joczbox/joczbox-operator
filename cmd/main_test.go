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
	"flag"
	"testing"
)

// TestOperatorNamespace pins the default that makes the manager's cache and its
// Role agree: the operator is contained to the namespace it runs in.
func TestOperatorNamespace(t *testing.T) {
	t.Setenv("POD_NAMESPACE", "tenant-a")
	if got := operatorNamespace(); got != "tenant-a" {
		t.Fatalf("operatorNamespace() = %q, want the pod namespace", got)
	}

	t.Setenv("POD_NAMESPACE", "")
	if got := operatorNamespace(); got != "joczbox" {
		t.Fatalf("operatorNamespace() = %q, want the joczbox default", got)
	}
}

// TestWriteFlagDefaults pins the write-path defaults: writes stay off unless
// asked for, the listener is the deployed one, and the domain and image come
// from the environment when the deployment provides them.
func TestWriteFlagDefaults(t *testing.T) {
	t.Setenv("JOCZBOX_BASE_DOMAIN", "gw.example")
	t.Setenv("JOCZBOX_DEFAULT_IMAGE", "quay.io/acme/image@sha256:abc")

	var writes writeFlags
	fs := flag.NewFlagSet("defaults", flag.ContinueOnError)
	bindWriteFlags(fs, &writes)
	if err := fs.Parse(nil); err != nil {
		t.Fatalf("parse defaults: %v", err)
	}
	if writes.Enable {
		t.Fatal("writes must be off by default")
	}
	if writes.BaseDomain != "gw.example" || writes.DefaultImage != "quay.io/acme/image@sha256:abc" {
		t.Fatalf("environment defaults lost: %+v", writes)
	}
	if writes.Listener != "example-gateway-listener" {
		t.Fatalf("listener = %q", writes.Listener)
	}
}

// TestWriteFlagsOverrideDefaults asserts an explicit flag wins over the
// environment, so a deployment can pin a value without unsetting variables.
func TestWriteFlagsOverrideDefaults(t *testing.T) {
	t.Setenv("JOCZBOX_BASE_DOMAIN", "gw.example")
	t.Setenv("JOCZBOX_DEFAULT_IMAGE", "quay.io/acme/image@sha256:abc")

	var writes writeFlags
	fs := flag.NewFlagSet("override", flag.ContinueOnError)
	bindWriteFlags(fs, &writes)
	if err := fs.Parse([]string{
		"--enable-writes",
		"--gateway-base-domain=gw.override",
		"--gateway-listener=other-listener",
		"--default-image=quay.io/other/image@sha256:def",
	}); err != nil {
		t.Fatalf("parse overrides: %v", err)
	}
	if !writes.Enable {
		t.Fatal("--enable-writes was ignored")
	}
	if writes.BaseDomain != "gw.override" || writes.Listener != "other-listener" ||
		writes.DefaultImage != "quay.io/other/image@sha256:def" {
		t.Fatalf("overrides lost: %+v", writes)
	}
}
