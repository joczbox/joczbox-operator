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
	"crypto/tls"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	// Import all Kubernetes client auth plugins (e.g. Azure, GCP, OIDC, etc.)
	// to ensure that exec-entrypoint and run can make use of them.
	_ "k8s.io/client-go/plugin/pkg/client/auth"

	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	"k8s.io/apimachinery/pkg/util/validation"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
	"sigs.k8s.io/controller-runtime/pkg/metrics/filters"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"
	"sigs.k8s.io/controller-runtime/pkg/webhook"

	joczboxv1alpha1 "github.com/joczbox/joczbox-operator/api/v1alpha1"
	"github.com/joczbox/joczbox-operator/internal/controller"
	"github.com/joczbox/joczbox-operator/internal/wiring"
	// +kubebuilder:scaffold:imports
)

var (
	scheme   = runtime.NewScheme()
	setupLog = ctrl.Log.WithName("setup")
)

func init() {
	utilruntime.Must(clientgoscheme.AddToScheme(scheme))

	utilruntime.Must(joczboxv1alpha1.AddToScheme(scheme))
	// +kubebuilder:scaffold:scheme
}

// nolint:gocyclo
func main() {
	// `manager verify` is the bootstrap drift check; it shares the binary and
	// the same wiring as the reconciler.
	if len(os.Args) > 1 && os.Args[1] == "verify" {
		os.Exit(runVerify(os.Args[2:]))
	}

	var metricsAddr string
	var metricsCertPath, metricsCertName, metricsCertKey string
	var webhookCertPath, webhookCertName, webhookCertKey string
	var webhookPort int
	var enableLeaderElection bool
	var probeAddr string
	var secureMetrics bool
	var enableHTTP2 bool
	var tlsOpts []func(*tls.Config)
	flag.StringVar(&metricsAddr, "metrics-bind-address", "0", "The address the metrics endpoint binds to. "+
		"Use :8443 for HTTPS or :8080 for HTTP, or leave as 0 to disable the metrics service.")
	flag.StringVar(&probeAddr, "health-probe-bind-address", ":8081", "The address the probe endpoint binds to.")
	flag.BoolVar(&enableLeaderElection, "leader-elect", false,
		"Enable leader election for controller manager. "+
			"Enabling this will ensure there is only one active controller manager.")
	flag.BoolVar(&secureMetrics, "metrics-secure", false,
		"Serve metrics over HTTPS with authn/authz. Requires cluster-scoped TokenReview and "+
			"SubjectAccessReview permissions, which the single-namespace model does not grant; "+
			"the shipped deployment keeps this false and uses plain HTTP on the pod network.")
	flag.StringVar(&webhookCertPath, "webhook-cert-path", "", "The directory that contains the webhook certificate.")
	flag.StringVar(&webhookCertName, "webhook-cert-name", "tls.crt", "The name of the webhook certificate file.")
	flag.StringVar(&webhookCertKey, "webhook-cert-key", "tls.key", "The name of the webhook key file.")
	flag.IntVar(&webhookPort, "webhook-port", 9443, "Port the webhook server listens on. "+
		"Defaults to 9443. Set -1 to disable the webhook server.")
	flag.StringVar(&metricsCertPath, "metrics-cert-path", "",
		"The directory that contains the metrics server certificate.")
	flag.StringVar(&metricsCertName, "metrics-cert-name", "tls.crt", "The name of the metrics server certificate file.")
	flag.StringVar(&metricsCertKey, "metrics-cert-key", "tls.key", "The name of the metrics server key file.")
	flag.BoolVar(&enableHTTP2, "enable-http2", false,
		"If set, HTTP/2 will be enabled for the metrics and webhook servers")
	var resync time.Duration
	var hypershellURL, credentialSecret, gatewayName string
	flag.DurationVar(&resync, "resync", 60*time.Second,
		"Periodic requeue for remote state.")
	flag.StringVar(&hypershellURL, "hypershell-url", "",
		"Platform API base URL (empty disables external adapters).")
	flag.StringVar(&credentialSecret, "credential-secret", "joczbox/joczbox-operator-oidc",
		"Secret holding the platform OIDC credential, as namespace/name.")
	flag.StringVar(&gatewayName, "gateway-name", os.Getenv("JOCZBOX_GATEWAY"),
		"Platform Gateway name (or namespace) that hosts the workspace.")
	var namespace string
	flag.StringVar(&namespace, "namespace", operatorNamespace(),
		"The single namespace this operator is contained to (default $POD_NAMESPACE, else joczbox).")
	var writes writeFlags
	bindWriteFlags(flag.CommandLine, &writes)
	opts := zap.Options{
		Development: true,
	}
	opts.BindFlags(flag.CommandLine)
	flag.Parse()

	if err := normalizeAndValidateWriteFlags(&writes); err != nil {
		setupLog.Error(err, "invalid write flags")
		os.Exit(1)
	}
	if v := writes.RequireInference; v != "" && v != string(joczboxv1alpha1.InferenceLocal) && v != string(joczboxv1alpha1.InferenceRemote) {
		setupLog.Error(nil, "invalid --require-inference; use local, remote, or leave empty", "value", v)
		os.Exit(1)
	}

	ctrl.SetLogger(zap.New(zap.UseFlagOptions(&opts)))

	// if the enable-http2 flag is false (the default), http/2 should be disabled
	// due to its vulnerabilities. More specifically, disabling http/2 will
	// prevent from being vulnerable to the HTTP/2 Stream Cancellation and
	// Rapid Reset CVEs. For more information see:
	// - https://github.com/advisories/GHSA-qppj-fm5r-hxr3
	// - https://github.com/advisories/GHSA-4374-p667-p6c8
	disableHTTP2 := func(c *tls.Config) {
		setupLog.Info("Disabling HTTP/2")
		c.NextProtos = []string{"http/1.1"}
	}

	if !enableHTTP2 {
		tlsOpts = append(tlsOpts, disableHTTP2)
	}

	// Initial webhook TLS options
	webhookTLSOpts := tlsOpts
	webhookServerOptions := webhook.Options{
		TLSOpts: webhookTLSOpts,
		Port:    webhookPort,
	}

	if len(webhookCertPath) > 0 {
		setupLog.Info("Initializing webhook certificate watcher using provided certificates",
			"webhook-cert-path", webhookCertPath, "webhook-cert-name", webhookCertName, "webhook-cert-key", webhookCertKey)

		webhookServerOptions.CertDir = webhookCertPath
		webhookServerOptions.CertName = webhookCertName
		webhookServerOptions.KeyName = webhookCertKey
	}

	webhookServer := webhook.NewServer(webhookServerOptions)

	// Metrics endpoint is enabled in 'config/default/kustomization.yaml'. The Metrics options configure the server.
	// More info:
	// - https://pkg.go.dev/sigs.k8s.io/controller-runtime@v0.25.0/pkg/metrics/server
	// - https://book.kubebuilder.io/reference/metrics.html
	metricsServerOptions := metricsserver.Options{
		BindAddress:   metricsAddr,
		SecureServing: secureMetrics,
		TLSOpts:       tlsOpts,
	}

	if secureMetrics {
		// FilterProvider is used to protect the metrics endpoint with authn/authz.
		// These configurations ensure that only authorized users and service accounts
		// can access the metrics endpoint. The RBAC are configured in 'config/rbac/kustomization.yaml'. More info:
		// https://pkg.go.dev/sigs.k8s.io/controller-runtime@v0.25.0/pkg/metrics/filters#WithAuthenticationAndAuthorization
		metricsServerOptions.FilterProvider = filters.WithAuthenticationAndAuthorization
	}

	// If the certificate is not specified, controller-runtime will automatically
	// generate self-signed certificates for the metrics server. While convenient for development and testing,
	// this setup is not recommended for production.
	//
	// TODO(user): If you enable certManager, uncomment the following lines:
	// - [METRICS-WITH-CERTS] at config/default/kustomization.yaml to generate and use certificates
	// managed by cert-manager for the metrics server.
	// - [PROMETHEUS-WITH-CERTS] at config/prometheus/kustomization.yaml for TLS certification.
	if len(metricsCertPath) > 0 {
		setupLog.Info("Initializing metrics certificate watcher using provided certificates",
			"metrics-cert-path", metricsCertPath, "metrics-cert-name", metricsCertName, "metrics-cert-key", metricsCertKey)

		metricsServerOptions.CertDir = metricsCertPath
		metricsServerOptions.CertName = metricsCertName
		metricsServerOptions.KeyName = metricsCertKey
	}

	mgr, err := ctrl.NewManager(ctrl.GetConfigOrDie(), ctrl.Options{
		Scheme:                 scheme,
		Metrics:                metricsServerOptions,
		WebhookServer:          webhookServer,
		HealthProbeBindAddress: probeAddr,
		LeaderElection:         enableLeaderElection,
		LeaderElectionID:       "75f7915c.kieley.io",
		// The cache is the operator's whole view of the cluster. Scoping it to
		// one namespace is what makes a namespaced Role sufficient: no informer
		// ever lists outside it.
		Cache: cache.Options{
			DefaultNamespaces: map[string]cache.Config{namespace: {}},
		},
		// LeaderElectionReleaseOnCancel defines if the leader should step down voluntarily
		// when the Manager ends. This requires the binary to immediately end when the
		// Manager is stopped, otherwise, this setting is unsafe. Setting this significantly
		// speeds up voluntary leader transitions as the new leader don't have to wait
		// LeaseDuration time first.
		//
		// In the default scaffold provided, the program ends immediately after
		// the manager stops, so would be fine to enable this option. However,
		// if you are doing or is intended to do any operation such as perform cleanups
		// after the manager stops then its usage might be unsafe.
		// LeaderElectionReleaseOnCancel: true,
	})
	if err != nil {
		setupLog.Error(err, "Failed to start manager")
		os.Exit(1)
	}

	mgrCtx := ctrl.SetupSignalHandler()

	reconciler := controller.NewWorkspaceReconciler(mgr.GetClient(), mgr.GetScheme())
	reconciler.GatewayName = gatewayName
	reconciler.Resync = resync
	reconciler.CredentialRef = parseNamespacedName(credentialSecret)
	reconciler.GatewayBaseDomain = writes.BaseDomain
	reconciler.RouteGateway = writes.RouteGateway
	reconciler.RouteGatewayNamespace = writes.RouteGatewayNamespace
	reconciler.RouteSection = writes.RouteSection
	reconciler.PublicScheme = writes.PublicScheme
	reconciler.PublicPort = int32(writes.PublicPort)
	reconciler.DefaultImage = writes.DefaultImage
	reconciler.DefaultProviders = append([]string(nil), writes.Providers...)
	reconciler.OpenShellWorkspace = writes.OpenShellWorkspace
	reconciler.AllowedInferenceProviders = append([]string(nil), writes.AllowedInferenceProviders...)
	reconciler.RequireInference = joczboxv1alpha1.InferenceClass(writes.RequireInference)
	reconciler.JobImage = writes.JobImage
	reconciler.PublishProvider = writes.PublishProvider
	if writes.PublishPolicyProfile != "" {
		reconciler.PublishPolicyProfile = writes.PublishPolicyProfile
	}
	reconciler.PublishSandboxImage = writes.PublishSandboxImage
	reconciler.DevcontainerRelayEndpoint = writes.DevcontainerRelayEndpoint
	reconciler.DevcontainerRelayTarget = writes.DevcontainerRelayTarget
	reconciler.APIReader = mgr.GetAPIReader()
	reconciler.Routes = controller.NewClientRouteApplier(mgr.GetClient())
	reconciler.RouteStatus = controller.NewClientRouteStatusReader(mgr.GetAPIReader())

	if hypershellURL != "" && gatewayName != "" {
		cfg := wiring.Config{
			HypershellURL:      hypershellURL,
			CredentialRef:      reconciler.CredentialRef,
			GatewayName:        gatewayName,
			OpenShellWorkspace: writes.OpenShellWorkspace,
			EnableWrites:       writes.Enable,
		}
		// Resolve in the background. Startup must not wait for the platform: the
		// health endpoints answer immediately, and an unavailable platform shows
		// up as GatewayReachable=False instead of a delayed rollout. The API
		// reader is uncached on purpose — the manager cache is not running yet.
		go wiring.ResolveWithRetry(mgrCtx,
			func(ctx context.Context) (*wiring.Adapters, error) {
				return wiring.Build(ctx, mgr.GetAPIReader(), cfg)
			},
			func(a *wiring.Adapters) {
				reconciler.UseAdapters(a.Discovery, a.Gateway, a.Record)
				reconciler.UseWriter(a.Writer)
				setupLog.Info("external adapters ready",
					"gateway", a.Record.Name, "namespace", a.Record.Namespace,
					"version", a.Record.Version, "writes", a.Writer != nil)
			},
			func(buildErr error, delay time.Duration) {
				setupLog.Error(buildErr,
					"external adapters unavailable; workspace status reports GatewayReachable=False",
					"gateway", gatewayName, "retry-in", delay.String())
			},
			wiring.Retry{Initial: 2 * time.Second, Max: 60 * time.Second},
		)
	} else {
		setupLog.Info("external adapters disabled (set --hypershell-url and --gateway-name)")
	}

	if err := reconciler.SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "Failed to create controller", "controller", "workspace")
		os.Exit(1)
	}
	// +kubebuilder:scaffold:builder

	if err := mgr.AddHealthzCheck("healthz", healthz.Ping); err != nil {
		setupLog.Error(err, "Failed to set up health check")
		os.Exit(1)
	}
	if err := mgr.AddReadyzCheck("readyz", healthz.Ping); err != nil {
		setupLog.Error(err, "Failed to set up ready check")
		os.Exit(1)
	}

	setupLog.Info("Starting manager", "namespace", namespace, "writes", writes.Enable)
	if err := mgr.Start(mgrCtx); err != nil {
		setupLog.Error(err, "Failed to run manager")
		os.Exit(1)
	}
}

