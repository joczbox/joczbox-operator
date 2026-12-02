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

package publish

import (
	"context"
	"reflect"
	"strings"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	joczboxv1alpha1 "github.com/joczbox/joczbox-operator/api/v1alpha1"
)

// TestFakeRunnerImplementsRunner pins the interface the controller depends on.
func TestFakeRunnerImplementsRunner(t *testing.T) {
	var _ Runner = (*FakeRunner)(nil)
}

func publishWorkspace() *joczboxv1alpha1.Workspace {
	return &joczboxv1alpha1.Workspace{
		ObjectMeta: metav1.ObjectMeta{Name: "acme", Namespace: "joczbox", UID: "uid-1"},
	}
}

func TestBuildJobCarriesTheContract(t *testing.T) {
	job, err := BuildJob(publishWorkspace(), JobSpec{
		Name: "acme-publish-1", Repo: "repo-a", Branch: "task/x", Base: "main",
		Org: "github.com/acme", Owner: "acme", Sandbox: "acme", Workspace: "acme",
		Image: "img@sha256:abc", GatewayEndpoint: "grpcs://gw:443", RequestHash: "abc123",
		PushSandbox: "pub-abc123",
	})
	if err != nil {
		t.Fatalf("BuildJob: %v", err)
	}

	if job.Name != "acme-publish-1" || job.Namespace != "joczbox" {
		t.Fatalf("job identity = %s/%s", job.Namespace, job.Name)
	}
	if len(job.OwnerReferences) != 1 || job.OwnerReferences[0].Kind != "Workspace" || job.OwnerReferences[0].UID != "uid-1" {
		t.Fatalf("owner reference = %+v", job.OwnerReferences)
	}
	if job.Labels[LabelWorkspace] != "acme" || job.Labels[LabelPublishRequest] != "abc123" {
		t.Fatalf("labels = %v", job.Labels)
	}
	if job.Spec.BackoffLimit == nil || *job.Spec.BackoffLimit != 0 {
		t.Fatalf("backoffLimit = %v, want 0", job.Spec.BackoffLimit)
	}
	if job.Spec.ActiveDeadlineSeconds == nil || *job.Spec.ActiveDeadlineSeconds != DefaultDeadlineSeconds {
		t.Fatalf("deadline = %v", job.Spec.ActiveDeadlineSeconds)
	}
	if job.Spec.TTLSecondsAfterFinished == nil || *job.Spec.TTLSecondsAfterFinished != DefaultTTLSeconds {
		t.Fatalf("ttl = %v", job.Spec.TTLSecondsAfterFinished)
	}

	pod := job.Spec.Template.Spec
	if pod.ServiceAccountName != DefaultServiceAccount || pod.RestartPolicy != "Never" {
		t.Fatalf("pod = %+v", pod)
	}
	container := pod.Containers[0]
	if container.SecurityContext == nil || container.SecurityContext.ReadOnlyRootFilesystem == nil || !*container.SecurityContext.ReadOnlyRootFilesystem {
		t.Fatal("the publish container must run with a read-only root filesystem")
	}

	env := map[string]string{}
	sources := map[string]corev1Env{}
	for _, e := range container.Env {
		if e.ValueFrom != nil && e.ValueFrom.SecretKeyRef != nil {
			sources[e.Name] = corev1Env{secret: e.ValueFrom.SecretKeyRef.Name, key: e.ValueFrom.SecretKeyRef.Key}
			continue
		}
		env[e.Name] = e.Value
	}
	if env["REPO"] != "repo-a" || env["BRANCH"] != "task/x" || env["BASE"] != "main" || env["SANDBOX"] != "acme" {
		t.Fatalf("env = %v", env)
	}
	if env["OWNER"] != "acme" || env["FORGE_URL"] != DefaultForgeURL || env["FORGE_API_URL"] != DefaultForgeAPIURL {
		t.Fatalf("forge env = %v", env)
	}
	if _, ok := sources["PUSH_TOKEN"]; ok {
		t.Fatal("the gate Job must not receive a push token")
	}
	if env["PUSH_SANDBOX"] != "pub-abc123" || env["PUSH_TOKEN_SOURCE"] != "provider" {
		t.Fatalf("push sandbox env = %v", env)
	}
	if source := sources["OIDC_CLIENT_SECRET"]; source.secret != DefaultOIDCSecret || source.key != "client-secret" {
		t.Fatalf("OIDC source = %+v", source)
	}
	if len(container.Command) != 1 || container.Command[0] != DefaultCommand {
		t.Fatalf("command = %v", container.Command)
	}
}

type corev1Env struct {
	secret string
	key    string
}

func TestBuildJobRejectsIncompleteSpecs(t *testing.T) {
	cases := []JobSpec{
		{Repo: "r", Branch: "b", Image: "i"},
		{Name: "n", Branch: "b", Image: "i"},
		{Name: "n", Repo: "r", Image: "i"},
		{Name: "n", Repo: "r", Branch: "b"},
	}
	for _, spec := range cases {
		if _, err := BuildJob(publishWorkspace(), spec); err == nil {
			t.Fatalf("incomplete spec accepted: %+v", spec)
		}
	}
}

