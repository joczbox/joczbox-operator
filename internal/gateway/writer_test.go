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

package gateway

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestToSDKPolicyMapsEveryField(t *testing.T) {
	policy := &Policy{
		Version: 1,
		Filesystem: &FilesystemPolicy{
			IncludeWorkdir: true,
			ReadOnly:       []string{"/bin"},
			ReadWrite:      []string{"/tmp"},
		},
		Landlock: &LandlockPolicy{Compatibility: "best_effort"},
		Process:  &ProcessPolicy{RunAsUser: "1000", RunAsGroup: "1000"},
		NetworkPolicies: map[string]NetworkPolicyRule{
			"github": {
				Name:      "github",
				Endpoints: []PolicyEndpoint{{Host: "github.com", Port: 443}},
				Binaries:  []PolicyBinary{{Path: "/usr/bin/git"}},
			},
		},
	}

	converted := toSDKPolicy(policy)
	if converted == nil {
		t.Fatal("nil conversion")
	}
	if converted.Version != 1 || converted.Filesystem == nil || !converted.Filesystem.IncludeWorkdir {
		t.Fatalf("unexpected conversion: %+v", converted)
	}
	if len(converted.Filesystem.ReadOnly) != 1 || converted.Filesystem.ReadOnly[0] != "/bin" {
		t.Fatalf("read-only paths lost: %+v", converted.Filesystem)
	}
	if converted.Landlock == nil || converted.Landlock.Compatibility != "best_effort" {
		t.Fatalf("landlock lost: %+v", converted.Landlock)
	}
	if converted.Process == nil || converted.Process.RunAsUser != "1000" {
		t.Fatalf("process lost: %+v", converted.Process)
	}
	rule, ok := converted.NetworkPolicies["github"]
	if !ok || len(rule.Endpoints) != 1 || rule.Endpoints[0].Host != "github.com" || rule.Endpoints[0].Port != 443 {
		t.Fatalf("endpoint lost: %+v", rule)
	}
	if len(rule.Binaries) != 1 || rule.Binaries[0].Path != "/usr/bin/git" {
		t.Fatalf("binary lost: %+v", rule)
	}
	if toSDKPolicy(nil) != nil {
		t.Fatal("a nil policy must stay nil")
	}
}

func TestCopyStringMapIsIndependent(t *testing.T) {
	in := map[string]string{"A": "1"}
	out := copyStringMap(in)
	out["A"] = "2"
	if in["A"] != "1" {
		t.Fatal("copyStringMap aliased the input")
	}
	if copyStringMap(nil) != nil {
		t.Fatal("nil must stay nil")
	}
}

func TestFakeWriterRecordsAndOverrides(t *testing.T) {
	writer := &FakeWriter{}
	if _, err := writer.CreateSandbox(context.Background(), "acme", CreateSpec{Image: "img"}); err != nil {
		t.Fatalf("create: %v", err)
	}
	created, deleted := writer.Snapshot()
	if len(created) != 1 || created[0].Name != "acme" || created[0].Spec.Image != "img" {
		t.Fatalf("created = %+v", created)
	}
	if len(deleted) != 0 {
		t.Fatalf("deleted = %+v", deleted)
	}

	writer.DeleteFn = func(context.Context, string) error { return errors.New("boom") }
	if err := writer.DeleteSandbox(context.Background(), "acme"); err == nil {
		t.Fatal("expected the hook error")
	}
	if _, deleted := writer.Snapshot(); len(deleted) != 1 || deleted[0] != "acme" {
		t.Fatalf("deleted = %v", deleted)
	}

	if err := writer.Retarget("gw:443"); err != nil || writer.Endpoint != "gw:443" {
		t.Fatalf("retarget = %v endpoint=%q", err, writer.Endpoint)
	}
	if err := writer.Retarget(""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("empty retarget = %v, want ErrInvalid", err)
	}
}

func TestNewSDKWriterValidatesConfig(t *testing.T) {
	valid := SDKConfig{
		Endpoint:     "gw.example:443",
		Issuer:       "https://issuer.example",
		ClientID:     "client",
		ClientSecret: "secret",
		Audience:     "aud",
	}
	mutations := map[string]func(*SDKConfig){
		"no endpoint":      func(c *SDKConfig) { c.Endpoint = "" },
		"no issuer":        func(c *SDKConfig) { c.Issuer = "" },
		"no client id":     func(c *SDKConfig) { c.ClientID = "" },
		"no client secret": func(c *SDKConfig) { c.ClientSecret = "" },
	}
	for name, mutate := range mutations {
		t.Run(name, func(t *testing.T) {
			cfg := valid
			mutate(&cfg)
			if _, err := NewSDKWriter(cfg); !errors.Is(err, ErrInvalid) {
				t.Fatalf("NewSDKWriter = %v, want ErrInvalid", err)
			}
		})
	}
}

