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
	if writes.RouteGateway != "" {
		t.Fatalf("route gateway = %q, want empty (fail closed)", writes.RouteGateway)
	}
	if writes.RouteGatewayNamespace != "openshift-ingress" || writes.RouteSection != "grpc" {
		t.Fatalf("route parent = %q/%q", writes.RouteGatewayNamespace, writes.RouteSection)
	}
	if writes.PublicScheme != "https" || writes.PublicPort != 443 {
		t.Fatalf("public URL defaults = %q/%d", writes.PublicScheme, writes.PublicPort)
	}
	if writes.Listener != "" {
		t.Fatalf("deprecated listener = %q, want empty", writes.Listener)
	}
	if len(writes.Providers) != 0 {
		t.Fatalf("providers = %v, want none by default", writes.Providers)
	}
}

// TestProviderFlagDefaults pins the environment form of the provider list: a
// deployment sets the platform-required providers once, without editing every
// workspace.
func TestProviderFlagDefaults(t *testing.T) {
	t.Setenv("JOCZBOX_PROVIDERS", "enmaas, github-ro")

	var writes writeFlags
	fs := flag.NewFlagSet("providers-default", flag.ContinueOnError)
	bindWriteFlags(fs, &writes)
	if err := fs.Parse(nil); err != nil {
		t.Fatalf("parse defaults: %v", err)
	}
	if got := []string(writes.Providers); len(got) != 2 || got[0] != "enmaas" || got[1] != "github-ro" {
		t.Fatalf("providers = %v, want the environment list", got)
	}
}

// TestJobImageFlag pins the seed/publish Job image: the environment supplies a
// default and an explicit flag wins.
func TestJobImageFlag(t *testing.T) {
	t.Setenv("JOCZBOX_JOB_IMAGE", "env@sha256:abc")

	var writes writeFlags
	fs := flag.NewFlagSet("job-image", flag.ContinueOnError)
	bindWriteFlags(fs, &writes)
	if err := fs.Parse(nil); err != nil {
		t.Fatalf("parse defaults: %v", err)
	}
	if writes.JobImage != "env@sha256:abc" {
		t.Fatalf("job image = %q, want the environment value", writes.JobImage)
	}

	var overridden writeFlags
	fs = flag.NewFlagSet("job-image-flag", flag.ContinueOnError)
	bindWriteFlags(fs, &overridden)
	if err := fs.Parse([]string{"--job-image=flag@sha256:def"}); err != nil {
		t.Fatalf("parse override: %v", err)
	}
	if overridden.JobImage != "flag@sha256:def" {
		t.Fatalf("job image = %q, want the flag value", overridden.JobImage)
	}
}

// TestProviderFlagIsRepeatable pins that --provider may be given per name and
// that an explicit flag adds to the environment instead of replacing it.
func TestProviderFlagIsRepeatable(t *testing.T) {
	t.Setenv("JOCZBOX_PROVIDERS", "enmaas")

	var writes writeFlags
	fs := flag.NewFlagSet("providers-flags", flag.ContinueOnError)
	bindWriteFlags(fs, &writes)
	if err := fs.Parse([]string{"--provider=github-ro", "--provider=zeta"}); err != nil {
		t.Fatalf("parse providers: %v", err)
	}
	if got := []string(writes.Providers); len(got) != 3 || got[0] != "enmaas" || got[2] != "zeta" {
		t.Fatalf("providers = %v, want the environment set plus both flags", got)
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
		"--route-gateway=openshell-grpc-gateway",
		"--route-section=other-listener",
		"--gateway-public-port=8443",
		"--default-image=quay.io/other/image@sha256:def",
	}); err != nil {
		t.Fatalf("parse overrides: %v", err)
	}
	if !writes.Enable {
		t.Fatal("--enable-writes was ignored")
	}
	if writes.BaseDomain != "gw.override" || writes.RouteGateway != "openshell-grpc-gateway" ||
		writes.RouteSection != "other-listener" || writes.PublicPort != 8443 ||
		writes.DefaultImage != "quay.io/other/image@sha256:def" {
		t.Fatalf("overrides lost: %+v", writes)
	}
}

// TestInferenceFlagDefaults pins the two inference knobs: an unset allowlist
// falls back to the built-in pair in the controller, and the lock accepts only
// the two class names.
func TestInferenceFlagDefaults(t *testing.T) {
	var writes writeFlags
	fs := flag.NewFlagSet("inference-defaults", flag.ContinueOnError)
	bindWriteFlags(fs, &writes)
	if err := fs.Parse(nil); err != nil {
		t.Fatalf("parse defaults: %v", err)
	}
	if len(writes.AllowedInferenceProviders) != 0 {
		t.Fatalf("allowlist = %v, want empty so the controller applies its default", writes.AllowedInferenceProviders)
	}
	if writes.RequireInference != "" {
		t.Fatalf("lock = %q, want empty", writes.RequireInference)
	}
}

