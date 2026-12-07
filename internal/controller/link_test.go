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

package controller

import (
	"context"
	"errors"
	"strings"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	joczboxv1alpha1 "github.com/joczbox/joczbox-operator/api/v1alpha1"
	"github.com/joczbox/joczbox-operator/internal/gateway"
	"github.com/joczbox/joczbox-operator/internal/hypershell"
)

const (
	testRelayEndpoint = "joczbox-ssh-relay.joczbox.svc.cluster.local:2222"
	testFingerprint   = "SHA256:abc123"
	testKnownHosts    = "[joczbox-ssh-relay.joczbox.svc.cluster.local]:2222 ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAITest"
)

func linkWorkspace(target string) *joczboxv1alpha1.Workspace {
	return &joczboxv1alpha1.Workspace{
		ObjectMeta: metav1.ObjectMeta{Name: "agent", Namespace: "joczbox"},
		Spec: joczboxv1alpha1.WorkspaceSpec{
			Org:          "github.com/joczbox",
			Devcontainer: joczboxv1alpha1.DevcontainerSpec{Name: target},
		},
	}
}

func linkReconciler(t *testing.T, target gateway.Sandbox, targetErr error) (*WorkspaceReconciler, *gateway.FakeWriter) {
	t.Helper()
	reconciler, writer := unitReconciler(t)
	reconciler.DevcontainerRelayEndpoint = testRelayEndpoint
	reconciler.DevcontainerRelayTarget = "jumpstarter-dev"
	gw := &gateway.Fake{
		GetSandboxFn: func(_ context.Context, name string) (gateway.Sandbox, error) {
			if targetErr != nil {
				return gateway.Sandbox{}, targetErr
			}
			if name != target.Name {
				return gateway.Sandbox{}, gateway.ErrNotFound
			}
			return target, nil
		},
	}
	reconciler.UseAdapters(nil, gw, hypershell.Gateway{})
	writer.ExecFn = func(_ context.Context, _ string, command []string) (string, error) {
		joined := strings.Join(command, " ")
		switch {
		case strings.Contains(joined, "cat /tmp/joczbox-link-known-hosts"):
			return testKnownHosts, nil
		case strings.Contains(joined, "ssh-keygen -lf"):
			return "256 " + testFingerprint + " (ED25519)", nil
		default:
			return "", nil
		}
	}
	return reconciler, writer
}

func TestReconcileLinkNoDeclaration(t *testing.T) {
	reconciler, writer := linkReconciler(t, gateway.Sandbox{}, nil)
	ws := linkWorkspace("")

	reconciler.reconcileLink(context.Background(), ws, gateway.Sandbox{Name: "agent", Phase: "Ready"}, 1)

	if conditionAt(ws, joczboxv1alpha1.ConditionLinked) != nil {
		t.Fatal("no declaration must not report a Linked condition")
	}
	if len(writer.Execs) != 0 {
		t.Fatalf("no declaration must not write files: %+v", writer.Execs)
	}
}

func TestReconcileLinkClearRemovesFiles(t *testing.T) {
	reconciler, writer := linkReconciler(t, gateway.Sandbox{}, nil)
	ws := linkWorkspace("")
	ws.Status.Link = &joczboxv1alpha1.LinkStatus{TargetSandbox: "jumpstarter-dev", RelayEndpoint: testRelayEndpoint}
	SetCondition(&ws.Status.Conditions, joczboxv1alpha1.ConditionLinked,
		metav1.ConditionTrue, joczboxv1alpha1.ReasonLinked, "linked", 1)

	reconciler.reconcileLink(context.Background(), ws, gateway.Sandbox{Name: "agent", Phase: "Ready"}, 1)

	if ws.Status.Link != nil {
		t.Fatalf("status.link = %+v, want nil", ws.Status.Link)
	}
	if conditionAt(ws, joczboxv1alpha1.ConditionLinked) != nil {
		t.Fatal("Linked condition must be removed")
	}
	var removed bool
	for _, exec := range writer.Execs {
		if strings.Contains(strings.Join(exec.Command, " "), "rm -f ") {
			removed = true
		}
	}
	if !removed {
		t.Fatalf("expected an rm command: %+v", writer.Execs)
	}
}