func TestResultCompleted(t *testing.T) {
	cases := []struct {
		name string
		in   Result
		want bool
	}{
		{"success", Result{Outcome: OutcomeSucceeded, Reason: ReasonNone, PRURL: "https://pr"}, true},
		{"no pr", Result{Outcome: OutcomeSucceeded, Reason: ReasonNone}, false},
		{"refused", Result{Outcome: OutcomeRefused, Reason: ReasonSecretDetected, PRURL: "https://pr"}, false},
		{"failed", Result{Outcome: OutcomeFailed, Reason: ReasonPushRejected}, false},
	}
	for _, tc := range cases {
		if got := tc.in.Completed(); got != tc.want {
			t.Fatalf("%s: Completed = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestFakeRunnerRecordsCalls(t *testing.T) {
	runner := &FakeRunner{Phase: PhaseRunning}
	ctx := context.Background()
	name, err := runner.Create(ctx, JobSpec{Name: "j1"})
	if err != nil || name != "j1" {
		t.Fatalf("Create = %q, %v", name, err)
	}
	if got, _ := runner.Status(ctx, "j1"); got != PhaseRunning {
		t.Fatalf("Status = %q", got)
	}
	if err := runner.Delete(ctx, "j1"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if !reflect.DeepEqual(runner.Created, []JobSpec{{Name: "j1"}}) || !reflect.DeepEqual(runner.Deleted, []string{"j1"}) {
		t.Fatalf("recorded = %+v / %+v", runner.Created, runner.Deleted)
	}
}

func TestBuildJobBoundsTheRequestLabel(t *testing.T) {
	job, err := BuildJob(publishWorkspace(), JobSpec{
		Name: "acme-publish-1", Repo: "repo-a", Branch: "task/x", Image: "img@sha256:abc",
		RequestHash: strings.Repeat("a", 64), PushSandbox: "pub-abc123",
	})
	if err != nil {
		t.Fatalf("BuildJob: %v", err)
	}
	if got := job.Labels[LabelPublishRequest]; len(got) > 63 || got == "" {
		t.Fatalf("request label = %q (len %d)", got, len(got))
	}
}

func TestBuildJobWithPushSandboxOmitsTheToken(t *testing.T) {
	job, err := BuildJob(publishWorkspace(), JobSpec{
		Name: "acme-publish-1", Repo: "repo-a", Branch: "task/x", Image: "img@sha256:abc",
		PushSandbox: "pub-abc123",
	})
	if err != nil {
		t.Fatalf("BuildJob: %v", err)
	}
	env := map[string]string{}
	for _, e := range job.Spec.Template.Spec.Containers[0].Env {
		if e.Name == "PUSH_TOKEN" {
			t.Fatal("the gate Job must not receive PUSH_TOKEN when a push sandbox is set")
		}
		if e.ValueFrom != nil {
			continue
		}
		env[e.Name] = e.Value
	}
	if env["PUSH_SANDBOX"] != "pub-abc123" || env["PUSH_TOKEN_SOURCE"] != "provider" {
		t.Fatalf("env = %v", env)
	}
}

func TestResultPrepared(t *testing.T) {
	if !(Result{Outcome: OutcomePrepared, Reason: ReasonPrepared}).Prepared() {
		t.Fatal("a prepared result was not recognised")
	}
	if (Result{Outcome: OutcomeSucceeded, Reason: ReasonNone}).Prepared() {
		t.Fatal("a completed result was mistaken for prepared")
	}
}

// TestBuildJobCarriesTheScope pins that the publish Job targets the
// installation's gateway scope, defaulting when none is configured.
func TestBuildJobCarriesTheScope(t *testing.T) {
	cases := map[string]struct{ configured, want string }{
		"configured": {"prod", "prod"},
		"default":    {"", "default"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			job, err := BuildJob(publishWorkspace(), JobSpec{
				Name: "acme-publish-1", Repo: "repo-a", Branch: "task/x", Base: "main",
				Org: "github.com/acme", Owner: "acme", Sandbox: "acme", Workspace: "acme",
				Image: "img@sha256:abc", GatewayEndpoint: "grpcs://gw:443",
				PushSandbox: "pub-abc123", RequestHash: "abc123",
				OpenShellWorkspace: tc.configured,
			})
			if err != nil {
				t.Fatalf("BuildJob: %v", err)
			}
			for _, e := range job.Spec.Template.Spec.Containers[0].Env {
				if e.Name == "OPENSHELL_WORKSPACE" {
					if e.Value != tc.want {
						t.Fatalf("OPENSHELL_WORKSPACE = %q, want %q", e.Value, tc.want)
					}
					return
				}
			}
			t.Fatal("OPENSHELL_WORKSPACE is missing from the Job environment")
		})
	}
}