func TestSDKWriterConstructsAndRetargets(t *testing.T) {
	writer, err := NewSDKWriter(SDKConfig{
		Endpoint:     "gw.example:443",
		Issuer:       "https://issuer.example",
		ClientID:     "client",
		ClientSecret: "secret",
		Audience:     "aud",
		Timeout:      time.Second,
	})
	if err != nil {
		t.Fatalf("NewSDKWriter: %v", err)
	}
	if writer.Endpoint() != "gw.example:443" {
		t.Fatalf("endpoint = %q", writer.Endpoint())
	}
	if writer.clientSnapshot() == nil {
		t.Fatal("write client was not constructed")
	}

	if err := writer.Retarget(""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("empty retarget = %v, want ErrInvalid", err)
	}
	// The same endpoint is a no-op rather than a rebuild.
	if err := writer.Retarget("gw.example:443"); err != nil {
		t.Fatalf("same-endpoint retarget: %v", err)
	}
	if err := writer.Retarget("gw2.example:443"); err != nil {
		t.Fatalf("retarget: %v", err)
	}
	if writer.Endpoint() != "gw2.example:443" {
		t.Fatalf("endpoint after retarget = %q", writer.Endpoint())
	}
}

// TestFakeWriterPropagatesClassification covers the behaviours the create and
// delete paths rely on: a collision is reported (not swallowed), a delete of a
// missing sandbox is already satisfied (AllowMissing), and an authorization
// failure surfaces from exec.
func TestFakeWriterPropagatesClassification(t *testing.T) {
	// A collision is reported as its own sentinel so the reconciler can treat it
	// as "a sandbox is present" instead of a generic bad request.
	colliding := &FakeWriter{
		CreateFn: func(context.Context, string, CreateSpec) (Sandbox, error) {
			return Sandbox{}, ErrAlreadyExists
		},
	}
	if _, err := colliding.CreateSandbox(context.Background(), "acme", CreateSpec{Image: "img"}); !errors.Is(err, ErrAlreadyExists) {
		t.Fatalf("create collision = %v, want ErrAlreadyExists", err)
	}

	// AllowMissing: the SDK treats a delete of a missing sandbox as success.
	missing := &FakeWriter{DeleteFn: func(context.Context, string) error { return nil }}
	if err := missing.DeleteSandbox(context.Background(), "gone"); err != nil {
		t.Fatalf("missing delete = %v, want nil", err)
	}

	// Exposing the same service twice is idempotent at the interface: the
	// second call returns the same service rather than a second identity.
	idempotent := &FakeWriter{}
	first, err := idempotent.Expose(context.Background(), "acme", "svc", 15000)
	if err != nil {
		t.Fatalf("first expose: %v", err)
	}
	second, err := idempotent.Expose(context.Background(), "acme", "svc", 15000)
	if err != nil {
		t.Fatalf("second expose: %v", err)
	}
	if first.Name != second.Name || first.TargetPort != second.TargetPort {
		t.Fatalf("expose is not idempotent: %+v then %+v", first, second)
	}

	denied := &FakeWriter{ExecFn: func(context.Context, string, []string) (string, error) {
		return "", ErrUnauthenticated
	}}
	if _, err := denied.Exec(context.Background(), "acme", []string{"true"}); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("exec failure = %v, want ErrUnauthenticated", err)
	}
}

// TestToSDKSpecCarriesProviders pins that the create request carries the
// attached providers: they are what makes the sandbox see placeholders and the
// provider's egress policy instead of a raw credential.
func TestToSDKSpecCarriesProviders(t *testing.T) {
	spec := CreateSpec{
		Image:     "img",
		Providers: []string{"enmaas", "github-ro"},
	}
	sdkSpec := toSDKSpec(spec)
	if got := sdkSpec.Providers; len(got) != 2 || got[0] != "enmaas" || got[1] != "github-ro" {
		t.Fatalf("providers = %v, want the declared set", got)
	}

	spec.Providers[0] = "mutated"
	if sdkSpec.Providers[0] != "enmaas" {
		t.Fatal("providers were not copied into the request")
	}

	if empty := toSDKSpec(CreateSpec{Image: "img"}); len(empty.Providers) != 0 {
		t.Fatalf("providers = %v, want none", empty.Providers)
	}
}