func TestReconcileLinkClearFailureKeepsState(t *testing.T) {
	reconciler, writer := linkReconciler(t, gateway.Sandbox{}, nil)
	writer.ExecFn = func(_ context.Context, _ string, command []string) (string, error) {
		if strings.Contains(strings.Join(command, " "), "rm -f ") {
			return "", errors.New("boom")
		}
		return "", nil
	}
	ws := linkWorkspace("")
	ws.Status.Link = &joczboxv1alpha1.LinkStatus{TargetSandbox: "jumpstarter-dev", RelayEndpoint: testRelayEndpoint}

	reconciler.reconcileLink(context.Background(), ws, gateway.Sandbox{Name: "agent", Phase: "Ready"}, 1)

	cond := conditionAt(ws, joczboxv1alpha1.ConditionLinked)
	if cond == nil || cond.Status != metav1.ConditionFalse || cond.Reason != joczboxv1alpha1.ReasonLinkFailed {
		t.Fatalf("condition = %+v", cond)
	}
	if ws.Status.Link == nil {
		t.Fatal("a failed cleanup must keep the link for a retry")
	}
}

func TestReconcileLinkTargetMissing(t *testing.T) {
	reconciler, _ := linkReconciler(t, gateway.Sandbox{}, gateway.ErrNotFound)
	ws := linkWorkspace("jumpstarter-dev")

	reconciler.reconcileLink(context.Background(), ws, gateway.Sandbox{Name: "agent", Phase: "Ready"}, 1)

	cond := conditionAt(ws, joczboxv1alpha1.ConditionLinked)
	if cond == nil || cond.Status != metav1.ConditionFalse || cond.Reason != joczboxv1alpha1.ReasonLinkTargetMissing {
		t.Fatalf("condition = %+v", cond)
	}
	if ws.Status.Link != nil {
		t.Fatal("a missing target must not report a link")
	}
}

func TestReconcileLinkTargetNotReady(t *testing.T) {
	reconciler, _ := linkReconciler(t, gateway.Sandbox{Name: "jumpstarter-dev", Phase: "Provisioning"}, nil)
	ws := linkWorkspace("jumpstarter-dev")

	reconciler.reconcileLink(context.Background(), ws, gateway.Sandbox{Name: "agent", Phase: "Ready"}, 1)

	cond := conditionAt(ws, joczboxv1alpha1.ConditionLinked)
	if cond == nil || cond.Reason != joczboxv1alpha1.ReasonLinkTargetNotReady {
		t.Fatalf("condition = %+v", cond)
	}
}

func TestReconcileLinkRelayNotConfigured(t *testing.T) {
	reconciler, _ := linkReconciler(t, gateway.Sandbox{}, nil)
	reconciler.DevcontainerRelayEndpoint = ""
	ws := linkWorkspace("jumpstarter-dev")

	reconciler.reconcileLink(context.Background(), ws, gateway.Sandbox{Name: "agent", Phase: "Ready"}, 1)

	cond := conditionAt(ws, joczboxv1alpha1.ConditionLinked)
	if cond == nil || cond.Reason != joczboxv1alpha1.ReasonLinkRelayNotConfigured {
		t.Fatalf("condition = %+v", cond)
	}
}

func TestReconcileLinkTargetMismatch(t *testing.T) {
	reconciler, _ := linkReconciler(t, gateway.Sandbox{}, nil)
	ws := linkWorkspace("another-devcontainer")

	reconciler.reconcileLink(context.Background(), ws, gateway.Sandbox{Name: "agent", Phase: "Ready"}, 1)

	cond := conditionAt(ws, joczboxv1alpha1.ConditionLinked)
	if cond == nil || cond.Reason != joczboxv1alpha1.ReasonLinkTargetMismatch {
		t.Fatalf("condition = %+v", cond)
	}
}

