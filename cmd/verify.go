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
	"context"
	"flag"
	"fmt"
	"os"
	"time"

	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	joczboxv1alpha1 "github.com/joczbox/joczbox-operator/api/v1alpha1"
	"github.com/joczbox/joczbox-operator/internal/wiring"
)

// runVerify is the bootstrap drift check. It performs exactly the reads the
// reconciler performs, in the same order, and exits non-zero on the first
// failure — so a realm rebuild, a revoked service account, a lost role binding
// or a missing workspace membership is visible without any admin credential.
//
// It deliberately reuses wiring.Build: a drift check that reimplements the
// connection could pass while the operator fails.
//
// Exit codes: 0 verified, 1 verification failed, 2 usage.
func runVerify(args []string) int {
	flags := flag.NewFlagSet("verify", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)

	var (
		namespace        string
		credentialSecret string
		hypershellURL    string
		gatewayName      string
		timeout          time.Duration
		all              bool
		workspace        string
		checkHost        bool
	)
	flags.StringVar(&namespace, "namespace", operatorNamespace(), "Namespace holding the credential Secret.")
	flags.StringVar(&credentialSecret, "credential-secret", "joczbox/joczbox-operator-oidc",
		"Secret with the platform and gateway grants, as namespace/name.")
	flags.StringVar(&hypershellURL, "hypershell-url", os.Getenv("JOCZBOX_HYPERSHELL_URL"),
		"Platform API base URL.")
	flags.StringVar(&gatewayName, "gateway-name", os.Getenv("JOCZBOX_GATEWAY"),
		"Platform Gateway name (or namespace) to resolve.")
	flags.DurationVar(&timeout, "timeout", 30*time.Second, "Overall deadline.")
	flags.BoolVar(&all, "all", true, "Check every workspace in the namespace.")
	flags.StringVar(&workspace, "workspace", "", "Check one workspace instead of all.")
	flags.BoolVar(&checkHost, "check-host", false,
		"Probe each public route host (adds an ingress dependency to the check).")

	if err := flags.Parse(args); err != nil {
		return 2
	}

	ref := verifyRef(credentialSecret, namespace)
	if hypershellURL == "" || gatewayName == "" {
		fmt.Fprintln(os.Stderr, "verify: --hypershell-url and --gateway-name are required")
		return 2
	}

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	reader, err := verifyReader()
	if err != nil {
		fmt.Fprintf(os.Stderr, "verify: kubernetes client: %v\n", err)
		return 1
	}

	adapters, err := wiring.Build(ctx, reader, wiring.Config{
		HypershellURL: hypershellURL,
		CredentialRef: ref,
		GatewayName:   gatewayName,
		Timeout:       timeout,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "verify: platform discovery or credential: %v\n", err)
		return 1
	}

	// The gateway grant is checked with the read the reconciler needs first.
	sandboxes, err := adapters.Gateway.ListSandboxes(ctx)
	if err != nil {
		fmt.Fprintf(os.Stderr, "verify: gateway read: %v\n", err)
		return 1
	}

	// Discovery already resolved exactly one record inside Build; resolve once
	// more so the report names it and an ambiguous match fails here too.
	record, err := adapters.Discovery.FindGateway(ctx, gatewayName)
	if err != nil {
		fmt.Fprintf(os.Stderr, "verify: gateway record: %v\n", err)
		return 1
	}

	fmt.Printf("verify: ok gateway=%s namespace=%s endpoint=%s address=%s sandboxes=%d\n",
		record.Name, record.Namespace, record.Endpoint, record.Address, len(sandboxes))

	reports := verifyWorkspaces(ctx, reader, adapters.Gateway, namespace, verifyChecks{
		all:       all,
		workspace: workspace,
		checkHost: checkHost,
	})
	failures, warnings := 0, 0
	for _, report := range reports {
		name := report.name
		if name == "" {
			name = "<selection>"
		}
		if report.summary != "" {
			fmt.Printf("verify: workspace %s: %s\n", name, report.summary)
		}
		for _, message := range report.warnings {
			warnings++
			fmt.Printf("verify: warning workspace=%s: %s\n", name, message)
		}
		for _, message := range report.failures {
			failures++
			fmt.Printf("verify: FAIL workspace=%s: %s\n", name, message)
		}
	}
	fmt.Printf("verify: %d workspace(s), %d failure(s), %d warning(s)\n",
		len(reports), failures, warnings)
	if failures > 0 {
		return 1
	}
	return 0
}

// verifyReader builds an uncached client. The check runs outside a manager, so
// there is no cache to start.
func verifyReader() (client.Reader, error) {
	cfg, err := ctrl.GetConfig()
	if err != nil {
		return nil, err
	}
	scheme := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(scheme); err != nil {
		return nil, err
	}
	if err := joczboxv1alpha1.AddToScheme(scheme); err != nil {
		return nil, err
	}
	return client.New(cfg, client.Options{Scheme: scheme})
}

// verifyRef resolves --credential-secret, defaulting the namespace to the
// operator's own.
func verifyRef(credentialSecret, namespace string) types.NamespacedName {
	ref := parseNamespacedName(credentialSecret)
	if ref.Namespace == "" {
		ref.Namespace = namespace
	}
	return ref
}
