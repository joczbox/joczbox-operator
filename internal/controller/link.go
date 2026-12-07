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
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"strconv"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	joczboxv1alpha1 "github.com/joczbox/joczbox-operator/api/v1alpha1"
	"github.com/joczbox/joczbox-operator/internal/gateway"
)

const (
	// linkHostAlias is the stable SSH host alias the agent uses.
	linkHostAlias = "devcontainer"
	// linkUser is the target sandbox's user.
	linkUser = "sandbox"
	// linkSSHConfigPath is the agent-side SSH config.
	linkSSHConfigPath = "/sandbox/.ssh/config"
	// linkKnownHostsPath is the agent-side pinned host key file.
	linkKnownHostsPath = "/sandbox/.ssh/known_hosts"
)

// reconcileLink maintains the devcontainer SSH link. It reports on the Linked
// condition only and never blocks the rest of the reconcile: a link failure
// leaves the agent sandbox and its other features untouched.
func (r *WorkspaceReconciler) reconcileLink(ctx context.Context, workspace *joczboxv1alpha1.Workspace, sandbox gateway.Sandbox, generation int64) {
	target := strings.TrimSpace(workspace.Spec.Devcontainer.Name)
	if target == "" {
		if workspace.Status.Link == nil {
			RemoveCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionLinked)
			return
		}
		// Keep the recorded link until the files are actually gone, so a failed
		// cleanup is retried on the next pass instead of being forgotten.
		if err := r.clearLinkFiles(ctx, sandbox); err != nil {
			setLinkCondition(workspace, generation, metav1.ConditionFalse,
				joczboxv1alpha1.ReasonLinkFailed,
				fmt.Sprintf("remove the agent SSH configuration: %v", err))
			return
		}
		workspace.Status.Link = nil
		RemoveCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionLinked)
		return
	}

	if r.writerAdapter() == nil {
		setLinkCondition(workspace, generation, metav1.ConditionFalse,
			joczboxv1alpha1.ReasonWritesDisabled, "writes are disabled; the devcontainer link cannot be configured")
		return
	}
	if r.DevcontainerRelayEndpoint == "" {
		setLinkCondition(workspace, generation, metav1.ConditionFalse,
			joczboxv1alpha1.ReasonLinkRelayNotConfigured, "no devcontainer SSH relay is configured")
		return
	}
	if r.DevcontainerRelayTarget != "" && target != r.DevcontainerRelayTarget {
		setLinkCondition(workspace, generation, metav1.ConditionFalse,
			joczboxv1alpha1.ReasonLinkTargetMismatch,
			fmt.Sprintf("the relay targets %q, not %q", r.DevcontainerRelayTarget, target))
		return
	}
	if sandbox.Phase != "Ready" {
		setLinkCondition(workspace, generation, metav1.ConditionFalse,
			joczboxv1alpha1.ReasonLinkAgentNotReady, "the agent sandbox is not ready")
		return
	}

	gw, _ := r.adapters()
	if gw == nil {
		setLinkCondition(workspace, generation, metav1.ConditionFalse,
			joczboxv1alpha1.ReasonGatewayUnreachable, "no gateway client is configured")
		return
	}

	targetSandbox, err := gw.GetSandbox(ctx, target)
	if err != nil {
		reason := joczboxv1alpha1.ReasonLinkFailed
		message := fmt.Sprintf("read devcontainer sandbox %q: %v", target, err)
		if errors.Is(err, gateway.ErrNotFound) {
			reason = joczboxv1alpha1.ReasonLinkTargetMissing
			message = fmt.Sprintf("devcontainer sandbox %q was not found in this scope", target)
		}
		setLinkCondition(workspace, generation, metav1.ConditionFalse, reason, message)
		return
	}
	if targetSandbox.Phase != "Ready" {
		setLinkCondition(workspace, generation, metav1.ConditionFalse,
			joczboxv1alpha1.ReasonLinkTargetNotReady,
			fmt.Sprintf("devcontainer sandbox %q is not ready", target))
		return
	}

	host, port, err := splitRelayEndpoint(r.DevcontainerRelayEndpoint)
	if err != nil {
		setLinkCondition(workspace, generation, metav1.ConditionFalse,
			joczboxv1alpha1.ReasonLinkRelayNotConfigured, err.Error())
		return
	}

	// A converged link with the same target, endpoint and host key needs no
	// write. An empty fingerprint means the runtime cannot report one, so the
	// key is re-scanned on every pass.
	if linkConverged(workspace, target, r.DevcontainerRelayEndpoint, targetSandbox.HostKeyFingerprint) {
		return
	}

	knownHosts, err := r.scanHostKey(ctx, sandbox.Name, host, port, targetSandbox.HostKeyFingerprint)
	if err != nil {
		setLinkCondition(workspace, generation, metav1.ConditionFalse,
			joczboxv1alpha1.ReasonLinkFailed, err.Error())
		return
	}
	if err := r.writeLinkFiles(ctx, sandbox.Name, sshConfig(host, port), knownHosts); err != nil {
		setLinkCondition(workspace, generation, metav1.ConditionFalse,
			joczboxv1alpha1.ReasonLinkFailed, fmt.Sprintf("write the agent SSH configuration: %v", err))
		return
	}

	workspace.Status.Link = &joczboxv1alpha1.LinkStatus{
		TargetSandbox:      target,
		RelayEndpoint:      r.DevcontainerRelayEndpoint,
		HostKeyFingerprint: targetSandbox.HostKeyFingerprint,
	}
	setLinkCondition(workspace, generation, metav1.ConditionTrue,
		joczboxv1alpha1.ReasonLinked,
		fmt.Sprintf("ssh %s is ready for devcontainer sandbox %q", linkHostAlias, target))
}