func TestReconcileLinkSuccess(t *testing.T) {
	target := gateway.Sandbox{Name: "jumpstarter-dev", Phase: "Ready", HostKeyFingerprint: testFingerprint}
	reconciler, writer := linkReconciler(t, target, nil)
	ws := linkWorkspace("jumpstarter-dev")

	reconciler.reconcileLink(context.Background(), ws, gateway.Sandbox{Name: "agent", Phase: "Ready"}, 1)

	cond := conditionAt(ws, joczboxv1alpha1.ConditionLinked)
	if cond == nil || cond.Status != metav1.ConditionTrue || cond.Reason != joczboxv1alpha1.ReasonLinked {
		t.Fatalf("condition = %+v", cond)
	}
	if ws.Status.Link == nil || ws.Status.Link.TargetSandbox != "jumpstarter-dev" ||
		ws.Status.Link.RelayEndpoint != testRelayEndpoint ||
		ws.Status.Link.HostKeyFingerprint != testFingerprint {
		t.Fatalf("status.link = %+v", ws.Status.Link)
	}
	if len(writer.Execs) == 0 {
		t.Fatal("expected SSH config and known_hosts writes")
	}
	var sawConfig, sawKnownHosts bool
	for _, exec := range writer.Execs {
		joined := strings.Join(exec.Command, " ")
		sawConfig = sawConfig || strings.Contains(joined, linkSSHConfigPath)
		sawKnownHosts = sawKnownHosts || strings.Contains(joined, linkKnownHostsPath)
	}
	if !sawConfig || !sawKnownHosts {
		t.Fatalf("missing writes: config=%v known_hosts=%v execs=%+v", sawConfig, sawKnownHosts, writer.Execs)
	}
}

func TestReconcileLinkFingerprintMismatch(t *testing.T) {
	target := gateway.Sandbox{Name: "jumpstarter-dev", Phase: "Ready", HostKeyFingerprint: "SHA256:other"}
	reconciler, _ := linkReconciler(t, target, nil)
	ws := linkWorkspace("jumpstarter-dev")

	reconciler.reconcileLink(context.Background(), ws, gateway.Sandbox{Name: "agent", Phase: "Ready"}, 1)

	cond := conditionAt(ws, joczboxv1alpha1.ConditionLinked)
	if cond == nil || cond.Status != metav1.ConditionFalse || cond.Reason != joczboxv1alpha1.ReasonLinkFailed {
		t.Fatalf("condition = %+v", cond)
	}
	if ws.Status.Link != nil {
		t.Fatal("a mismatched host key must not report a link")
	}
}

func TestReconcileLinkConvergedSkipsWrites(t *testing.T) {
	target := gateway.Sandbox{Name: "jumpstarter-dev", Phase: "Ready", HostKeyFingerprint: testFingerprint}
	reconciler, writer := linkReconciler(t, target, nil)
	ws := linkWorkspace("jumpstarter-dev")

	reconciler.reconcileLink(context.Background(), ws, gateway.Sandbox{Name: "agent", Phase: "Ready"}, 1)
	first := len(writer.Execs)
	reconciler.reconcileLink(context.Background(), ws, gateway.Sandbox{Name: "agent", Phase: "Ready"}, 1)

	if len(writer.Execs) != first {
		t.Fatalf("a converged link wrote again: first=%d now=%d", first, len(writer.Execs))
	}
}

func TestReconcileLinkGatewayError(t *testing.T) {
	reconciler, _ := linkReconciler(t, gateway.Sandbox{}, errors.New("gateway down"))
	ws := linkWorkspace("jumpstarter-dev")

	reconciler.reconcileLink(context.Background(), ws, gateway.Sandbox{Name: "agent", Phase: "Ready"}, 1)

	cond := conditionAt(ws, joczboxv1alpha1.ConditionLinked)
	if cond == nil || cond.Reason != joczboxv1alpha1.ReasonLinkFailed {
		t.Fatalf("condition = %+v", cond)
	}
}

func TestSSHConfig(t *testing.T) {
	cfg := sshConfig("relay.example", 2222)
	for _, want := range []string{
		"Host devcontainer",
		"HostName relay.example",
		"Port 2222",
		"User sandbox",
		"StrictHostKeyChecking yes",
		"UserKnownHostsFile /sandbox/.ssh/known_hosts",
		"GlobalKnownHostsFile /dev/null",
	} {
		if !strings.Contains(cfg, want) {
			t.Fatalf("ssh config missing %q:\n%s", want, cfg)
		}
	}
}

func TestSplitRelayEndpoint(t *testing.T) {
	host, port, err := splitRelayEndpoint("relay.example:2222")
	if err != nil || host != "relay.example" || port != 2222 {
		t.Fatalf("got %q %d %v", host, port, err)
	}
	for _, bad := range []string{"", "relay.example", "relay.example:0", "relay.example:70000"} {
		if _, _, err := splitRelayEndpoint(bad); err == nil {
			t.Fatalf("expected %q to be rejected", bad)
		}
	}
}
