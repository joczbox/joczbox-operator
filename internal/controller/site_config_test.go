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
	"testing"

	joczboxv1alpha1 "github.com/joczbox/joczbox-operator/api/v1alpha1"
)

func TestSiteConfigName(t *testing.T) {
	workspace := testWorkspace()
	if got := siteConfigName(workspace); got != SiteConfigMapDefault {
		t.Fatalf("siteConfigName() = %q, want %q", got, SiteConfigMapDefault)
	}
	workspace.Spec.SiteConfigMap = "  custom-site  "
	if got := siteConfigName(workspace); got != "custom-site" {
		t.Fatalf("siteConfigName() = %q, want custom-site (trimmed)", got)
	}
}

func TestLoadSiteConfigValid(t *testing.T) {
	workspace := testWorkspace()
	reconciler, _ := unitReconciler(t,
		siteConfigMap(testSiteConfig))

	cfg, err := reconciler.loadSiteConfig(context.Background(), workspace)
	if err != nil {
		t.Fatalf("loadSiteConfig() = %v", err)
	}
	if cfg.name != SiteConfigMapDefault {
		t.Fatalf("name = %q, want %q", cfg.name, SiteConfigMapDefault)
	}
	if cfg.resourceVersion == "" {
		t.Fatal("resourceVersion must be observed")
	}
	for key, want := range testSiteConfig {
		if got := cfg.values[key]; got != want {
			t.Fatalf("values[%q] = %q, want %q", key, got, want)
		}
	}
	if len(cfg.values) != len(testSiteConfig) {
		t.Fatalf("values = %v, want exactly the whitelisted keys", cfg.values)
	}
}

func TestLoadSiteConfigMissing(t *testing.T) {
	workspace := testWorkspace()
	reconciler, _ := unitReconciler(t)

	_, err := reconciler.loadSiteConfig(context.Background(), workspace)
	conditionErr, ok := AsConditionError(err)
	if !ok {
		t.Fatalf("error = %v, want a condition error", err)
	}
	if got := conditionErr.ConditionReason(); got != joczboxv1alpha1.ReasonSiteConfigMissing {
		t.Fatalf("reason = %q, want %q", got, joczboxv1alpha1.ReasonSiteConfigMissing)
	}
	var validation *ValidationError
	if !errors.As(err, &validation) {
		t.Fatal("a missing site ConfigMap must be terminal for the generation")
	}
}

func TestLoadSiteConfigOverrideNameMissing(t *testing.T) {
	workspace := testWorkspace()
	workspace.Spec.SiteConfigMap = "no-such-site"
	reconciler, _ := unitReconciler(t,
		siteConfigMap(testSiteConfig))

	_, err := reconciler.loadSiteConfig(context.Background(), workspace)
	conditionErr, ok := AsConditionError(err)
	if !ok {
		t.Fatalf("error = %v, want a condition error", err)
	}
	if got := conditionErr.ConditionReason(); got != joczboxv1alpha1.ReasonSiteConfigMissing {
		t.Fatalf("reason = %q, want %q", got, joczboxv1alpha1.ReasonSiteConfigMissing)
	}
}

func TestLoadSiteConfigInvalidValues(t *testing.T) {
	cases := []struct {
		name string
		data map[string]string
	}{
		{name: "empty value", data: map[string]string{"HOSTED_MODEL": ""}},
		{name: "whitespace-only value", data: map[string]string{"HOSTED_MODEL": "   "}},
		{name: "cr in value", data: map[string]string{"OPENCODE_LLM_MODEL": "a\rb"}},
		{name: "lf in value", data: map[string]string{"OPENCODE_LLM_MODEL": "a\nb"}},
		{name: "embedded crlf in value", data: map[string]string{"HOSTED_LLM_BASE_URL_SITE": "https://a\r\nb/v1"}},
		{name: "embedded newline in url", data: map[string]string{"DEWEY_EMBEDDING_MODEL": "model\nname"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			workspace := testWorkspace()
			reconciler, _ := unitReconciler(t,
				siteConfigMap(tc.data))

			_, err := reconciler.loadSiteConfig(context.Background(), workspace)
			conditionErr, ok := AsConditionError(err)
			if !ok {
				t.Fatalf("error = %v, want a condition error", err)
			}
			if got := conditionErr.ConditionReason(); got != joczboxv1alpha1.ReasonSiteConfigInvalid {
				t.Fatalf("reason = %q, want %q", got, joczboxv1alpha1.ReasonSiteConfigInvalid)
			}
			var validation *ValidationError
			if !errors.As(err, &validation) {
				t.Fatal("a CRLF/empty value must be terminal for the generation")
			}
		})
	}
}

func TestLoadSiteConfigUnknownKeysIgnored(t *testing.T) {
	workspace := testWorkspace()
	reconciler, _ := unitReconciler(t,
		siteConfigMap(map[string]string{
			"HOSTED_MODEL":   "hosted/x",
			"GH_TOKEN":       "secret-not-to-leak",
			"PASSWORD":       "hunter2",
			"SOMETHING_ELSE": "extra",
		}),
	)

	cfg, err := reconciler.loadSiteConfig(context.Background(), workspace)
	if err != nil {
		t.Fatalf("loadSiteConfig() = %v", err)
	}
	for _, forbidden := range []string{"GH_TOKEN", "PASSWORD", "SOMETHING_ELSE"} {
		if _, ok := cfg.values[forbidden]; ok {
			t.Fatalf("non-whitelisted key %q was injected", forbidden)
		}
	}
	if got := cfg.values["HOSTED_MODEL"]; got != "hosted/x" {
		t.Fatalf("HOSTED_MODEL = %q, want hosted/x", got)
	}
}

func TestMergeSiteEnvironmentOperatorValuesWin(t *testing.T) {
	site := map[string]string{"JOCZBOX_INFERENCE": "local", "HOSTED_MODEL": "site"}
	operator := map[string]string{"JOCZBOX_INFERENCE": "remote", "HOSTED_MODEL": "operator"}

	merged := mergeSiteEnvironment(site, operator)
	if got := merged["JOCZBOX_INFERENCE"]; got != "remote" {
		t.Fatalf("JOCZBOX_INFERENCE = %q, want remote (operator wins)", got)
	}
	if got := merged["HOSTED_MODEL"]; got != "operator" {
		t.Fatalf("HOSTED_MODEL = %q, want operator (operator wins)", got)
	}
}

func TestMergeSiteEnvironmentSiteOnly(t *testing.T) {
	merged := mergeSiteEnvironment(testSiteConfig, map[string]string{})
	for key, want := range testSiteConfig {
		if got := merged[key]; got != want {
			t.Fatalf("merged[%q] = %q, want %q", key, got, want)
		}
	}
}

func TestMergeSiteEnvironmentEmpty(t *testing.T) {
	merged := mergeSiteEnvironment(nil, nil)
	if len(merged) != 0 {
		t.Fatalf("merged = %v, want empty map", merged)
	}
}

func TestSiteConfigStatusNilOnEmpty(t *testing.T) {
	if got := siteConfigStatus(siteConfig{}); got != nil {
		t.Fatalf("siteConfigStatus(siteConfig{}) = %+v, want nil", got)
	}
}

func TestSiteConfigStatusProjectsNameAndResourceVersion(t *testing.T) {
	got := siteConfigStatus(siteConfig{name: "joczbox-site", resourceVersion: "207570255"})
	if got == nil || got.Name != "joczbox-site" || got.ResourceVersion != "207570255" {
		t.Fatalf("siteConfigStatus = %+v, want name joczbox-site resourceVersion 207570255", got)
	}
}