// linkConverged reports whether the stored link already matches the desired one
// and is healthy.
func linkConverged(workspace *joczboxv1alpha1.Workspace, target, endpoint, fingerprint string) bool {
	link := workspace.Status.Link
	if link == nil || fingerprint == "" {
		return false
	}
	return link.TargetSandbox == target &&
		link.RelayEndpoint == endpoint &&
		link.HostKeyFingerprint == fingerprint &&
		ConditionTrue(workspace.Status.Conditions, joczboxv1alpha1.ConditionLinked)
}

// scanHostKey reads the target's public host key through the relay and, when
// the gateway reports a fingerprint, verifies that the scanned key matches it.
//
// It uses an `ssh` session with accept-new rather than `ssh-keyscan`: the
// sandbox policy allows `/usr/bin/ssh` to the relay, while `ssh-keyscan` is
// refused by the runtime even when listed. The first-use key is immediately
// checked against the gateway fingerprint, so the pin is not weakened.
func (r *WorkspaceReconciler) scanHostKey(ctx context.Context, agent, host string, port int, fingerprint string) (string, error) {
	writer := r.writerAdapter()
	temp := "/tmp/joczbox-link-known-hosts"
	command := fmt.Sprintf(
		"rm -f %s && ssh -o StrictHostKeyChecking=accept-new -o UserKnownHostsFile=%s "+
			"-o GlobalKnownHostsFile=/dev/null -o BatchMode=yes -o ConnectTimeout=10 "+
			"-p %d %s@%s true >/dev/null 2>&1; cat %s",
		temp, temp, port, linkUser, shellQuote(host), temp)
	out, err := writer.Exec(ctx, agent, []string{"sh", "-c", command})
	if err != nil {
		return "", fmt.Errorf("scan the devcontainer host key: %w", err)
	}
	line := firstNonEmptyLine(out)
	if line == "" {
		return "", fmt.Errorf("ssh returned no host key for %s:%d", host, port)
	}
	if fingerprint != "" {
		encoded := base64.StdEncoding.EncodeToString([]byte(line + "\n"))
		check, err := writer.Exec(ctx, agent, []string{"sh", "-c",
			fmt.Sprintf("printf '%%s' '%s' | base64 -d | ssh-keygen -lf /dev/stdin 2>/dev/null", encoded)})
		if err != nil {
			return "", fmt.Errorf("verify the devcontainer host key: %w", err)
		}
		if !strings.Contains(check, fingerprint) {
			return "", fmt.Errorf("host key %q does not match the gateway fingerprint %q",
				strings.TrimSpace(check), fingerprint)
		}
	}
	return line + "\n", nil
}