// parseNamespacedName splits "namespace/name" and falls back to the given
// string as a name in the default namespace.
func parseNamespacedName(value string) types.NamespacedName {
	if ns, name, ok := strings.Cut(value, "/"); ok {
		return types.NamespacedName{Namespace: ns, Name: name}
	}
	return types.NamespacedName{Name: value}
}

// operatorNamespace is the single namespace the operator is contained to. It is
// the namespace the Deployment runs in unless --namespace overrides it.
func operatorNamespace() string {
	if ns := os.Getenv("POD_NAMESPACE"); ns != "" {
		return ns
	}
	return "joczbox"
}

// envOr returns the environment value when set, otherwise the fallback.
func envOr(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

// normalizeAndValidateWriteFlags applies the deprecated listener alias and
// rejects a malformed route or public-URL configuration. The Gateway name is
// allowed to be empty: exposure then fails closed with RouteNotConfigured.
func normalizeAndValidateWriteFlags(w *writeFlags) error {
	if w.Listener != "" {
		fmt.Fprintf(os.Stderr, "warning: --gateway-listener is deprecated; using --route-section=%s. The Gateway name is --route-gateway.\n", w.Listener)
		w.RouteSection = w.Listener
	}
	if w.PublicScheme != "http" && w.PublicScheme != "https" {
		return fmt.Errorf("--gateway-public-scheme must be http or https, got %q", w.PublicScheme)
	}
	if w.PublicPort < 1 || w.PublicPort > 65535 {
		return fmt.Errorf("--gateway-public-port must be 1-65535, got %d", w.PublicPort)
	}
	if w.RouteGateway != "" {
		if errs := validation.IsDNS1123Subdomain(w.RouteGateway); len(errs) != 0 {
			return fmt.Errorf("--route-gateway %q is not a DNS subdomain: %v", w.RouteGateway, errs)
		}
	}
	if errs := validation.IsDNS1123Label(w.RouteGatewayNamespace); len(errs) != 0 {
		return fmt.Errorf("--route-gateway-namespace %q is not a DNS label: %v", w.RouteGatewayNamespace, errs)
	}
	if errs := validation.IsDNS1123Label(w.RouteSection); len(errs) != 0 {
		return fmt.Errorf("--route-section %q is not a DNS label: %v", w.RouteSection, errs)
	}
	if w.Enable && w.RouteGateway == "" {
		fmt.Fprintln(os.Stderr, "warning: writes are enabled without --route-gateway; exposure will report RouteNotConfigured")
	}
	return nil
}

// writeFlags are the flags that control the gateway write path. They are bound
// through a function so the defaults are pinned by a test instead of by
// recollection.
type writeFlags struct {
	// Enable turns on create, expose and delete.
	Enable bool
	// BaseDomain is the public service domain used when a spec does not set one.
	BaseDomain string
	// RouteGateway is the Gateway API Gateway name exposed routes attach to.
	RouteGateway string
	// RouteGatewayNamespace is the namespace of that Gateway.
	RouteGatewayNamespace string
	// RouteSection is the listener section the routes attach to.
	RouteSection string
	// PublicScheme is the scheme of the published URL (https by default).
	PublicScheme string
	// PublicPort is the edge port of the published URL (443 by default).
	PublicPort int
	// Listener is the deprecated alias for RouteSection.
	Listener string
	// DefaultImage is used when a spec declares neither a digest nor a stream.
	DefaultImage string
	// Providers are the gateway credential providers attached to every sandbox
	// in addition to the workspace's own. An inference provider named here is
	// ignored: the workspace's inference class selects it.
	Providers stringList
	// OpenShellWorkspace is the gateway scope this installation owns.
	OpenShellWorkspace string
	// AllowedInferenceProviders bounds which inference providers a workspace may
	// use.
	AllowedInferenceProviders stringList
	// RequireInference locks the installation to local or remote (empty permits
	// both).
	RequireInference string
	// JobImage is the seed/publish toolchain image (pinned by digest).
	JobImage string
	// PublishProvider enables the stage-3 provider sandbox for the push step.
	PublishProvider string
	// PublishPolicyProfile is the ConfigMap for the publish sandbox.
	PublishPolicyProfile string
	// PublishSandboxImage overrides the publish sandbox image.
	PublishSandboxImage string
	// DevcontainerRelayEndpoint is the pre-deployed SSH relay (host:port).
	DevcontainerRelayEndpoint string
	// DevcontainerRelayTarget is the only devcontainer sandbox the relay serves.
	DevcontainerRelayTarget string
}

func bindWriteFlags(fs *flag.FlagSet, writes *writeFlags) {
	fs.BoolVar(&writes.Enable, "enable-writes", false,
		"Enable the gateway write path (create, expose, delete). False keeps the operator read-only.")
	fs.StringVar(&writes.BaseDomain, "gateway-base-domain", os.Getenv("JOCZBOX_BASE_DOMAIN"),
		"Public base domain for exposed services (e.g. gw.example.com).")
	fs.StringVar(&writes.RouteGateway, "route-gateway", os.Getenv("JOCZBOX_ROUTE_GATEWAY"),
		"Gateway API Gateway name exposed routes attach to (e.g. openshell-grpc-gateway). Empty fails closed when writes are enabled.")
	fs.StringVar(&writes.RouteGatewayNamespace, "route-gateway-namespace", envOr("JOCZBOX_ROUTE_GATEWAY_NAMESPACE", "openshift-ingress"),
		"Namespace of the Gateway API Gateway exposed routes attach to.")
	fs.StringVar(&writes.RouteSection, "route-section", envOr("JOCZBOX_ROUTE_SECTION", "grpc"),
		"Gateway API listener section exposed routes attach to.")
	fs.StringVar(&writes.PublicScheme, "gateway-public-scheme", envOr("JOCZBOX_GATEWAY_PUBLIC_SCHEME", "https"),
		"Scheme of the published URL (http or https).")
	fs.IntVar(&writes.PublicPort, "gateway-public-port", 443,
		"Edge port of the published URL (443 is omitted from the URL).")
	fs.StringVar(&writes.Listener, "gateway-listener", "",
		"Deprecated: use --route-section. The value is the listener section, not the Gateway name.")
	fs.StringVar(&writes.DefaultImage, "default-image", os.Getenv("JOCZBOX_DEFAULT_IMAGE"),
		"Image used when the spec declares neither a digest nor a stream.")
	fs.StringVar(&writes.JobImage, "job-image", os.Getenv("JOCZBOX_JOB_IMAGE"),
		"Image for the seed and publish Jobs (pin it by digest).")
	fs.StringVar(&writes.PublishProvider, "publish-provider", os.Getenv("JOCZBOX_PUBLISH_PROVIDER"),
		"Gateway provider for the short-lived publish sandbox; empty keeps the Job as the credential holder.")
	fs.StringVar(&writes.PublishPolicyProfile, "publish-policy-profile", os.Getenv("JOCZBOX_PUBLISH_POLICY_PROFILE"),
		"ConfigMap holding the publish-sandbox policy (no L4 Forgejo rule; the provider supplies L7).")
	fs.StringVar(&writes.PublishSandboxImage, "publish-sandbox-image", os.Getenv("JOCZBOX_PUBLISH_IMAGE"),
		"Image for the publish sandbox; empty uses --job-image.")
	fs.StringVar(&writes.DevcontainerRelayEndpoint, "devcontainer-relay-endpoint",
		os.Getenv("JOCZBOX_DEVCONTAINER_RELAY_ENDPOINT"),
		"Pre-deployed SSH relay for the devcontainer link (host:port). Empty disables the link.")
	fs.StringVar(&writes.DevcontainerRelayTarget, "devcontainer-relay-target",
		os.Getenv("JOCZBOX_DEVCONTAINER_RELAY_TARGET"),
		"The only devcontainer sandbox the relay serves. A workspace may link only to this target.")
	writes.Providers = newStringList(os.Getenv("JOCZBOX_PROVIDERS"))
	fs.Var(&writes.Providers, "provider",
		"Gateway credential provider attached to every sandbox, in addition to spec.providers (repeatable; JOCZBOX_PROVIDERS is comma-separated). An inference provider named here is ignored: spec.inference selects it.")
	writes.AllowedInferenceProviders = newStringList(os.Getenv("JOCZBOX_ALLOWED_INFERENCE_PROVIDERS"))
	fs.Var(&writes.AllowedInferenceProviders, "allowed-inference-providers",
		"Inference providers a workspace may use (comma-separated; default "+controller.DefaultAllowedInferenceProviders+").")
	fs.StringVar(&writes.OpenShellWorkspace, "openshell-workspace", os.Getenv("JOCZBOX_OPENSHELL_WORKSPACE"),
		"OpenShell workspace scope this installation owns (default: the gateway default). Scope names are permanent.")
	fs.StringVar(&writes.RequireInference, "require-inference", os.Getenv("JOCZBOX_REQUIRE_INFERENCE"),
		"Lock the installation to one inference class: local or remote (empty permits both).")
}

// stringList is a repeatable, comma-tolerant flag value. Each --provider adds
// one name; the environment form accepts a comma-separated list.
type stringList []string

// newStringList parses a comma-separated environment value.
func newStringList(value string) stringList {
	list := stringList{}
	for _, item := range strings.Split(value, ",") {
		if trimmed := strings.TrimSpace(item); trimmed != "" {
			list = append(list, trimmed)
		}
	}
	return list
}

func (l *stringList) String() string { return strings.Join(*l, ",") }

func (l *stringList) Set(value string) error {
	for _, item := range strings.Split(value, ",") {
		trimmed := strings.TrimSpace(item)
		if trimmed == "" {
			continue
		}
		// An environment default and a flag may name the same value; a
		// duplicate would otherwise reach the create request twice.
		seen := false
		for _, existing := range *l {
			if existing == trimmed {
				seen = true
				break
			}
		}
		if !seen {
			*l = append(*l, trimmed)
		}
	}
	return nil
}
