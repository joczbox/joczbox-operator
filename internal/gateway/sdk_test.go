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
	"errors"
	"strings"
	"testing"

	osdk "github.com/ai-openshell/sdk-go/openshell/v1"
	oserr "github.com/ai-openshell/sdk-go/openshell/v1/types"
)

// TestMapErrClassifiesEveryCode pins the whole error taxonomy, including the
// label each case produces. Every branch is exercised on purpose: a
// misclassified remote error turns into the wrong condition.
func TestMapErrClassifiesEveryCode(t *testing.T) {
	cases := []struct {
		name  string
		code  oserr.ErrorCode
		want  error
		label string
	}{
		{"not found", oserr.ErrorNotFound, ErrNotFound, "not_found"},
		{"already exists", oserr.ErrorAlreadyExists, ErrAlreadyExists, "already_exists"},
		{"unavailable", oserr.ErrorUnavailable, ErrUnavailable, "unavailable"},
		{"permission denied", oserr.ErrorPermissionDenied, ErrUnauthenticated, "unauthenticated"},
		{"invalid argument", oserr.ErrorInvalidArgument, ErrInvalid, "invalid"},
		{"deadline exceeded", oserr.ErrorDeadlineExceeded, ErrUnavailable, "unavailable"},
		{"cancelled", oserr.ErrorCancelled, ErrUnavailable, "unavailable"},
		{"internal", oserr.ErrorInternal, ErrUnknown, "error"},
		{"unimplemented", oserr.ErrorUnimplemented, ErrUnknown, "error"},
		{"conflict", oserr.ErrorConflict, ErrInvalid, "invalid"},
		{"unauthenticated", oserr.ErrorUnauthenticated, ErrUnauthenticated, "unauthenticated"},
		{"unclassified", oserr.ErrorCode(99), ErrUnknown, "error"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := mapErr(&oserr.StatusError{Code: tc.code, Message: "remote said no"})
			if !errors.Is(err, tc.want) {
				t.Fatalf("mapErr(%d) = %v, want %v", tc.code, err, tc.want)
			}
			if got := outcome(err); got != tc.label {
				t.Fatalf("outcome(%d) = %q, want %q", tc.code, got, tc.label)
			}
		})
	}
}

func TestMapErrKeepsUnknownTransportErrors(t *testing.T) {
	err := mapErr(errors.New("connection reset"))
	if !errors.Is(err, ErrUnknown) {
		t.Fatalf("mapErr = %v, want ErrUnknown", err)
	}
	if !strings.Contains(err.Error(), "connection reset") {
		t.Fatalf("the original cause was dropped: %v", err)
	}
	if outcome(err) != "error" {
		t.Fatalf("outcome = %q, want error", outcome(err))
	}
}

func TestAuthModeMapping(t *testing.T) {
	cases := map[oserr.ServiceAuthorizationMode]string{
		oserr.ServiceAuthorizationModeStrip:             "strip",
		oserr.ServiceAuthorizationModeBearerPassthrough: "bearer-passthrough",
		oserr.ServiceAuthorizationMode(99):              "unspecified",
	}
	for mode, want := range cases {
		if got := authMode(mode); got != want {
			t.Fatalf("authMode(%v) = %q, want %q", mode, got, want)
		}
	}
}

func TestToSandboxCopiesObservedState(t *testing.T) {
	sandbox := toSandbox(&osdk.Sandbox{
		Name:   "sandbox-1",
		Labels: map[string]string{"app": "joczbox"},
		Status: oserr.SandboxStatus{
			Phase:                  oserr.SandboxReady,
			CurrentPolicyVersion:   7,
			MainProcessStartedAtMs: 1712345678901,
			Conditions: []oserr.SandboxCondition{
				{Type: "Ready", Status: "True", Reason: "Reconciled", Message: "ok"},
			},
		},
	})

	if sandbox.Name != "sandbox-1" || sandbox.Phase != "Ready" || sandbox.PolicyVersion != 7 {
		t.Fatalf("unexpected sandbox mapping: %+v", sandbox)
	}
	if sandbox.MainProcessStartedAtMs != 1712345678901 {
		t.Fatalf("main process start not copied: %+v", sandbox)
	}
	if len(sandbox.Conditions) != 1 || sandbox.Conditions[0].Type != "Ready" {
		t.Fatalf("conditions not copied: %+v", sandbox.Conditions)
	}
	if sandbox.Labels["app"] != "joczbox" {
		t.Fatalf("labels not copied: %+v", sandbox.Labels)
	}
}

// TestSDKScope pins the workspace scope: configured, or the default when an
// installation declares none.
func TestSDKScope(t *testing.T) {
	base := SDKConfig{Endpoint: "grpcs://gateway.example:443", Issuer: "https://issuer.example",
		ClientID: "id", ClientSecret: "secret"}

	def, err := NewSDK(base)
	if err != nil {
		t.Fatalf("NewSDK: %v", err)
	}
	if def.workspace != DefaultWorkspace {
		t.Fatalf("workspace = %q, want %q", def.workspace, DefaultWorkspace)
	}

	configured := base
	configured.Workspace = "dev"
	scoped, err := NewSDK(configured)
	if err != nil {
		t.Fatalf("NewSDK: %v", err)
	}
	if scoped.workspace != "dev" {
		t.Fatalf("workspace = %q, want dev", scoped.workspace)
	}

	writer, err := NewSDKWriter(configured)
	if err != nil {
		t.Fatalf("NewSDKWriter: %v", err)
	}
	if writer.workspace != "dev" {
		t.Fatalf("writer workspace = %q, want dev", writer.workspace)
	}
}