// writeLinkFiles writes the SSH config and known_hosts into the agent sandbox
// through the gateway. No Kubernetes exec or volume mount is needed.
//
// OpenSSH expands ~ from the passwd entry, not $HOME, and an OpenShift
// arbitrary UID usually has a home different from $HOME. The operator writes
// the config to both /sandbox/.ssh (for tools that use $HOME) and the passwd
// home (for ssh itself); the known_hosts path in the config is absolute.
func (r *WorkspaceReconciler) writeLinkFiles(ctx context.Context, agent, config, knownHosts string) error {
	home := r.agentHome(ctx, agent)
	dirs := []string{filepath.Dir(linkSSHConfigPath)}
	if home != "" && home != "/sandbox" {
		dirs = append(dirs, filepath.Join(home, ".ssh"))
	}
	for _, dir := range dirs {
		if _, err := r.writerAdapter().Exec(ctx, agent, []string{"sh", "-c",
			fmt.Sprintf("mkdir -p %s && chmod 700 %s", shellQuote(dir), shellQuote(dir))}); err != nil {
			return err
		}
	}
	if err := r.writeAgentFile(ctx, agent, linkKnownHostsPath, knownHosts); err != nil {
		return err
	}
	for _, dir := range dirs {
		if err := r.writeAgentFile(ctx, agent, filepath.Join(dir, "config"), config); err != nil {
			return err
		}
	}
	return nil
}

// agentHome returns the passwd home OpenSSH uses for ~, or "" when it cannot be
// read.
func (r *WorkspaceReconciler) agentHome(ctx context.Context, agent string) string {
	out, err := r.writerAdapter().Exec(ctx, agent, []string{"sh", "-c",
		`getent passwd "$(id -u)" 2>/dev/null | cut -d: -f6`})
	if err != nil {
		return ""
	}
	home := strings.TrimSpace(out)
	if home == "" || home == "/" {
		return ""
	}
	return home
}

func (r *WorkspaceReconciler) writeAgentFile(ctx context.Context, agent, remotePath, content string) error {
	encoded := base64.StdEncoding.EncodeToString([]byte(content))
	_, err := r.writerAdapter().Exec(ctx, agent, []string{"sh", "-c",
		fmt.Sprintf("printf '%%s' '%s' | base64 -d > %s && chmod 600 %s",
			encoded, shellQuote(remotePath), shellQuote(remotePath))})
	return err
}

// clearLinkFiles removes the agent-side configuration. It is best effort: the
// sandbox may already be gone during deletion.
func (r *WorkspaceReconciler) clearLinkFiles(ctx context.Context, sandbox gateway.Sandbox) error {
	writer := r.writerAdapter()
	if writer == nil {
		return fmt.Errorf("writes are disabled")
	}
	if sandbox.Phase != "Ready" {
		return fmt.Errorf("agent sandbox %q is not ready", sandbox.Name)
	}
	files := []string{linkSSHConfigPath, linkKnownHostsPath}
	if home := r.agentHome(ctx, sandbox.Name); home != "" && home != "/sandbox" {
		files = append(files, filepath.Join(home, ".ssh", "config"))
	}
	quoted := make([]string, 0, len(files))
	for _, file := range files {
		quoted = append(quoted, shellQuote(file))
	}
	_, err := writer.Exec(ctx, sandbox.Name, []string{"sh", "-c", "rm -f " + strings.Join(quoted, " ")})
	return err
}

func setLinkCondition(workspace *joczboxv1alpha1.Workspace, generation int64, status metav1.ConditionStatus, reason, message string) {
	SetCondition(&workspace.Status.Conditions, joczboxv1alpha1.ConditionLinked, status, reason, message, generation)
}

// splitRelayEndpoint parses the operator's host:port relay endpoint.
func splitRelayEndpoint(endpoint string) (string, int, error) {
	host, portText, err := net.SplitHostPort(endpoint)
	if err != nil {
		return "", 0, fmt.Errorf("devcontainer relay endpoint %q is not host:port", endpoint)
	}
	if host == "" {
		return "", 0, fmt.Errorf("devcontainer relay endpoint %q has no host", endpoint)
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 {
		return "", 0, fmt.Errorf("devcontainer relay endpoint %q has an invalid port", endpoint)
	}
	return host, port, nil
}

func sshConfig(host string, port int) string {
	return fmt.Sprintf(`Host %s
    HostName %s
    Port %d
    User %s
    StrictHostKeyChecking yes
    UserKnownHostsFile %s
    GlobalKnownHostsFile /dev/null
    HostKeyAlgorithms ssh-ed25519
    LogLevel ERROR
    ServerAliveInterval 15
    ServerAliveCountMax 3
`, linkHostAlias, host, port, linkUser, linkKnownHostsPath)
}

func firstNonEmptyLine(value string) string {
	for _, line := range strings.Split(value, "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" && !strings.HasPrefix(trimmed, "#") {
			return trimmed
		}
	}
	return ""
}

// shellQuote wraps a value for /bin/sh.
func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}