// TestInferenceFlagValues pins the flag and environment forms.
func TestInferenceFlagValues(t *testing.T) {
	t.Setenv("JOCZBOX_ALLOWED_INFERENCE_PROVIDERS", "local-llm")
	t.Setenv("JOCZBOX_REQUIRE_INFERENCE", "local")

	var writes writeFlags
	fs := flag.NewFlagSet("inference-env", flag.ContinueOnError)
	bindWriteFlags(fs, &writes)
	if err := fs.Parse(nil); err != nil {
		t.Fatalf("parse env: %v", err)
	}
	if got := []string(writes.AllowedInferenceProviders); len(got) != 1 || got[0] != "local-llm" {
		t.Fatalf("allowlist = %v, want [local-llm]", got)
	}
	if writes.RequireInference != "local" {
		t.Fatalf("lock = %q, want local", writes.RequireInference)
	}

	var flagged writeFlags
	fs = flag.NewFlagSet("inference-flags", flag.ContinueOnError)
	bindWriteFlags(fs, &flagged)
	if err := fs.Parse([]string{"--allowed-inference-providers=local-llm,remote-rh-enmaas", "--require-inference=remote"}); err != nil {
		t.Fatalf("parse flags: %v", err)
	}
	if got := []string(flagged.AllowedInferenceProviders); len(got) != 2 {
		t.Fatalf("allowlist = %v, want two entries", got)
	}
	if flagged.RequireInference != "remote" {
		t.Fatalf("lock = %q, want remote", flagged.RequireInference)
	}
}

// TestOpenShellWorkspaceFlag pins the installation's scope: empty means the
// gateway default, and the flag or environment names one explicitly.
func TestOpenShellWorkspaceFlag(t *testing.T) {
	var writes writeFlags
	fs := flag.NewFlagSet("scope-default", flag.ContinueOnError)
	bindWriteFlags(fs, &writes)
	if err := fs.Parse(nil); err != nil {
		t.Fatalf("parse defaults: %v", err)
	}
	if writes.OpenShellWorkspace != "" {
		t.Fatalf("scope = %q, want empty (the gateway default)", writes.OpenShellWorkspace)
	}

	t.Setenv("JOCZBOX_OPENSHELL_WORKSPACE", "prod")
	var scoped writeFlags
	fs = flag.NewFlagSet("scope-env", flag.ContinueOnError)
	bindWriteFlags(fs, &scoped)
	if err := fs.Parse(nil); err != nil {
		t.Fatalf("parse env: %v", err)
	}
	if scoped.OpenShellWorkspace != "prod" {
		t.Fatalf("scope = %q, want prod", scoped.OpenShellWorkspace)
	}
}

func TestNormalizeAndValidateWriteFlags(t *testing.T) {
	base := func() writeFlags {
		return writeFlags{
			RouteGatewayNamespace: "openshift-ingress",
			RouteSection:          "grpc",
			PublicScheme:          "https",
			PublicPort:            443,
		}
	}

	deprecated := base()
	deprecated.Listener = "other-section"
	if err := normalizeAndValidateWriteFlags(&deprecated); err != nil {
		t.Fatalf("deprecated alias rejected: %v", err)
	}
	if deprecated.RouteSection != "other-section" {
		t.Fatalf("route section = %q, want the deprecated alias", deprecated.RouteSection)
	}

	enabledNoGateway := base()
	enabledNoGateway.Enable = true
	if err := normalizeAndValidateWriteFlags(&enabledNoGateway); err != nil {
		t.Fatalf("an unset Gateway must fail closed, not refuse startup: %v", err)
	}

	cases := map[string]writeFlags{
		"bad scheme":    func() writeFlags { w := base(); w.PublicScheme = "ftp"; return w }(),
		"bad port":      func() writeFlags { w := base(); w.PublicPort = 0; return w }(),
		"bad gateway":   func() writeFlags { w := base(); w.RouteGateway = "Bad_Gateway"; return w }(),
		"bad namespace": func() writeFlags { w := base(); w.RouteGatewayNamespace = "Bad_NS"; return w }(),
		"bad section":   func() writeFlags { w := base(); w.RouteSection = "Bad Section"; return w }(),
	}
	for name, writes := range cases {
		t.Run(name, func(t *testing.T) {
			if err := normalizeAndValidateWriteFlags(&writes); err == nil {
				t.Fatal("invalid flags accepted")
			}
		})
	}
}
