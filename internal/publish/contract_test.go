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
	"encoding/json"
	"testing"
	"time"
)

// TestResultSchema pins the joczbox.publish/v1 contract: the fields the
// operator and the guardrails rely on are always present.
func TestResultSchema(t *testing.T) {
	payload, err := json.Marshal(Result{
		Schema: Schema, Repo: "repo-a", Branch: "task/x", Base: "main",
		Outcome: OutcomeSucceeded, Reason: ReasonNone,
		PRURL: "https://forgejo.example/pr/1", Commit: "deadbeef", FilesChanged: 2,
		FinishedAt: time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(payload, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	for _, key := range []string{"schema", "repo", "branch", "base", "outcome", "reason", "finishedAt"} {
		if _, ok := decoded[key]; !ok {
			t.Fatalf("required field %q is missing from %s", key, payload)
		}
	}
	if decoded["schema"] != Schema {
		t.Fatalf("schema = %v, want %s", decoded["schema"], Schema)
	}
}

func TestAPIURL(t *testing.T) {
	cases := map[string]string{
		"https://forgejo.example.com/forgejo": "https://forgejo.example.com/api/v1",
		"https://forgejo.example":                    "https://forgejo.example/api/v1",
		"https://forgejo.example/":                   "https://forgejo.example/api/v1",
		"":                                           DefaultForgeAPIURL,
		"not a url":                                  DefaultForgeAPIURL,
	}
	for in, want := range cases {
		if got := APIURL(in); got != want {
			t.Fatalf("APIURL(%q) = %q, want %q", in, got, want)
		}
	}
}
