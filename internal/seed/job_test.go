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

package seed

import (
	"context"
	"encoding/json"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	joczboxv1alpha1 "github.com/joczbox/joczbox-operator/api/v1alpha1"
)

func TestFakeRunnerImplementsRunner(t *testing.T) {
	var _ Runner = (*FakeRunner)(nil)
}

func seedWorkspace() *joczboxv1alpha1.Workspace {
	return &joczboxv1alpha1.Workspace{
		ObjectMeta: metav1.ObjectMeta{Name: "acme", Namespace: "joczbox", UID: "uid-1"},
	}
}

func TestBuildJobCarriesTheContract(t *testing.T) {
	job, err := BuildJob(seedWorkspace(), JobSpec{
		Name: "acme-seed-1", Org: "github.com/acme", Sandbox: "acme", Workspace: "acme",
		Image: "img@sha256:abc", GatewayEndpoint: "grpcs://gw:443",
		Repos: []RepoSpec{{Name: "repo-a", Revision: "main", Dest: "/sandbox/src/github.com/acme/repo-a"}},
	})
	if err != nil {
		t.Fatalf("BuildJob: %v", err)
	}

	if len(job.OwnerReferences) != 1 || job.OwnerReferences[0].Kind != "Workspace" || job.OwnerReferences[0].UID != "uid-1" {
		t.Fatalf("owner reference = %+v", job.OwnerReferences)
	}
	if job.Spec.BackoffLimit == nil || *job.Spec.BackoffLimit != 0 {
		t.Fatalf("backoffLimit = %v", job.Spec.BackoffLimit)
	}

	container := job.Spec.Template.Spec.Containers[0]
	env := map[string]string{}
	oidc := map[string]string{}
	var readSource string
	var readOptional bool
	for _, e := range container.Env {
		if e.ValueFrom != nil && e.ValueFrom.SecretKeyRef != nil {
			oidc[e.Name] = e.ValueFrom.SecretKeyRef.Name + "/" + e.ValueFrom.SecretKeyRef.Key
			if e.Name == "FORGEJO_TOKEN" {
				readSource = oidc[e.Name]
				readOptional = e.ValueFrom.SecretKeyRef.Optional != nil && *e.ValueFrom.SecretKeyRef.Optional
			}
			continue
		}
		env[e.Name] = e.Value
	}
	if env["ORG"] != "github.com/acme" || env["SANDBOX"] != "acme" {
		t.Fatalf("env = %v", env)
	}
	if env["GATEWAY_NAME"] != DefaultGatewayName {
		t.Fatalf("GATEWAY_NAME = %q", env["GATEWAY_NAME"])
	}
	for envName, key := range map[string]string{
		"OIDC_ISSUER": "issuer", "OIDC_CLIENT_ID": "client-id",
		"OIDC_CLIENT_SECRET": "client-secret", "OIDC_AUDIENCE": "audience",
	} {
		if oidc[envName] != DefaultOIDCSecret+"/"+key {
			t.Fatalf("%s source = %q, want %s/%s", envName, oidc[envName], DefaultOIDCSecret, key)
		}
	}
	if _, ok := oidc["GH_TOKEN"]; ok {
		t.Fatal("the seed Job must not receive a forge write credential")
	}
	if readSource != DefaultReadSecret+"/FORGEJO_TOKEN" || !readOptional {
		t.Fatalf("read credential = %q optional=%v, want %s/FORGEJO_TOKEN optional", readSource, readOptional, DefaultReadSecret)
	}

	var repos []RepoSpec
	if err := json.Unmarshal([]byte(env["REPOS"]), &repos); err != nil {
		t.Fatalf("REPOS is not JSON: %v", err)
	}
	if len(repos) != 1 || repos[0].Name != "repo-a" || repos[0].Revision != "main" {
		t.Fatalf("repos = %+v", repos)
	}
}

func TestBuildJobRejectsIncompleteSpecs(t *testing.T) {
	cases := []JobSpec{
		{Org: "o", Image: "i", Repos: []RepoSpec{{Name: "r"}}},
		{Name: "n", Image: "i", Repos: []RepoSpec{{Name: "r"}}},
		{Name: "n", Org: "o", Repos: []RepoSpec{{Name: "r"}}},
		{Name: "n", Org: "o", Image: "i"},
	}
	for _, spec := range cases {
		if _, err := BuildJob(seedWorkspace(), spec); err == nil {
			t.Fatalf("incomplete spec accepted: %+v", spec)
		}
	}
}

func TestResultComplete(t *testing.T) {
	cases := []struct {
		name string
		in   Result
		want bool
	}{
		{"all seeded", Result{Repos: []RepoResult{{Result: RepoSeeded}, {Result: RepoSkipped}}}, true},
		{"one failed", Result{Repos: []RepoResult{{Result: RepoSeeded}, {Result: RepoFailed}}}, false},
		{"empty", Result{}, false},
	}
	for _, tc := range cases {
		if got := tc.in.Complete(); got != tc.want {
			t.Fatalf("%s: Complete = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestFakeRunnerRecordsCalls(t *testing.T) {
	runner := &FakeRunner{Phase: PhaseSucceeded}
	ctx := context.Background()
	name, err := runner.Create(ctx, JobSpec{Name: "j1"})
	if err != nil || name != "j1" {
		t.Fatalf("Create = %q, %v", name, err)
	}
	if got, _ := runner.Status(ctx, "j1"); got != PhaseSucceeded {
		t.Fatalf("Status = %q", got)
	}
	if err := runner.Delete(ctx, "j1"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if len(runner.Created) != 1 || len(runner.Deleted) != 1 {
		t.Fatalf("records = %+v / %+v", runner.Created, runner.Deleted)
	}
}

// TestBuildJobCarriesTheScope pins that a Job targets the installation's gateway
// scope, and the default when none is configured.
func TestBuildJobCarriesTheScope(t *testing.T) {
	cases := map[string]struct{ configured, want string }{
		"configured": {"prod", "prod"},
		"default":    {"", "default"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			job, err := BuildJob(seedWorkspace(), JobSpec{
				Name: "acme-seed-1", Org: "github.com/acme", Sandbox: "acme", Workspace: "acme",
				Image: "img@sha256:abc", GatewayEndpoint: "grpcs://gw:443",
				OpenShellWorkspace: tc.configured,
				Repos:              []RepoSpec{{Name: "repo-a", Dest: "/sandbox/src/github.com/acme/repo-a"}},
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
