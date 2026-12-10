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
	"fmt"
	"sort"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	joczboxv1alpha1 "github.com/joczbox/joczbox-operator/api/v1alpha1"
	"github.com/joczbox/joczbox-operator/internal/gateway"
)

// Both tests in this file exercise the create and adopt paths against a fake
// Writer: the cluster is real (envtest), the gateway is not.
const (
	testDigest      = "quay.io/acme/joczbox-image@sha256:0123456789abcdef"
	testBaseDomain  = "gw.example"
	testPolicyDoc   = "version: 1\nfilesystem_policy:\n  include_workdir: true\n  read_only:\n    - /bin\n"
	testRuntimeName = "acme-runtime"
)

// createHarness keeps gateway state that changes as the operator creates.
type createHarness struct {
	gw          *gateway.Fake
	writer      *gateway.FakeWriter
	routes      *fakeRouteApplier
	routeStatus *fakeRouteStatusReader
	sandboxes   map[string]gateway.Sandbox
	services    map[string]gateway.Service
	// attached is the provider set each sandbox carries, for ListProviders.
	attached map[string][]string
}

func newCreateHarness() *createHarness {
	harness := &createHarness{
		gw:          readyGateway(),
		writer:      &gateway.FakeWriter{},
		routes:      &fakeRouteApplier{},
		routeStatus: &fakeRouteStatusReader{},
		sandboxes:   map[string]gateway.Sandbox{},
		services:    map[string]gateway.Service{},
		attached:    map[string][]string{},
	}
	harness.gw.GetSandboxFn = func(_ context.Context, name string) (gateway.Sandbox, error) {
		if sandbox, ok := harness.sandboxes[name]; ok {
			return sandbox, nil
		}
		return gateway.Sandbox{}, gateway.ErrNotFound
	}
	harness.writer.CreateFn = func(_ context.Context, name string, spec gateway.CreateSpec) (gateway.Sandbox, error) {
		sandbox := gateway.Sandbox{Name: name, Phase: "Provisioning", Labels: spec.Labels}
		harness.sandboxes[name] = sandbox
		harness.attached[name] = append([]string(nil), spec.Providers...)
		return sandbox, nil
	}
	harness.gw.ListProvidersFn = func(_ context.Context, name string) ([]string, error) {
		merged := append([]string(nil), harness.attached[name]...)
		merged = append(merged, harness.writer.AttachedProviders[name]...)
		sort.Strings(merged)
		return merged, nil
	}
	harness.gw.ListServicesFn = func(context.Context, string) ([]gateway.Service, error) {
		out := make([]gateway.Service, 0, len(harness.services))
		for _, service := range harness.services {
			out = append(out, service)
		}
		sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
		return out, nil
	}
	harness.writer.ExposeFn = func(_ context.Context, sandbox, service string, port uint32) (gateway.Service, error) {
		exposed := gateway.Service{
			Name:       service,
			TargetPort: port,
			URL:        "https://default--" + sandbox + "--" + service + ".gw.example/",
		}
		harness.services[service] = exposed
		return exposed, nil
	}
	return harness
}

func (h *createHarness) reconciler() *WorkspaceReconciler {
	reconciler := NewWorkspaceReconciler(k8sClient, k8sClient.Scheme())
	reconciler.GatewayName = gatewayRecord.Name
	reconciler.UseAdapters(nil, h.gw, gatewayRecord)
	reconciler.UseWriter(h.writer)
	reconciler.Routes = h.routes
	reconciler.RouteStatus = h.routeStatus
	reconciler.RouteGateway = "openshell-grpc-gateway"
	reconciler.RouteGatewayNamespace = "openshift-ingress"
	reconciler.RouteSection = "grpc"
	reconciler.Resync = time.Minute
	return reconciler
}

// ensureSiteConfig installs the site ConfigMap the create path reads. It is
// created once for the whole suite; the create path never mutates it.
func ensureSiteConfig() {
	cm := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: SiteConfigMapDefault, Namespace: testNamespace},
		Data: map[string]string{
			"HOSTED_LLM_BASE_URL_SITE":      "https://llm.example.com/v1",
			"HOSTED_MODEL":                  "hosted/example-model",
			"OPENCODE_LLM_BASE_URL_SITE":    "http://10.0.0.20:8080/v1",
			"OPENCODE_LLM_MODEL":            "lab/example-model",
			"DEWEY_EMBEDDING_ENDPOINT_SITE": "http://10.0.0.20:11434",
			"DEWEY_EMBEDDING_MODEL":         "embedding/example-model",
		},
	}
	err := k8sClient.Create(ctx, cm)
	if err != nil && !apierrors.IsAlreadyExists(err) {
		ExpectWithOffset(1, err).NotTo(HaveOccurred())
	}
}

// ensurePolicyProfile installs the profile the create path reads. It is created
// once for the whole suite; the create path never mutates it.
func ensurePolicyProfile() {
	profile := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: DefaultPolicyProfile, Namespace: testNamespace},
		Data:       map[string]string{policyKey: testPolicyDoc},
	}
	err := k8sClient.Create(ctx, profile)
	if err != nil && !apierrors.IsAlreadyExists(err) {
		ExpectWithOffset(1, err).NotTo(HaveOccurred())
	}
}

// creating declares a workspace the operator must create a sandbox for.
func creating() func(*joczboxv1alpha1.Workspace) {
	return func(workspace *joczboxv1alpha1.Workspace) {
		workspace.Spec.Image.Digest = testDigest
		workspace.Spec.Exposure = joczboxv1alpha1.Exposure{
			Mode:       joczboxv1alpha1.ExposureModeService,
			Port:       15000,
			BaseDomain: testBaseDomain,
		}
		workspace.Spec.Secrets.Runtime = testRuntimeName
		DeferCleanup(func() {
			cleanupObject(ctx, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: testRuntimeName, Namespace: testNamespace}})
			cleanupObject(ctx, &rbacv1.RoleBinding{ObjectMeta: metav1.ObjectMeta{
				Name: workspace.Name + "-image-puller", Namespace: testNamespace,
			}})
		})
	}
}

// cleanupObject deletes a created object, ignoring a missing one.
func cleanupObject(ctx context.Context, object client.Object) {
	err := k8sClient.Delete(ctx, object)
	if err != nil && !apierrors.IsNotFound(err) {
		ExpectWithOffset(2, err).NotTo(HaveOccurred())
	}
}

var _ = Describe("Sandbox creation (US1)", func() {
	BeforeEach(func() {
		ensurePolicyProfile()
	})

	It("creates a sandbox from an empty pin with image, policy and ownership", func() {
		harness := newCreateHarness()
		workspace := createWorkspace("fresh", creating())

		reconcileOnce(harness.reconciler(), workspace)

		created, deleted := harness.writer.Snapshot()
		Expect(deleted).To(BeEmpty())
		Expect(created).To(HaveLen(1))
		spec := created[0].Spec
		Expect(created[0].Name).To(Equal("fresh"))
		Expect(spec.Image).To(Equal(testDigest))
		Expect(spec.Command).To(Equal([]string{sandboxEntrypoint}))
		Expect(spec.RestartPolicy).To(Equal(gateway.RestartNever))
		Expect(spec.Policy).NotTo(BeNil())
		Expect(spec.Policy.Version).To(Equal(uint32(1)))
		Expect(spec.Labels).To(HaveKeyWithValue(labelWorkspace, "fresh"))
		Expect(spec.Labels).To(HaveKeyWithValue(labelManagedBy, managedByOperator))
		Expect(spec.Environment).To(HaveKey(keyServerPassword))
		Expect(spec.Environment).To(HaveKeyWithValue(keyPairURL, "https://default--fresh--svc.gw.example/"))
		Expect(spec.Environment).NotTo(HaveKey(keyWebOrigin), "4096 is not exposed, so no web origin is invented")
		Expect(spec.Environment).NotTo(HaveKey("GH_TOKEN"))

		got := fetchWorkspace(workspace)
		Expect(got.Status.SandboxName).To(Equal("fresh"))
		Expect(got.Status.ImageDigest).To(Equal(testDigest))
		expectCondition(got, joczboxv1alpha1.ConditionDeployed, metav1.ConditionTrue, joczboxv1alpha1.ReasonSandboxCreated)
		expectCondition(got, joczboxv1alpha1.ConditionReady, metav1.ConditionFalse, "")
		Expect(got.Status.Phase).To(Equal(joczboxv1alpha1.WorkspacePhasePending))

		// The password lives in a Secret and is the value passed at create.
		secret := &corev1.Secret{}
		Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: testNamespace, Name: testRuntimeName}, secret)).To(Succeed())
		Expect(string(secret.Data[keyServerPassword])).To(Equal(spec.Environment[keyServerPassword]))
		Expect(string(secret.Data[keyServerPassword])).NotTo(BeEmpty())

		// The sandbox service account may pull from the image namespace.
		binding := &rbacv1.RoleBinding{}
		Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: testNamespace, Name: "fresh-image-puller"}, binding)).To(Succeed())
		Expect(binding.RoleRef.Name).To(Equal("system:image-puller"))
		Expect(binding.Subjects).To(HaveLen(1))
		Expect(binding.Subjects[0].Namespace).To(Equal(gatewayRecord.Namespace + "-" + gateway.DefaultWorkspace))
		Expect(binding.Subjects[0].Name).To(Equal("openshell-gateway-sandbox"))
	})

	It("passes the devcontainer marker to the agent environment", func() {
		harness := newCreateHarness()
		workspace := createWorkspace("devlink", func(workspace *joczboxv1alpha1.Workspace) {
			creating()(workspace)
			workspace.Spec.Devcontainer = joczboxv1alpha1.DevcontainerSpec{Name: "jumpstarter-dev"}
		})

		reconcileOnce(harness.reconciler(), workspace)

		created, _ := harness.writer.Snapshot()
		Expect(created).To(HaveLen(1))
		Expect(created[0].Spec.Environment).To(HaveKeyWithValue(keyDevcontainer, "jumpstarter-dev"))
	})

	It("attaches the class provider and the configured extras at create", func() {
		harness := newCreateHarness()
		reconciler := harness.reconciler()
		reconciler.DefaultProviders = []string{"package-registries"}
		workspace := createWorkspace("with-providers", func(workspace *joczboxv1alpha1.Workspace) {
			creating()(workspace)
			workspace.Spec.Providers = []string{"github-ro"}
		})

		reconcileOnce(reconciler, workspace)

		created, _ := harness.writer.Snapshot()
		Expect(created).To(HaveLen(1))
		Expect(created[0].Spec.Providers).To(Equal([]string{"github-ro", ProviderLocalLLM, "package-registries"}),
			"the class provider, the deployment extra and the workspace provider are all attached")
	})

	It("adopts a pinned sandbox without creating anything", func() {
		harness := newCreateHarness()
		harness.sandboxes[adoptedSandbox] = gateway.Sandbox{Name: adoptedSandbox, Phase: "Ready", PolicyVersion: 3}
		workspace := createWorkspace("adopter", adopting(adoptedSandbox))

		reconcileOnce(harness.reconciler(), workspace)

		created, _ := harness.writer.Snapshot()
		Expect(created).To(BeEmpty())
		got := fetchWorkspace(workspace)
		expectCondition(got, joczboxv1alpha1.ConditionDeployed, metav1.ConditionTrue, joczboxv1alpha1.ReasonSandboxAdopted)
		expectCondition(got, joczboxv1alpha1.ConditionReady, metav1.ConditionTrue, joczboxv1alpha1.ReasonReconciled)
		Expect(got.Status.SandboxName).To(Equal(adoptedSandbox))
		Expect(got.Status.ImageDigest).To(BeEmpty(), "an adopted sandbox's image was not chosen by the operator")
	})

	It("attaches a missing provider to a running adopted sandbox", func() {
		harness := newCreateHarness()
		harness.sandboxes[adoptedSandbox] = gateway.Sandbox{
			Name:  adoptedSandbox,
			Phase: "Ready",
			Labels: map[string]string{
				labelWorkspace: "late-provider", labelManagedBy: managedByOperator,
			},
		}
		reconciler := harness.reconciler()
		workspace := createWorkspace("late-provider", adopting(adoptedSandbox))

		reconcileOnce(reconciler, workspace)

		Expect(harness.writer.Attached).To(HaveLen(1), "the adopted sandbox had no provider")
		Expect(harness.writer.Attached[0].Sandbox).To(Equal(adoptedSandbox))
		Expect(harness.writer.Attached[0].Provider).To(Equal(ProviderLocalLLM),
			"an unclassified workspace is local")
		got := fetchWorkspace(workspace)
		expectCondition(got, joczboxv1alpha1.ConditionReady, metav1.ConditionTrue, joczboxv1alpha1.ReasonReconciled)
	})

	It("errors on a set pin that names nothing and never creates", func() {
		harness := newCreateHarness()
		workspace := createWorkspace("pinned-gone", adopting("joczbox-gone"))

		reconcileOnce(harness.reconciler(), workspace)

		created, _ := harness.writer.Snapshot()
		Expect(created).To(BeEmpty())
		got := fetchWorkspace(workspace)
		expectCondition(got, joczboxv1alpha1.ConditionDeployed, metav1.ConditionFalse, joczboxv1alpha1.ReasonSandboxNotFound)
		Expect(got.Status.Phase).To(Equal(joczboxv1alpha1.WorkspacePhaseDegraded))
	})

	It("refuses a same-name sandbox it does not own", func() {
		harness := newCreateHarness()
		harness.sandboxes["foreign"] = gateway.Sandbox{
			Name:   "foreign",
			Phase:  "Ready",
			Labels: map[string]string{labelWorkspace: "someone-else"},
		}
		workspace := createWorkspace("foreign", creating())

		reconcileOnce(harness.reconciler(), workspace)

		created, _ := harness.writer.Snapshot()
		Expect(created).To(BeEmpty())
		got := fetchWorkspace(workspace)
		expectCondition(got, joczboxv1alpha1.ConditionDeployed, metav1.ConditionFalse, joczboxv1alpha1.ReasonSandboxCollision)
		expectCondition(got, joczboxv1alpha1.ConditionReady, metav1.ConditionFalse, joczboxv1alpha1.ReasonSandboxCollision)
		Expect(got.Status.Phase).To(Equal(joczboxv1alpha1.WorkspacePhaseDegraded))
	})

	It("refuses an unmarked pinned sandbox unless the workspace opts in", func() {
		harness := newCreateHarness()
		harness.sandboxes["unmarked-pin"] = gateway.Sandbox{Name: "unmarked-pin", Phase: "Ready"}

		withoutOptim := createWorkspace("without-optin", func(workspace *joczboxv1alpha1.Workspace) {
			workspace.Spec.Sandbox.Name = "unmarked-pin"
		})
		reconcileOnce(harness.reconciler(), withoutOptim)
		got := fetchWorkspace(withoutOptim)
		expectCondition(got, joczboxv1alpha1.ConditionDeployed, metav1.ConditionFalse, joczboxv1alpha1.ReasonSandboxCollision)
		Expect(conditionOf(got, joczboxv1alpha1.ConditionDeployed).Message).To(ContainSubstring("adopt-unmarked"))

		explicitFalse := createWorkspace("explicit-false", func(workspace *joczboxv1alpha1.Workspace) {
			workspace.Spec.Sandbox.Name = "unmarked-pin"
			workspace.Annotations = map[string]string{joczboxv1alpha1.AnnotationAdoptUnmarked: "false"}
		})
		reconcileOnce(harness.reconciler(), explicitFalse)
		expectCondition(fetchWorkspace(explicitFalse), joczboxv1alpha1.ConditionDeployed,
			metav1.ConditionFalse, joczboxv1alpha1.ReasonSandboxCollision)

		withOptim := createWorkspace("with-optin", func(workspace *joczboxv1alpha1.Workspace) {
			workspace.Spec.Sandbox.Name = "unmarked-pin"
			workspace.Annotations = map[string]string{joczboxv1alpha1.AnnotationAdoptUnmarked: "true"}
		})
		reconcileOnce(harness.reconciler(), withOptim)
		expectCondition(fetchWorkspace(withOptim), joczboxv1alpha1.ConditionDeployed,
			metav1.ConditionTrue, joczboxv1alpha1.ReasonSandboxAdopted)
	})

	It("refuses an unmarked same-name sandbox when the pin is empty", func() {
		harness := newCreateHarness()
		harness.sandboxes["unmarked"] = gateway.Sandbox{Name: "unmarked", Phase: "Ready"}
		workspace := createWorkspace("unmarked", creating())

		reconcileOnce(harness.reconciler(), workspace)

		created, _ := harness.writer.Snapshot()
		Expect(created).To(BeEmpty())
		expectCondition(fetchWorkspace(workspace), joczboxv1alpha1.ConditionDeployed,
			metav1.ConditionFalse, joczboxv1alpha1.ReasonSandboxCollision)
	})

	It("does not create twice and does not recreate on an unrelated edit", func() {
		harness := newCreateHarness()
		workspace := createWorkspace("steady-create", creating())
		reconciler := harness.reconciler()

		reconcileOnce(reconciler, workspace)
		reconcileOnce(reconciler, workspace)
		created, _ := harness.writer.Snapshot()
		Expect(created).To(HaveLen(1), "a second reconcile must observe the sandbox it created")

		// An unrelated spec change must not disturb the running sandbox.
		latest := fetchWorkspace(workspace)
		latest.Spec.Org = "github.com/steady-create-renamed"
		Expect(k8sClient.Update(ctx, latest)).To(Succeed())
		reconcileOnce(reconciler, latest)
		created, _ = harness.writer.Snapshot()
		Expect(created).To(HaveLen(1))
	})

	It("does not inject a GitHub token even when a GitHub Secret is named", func() {
		harness := newCreateHarness()
		workspace := createWorkspace("gh-ignored", func(workspace *joczboxv1alpha1.Workspace) {
			creating()(workspace)
			workspace.Spec.Secrets.GitHub = "does-not-exist"
		})

		reconcileOnce(harness.reconciler(), workspace)

		created, _ := harness.writer.Snapshot()
		Expect(created).To(HaveLen(1))
		Expect(created[0].Spec.Environment).NotTo(HaveKey("GH_TOKEN"))
		got := fetchWorkspace(workspace)
		expectCondition(got, joczboxv1alpha1.ConditionValid, metav1.ConditionTrue, joczboxv1alpha1.ReasonValidationSucceeded)
		expectCondition(got, joczboxv1alpha1.ConditionDeployed, metav1.ConditionTrue, joczboxv1alpha1.ReasonSandboxCreated)
	})
})

var _ = Describe("Policy profile validation (US1)", func() {
	BeforeEach(func() {
		ensurePolicyProfile()
	})

	It("rejects an invalid profile on a new generation", func() {
		bad := &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{Name: "bad-policy", Namespace: testNamespace},
			Data:       map[string]string{policyKey: "version: 1\nnetwork_policies:\n  x:\n    endpoints:\n      - host: example.com\n        port: 443\n"},
		}
		Expect(k8sClient.Create(ctx, bad)).To(Succeed())
		DeferCleanup(func() { cleanupObject(ctx, bad) })

		harness := newCreateHarness()
		workspace := createWorkspace("bad-policy", func(workspace *joczboxv1alpha1.Workspace) {
			creating()(workspace)
			workspace.Spec.PolicyProfile = "bad-policy"
		})

		reconcileOnce(harness.reconciler(), workspace)

		got := fetchWorkspace(workspace)
		expectCondition(got, joczboxv1alpha1.ConditionValid, metav1.ConditionFalse, joczboxv1alpha1.ReasonValidationFailed)
		Expect(conditionOf(got, joczboxv1alpha1.ConditionDeployed)).To(BeNil(), "validation must stop before the gateway read")
		created, _ := harness.writer.Snapshot()
		Expect(created).To(BeEmpty())
	})

	It("retries a missing profile", func() {
		harness := newCreateHarness()
		workspace := createWorkspace("missing-policy", func(workspace *joczboxv1alpha1.Workspace) {
			creating()(workspace)
			workspace.Spec.PolicyProfile = "no-such-profile"
		})

		result := reconcileOnce(harness.reconciler(), workspace)

		expectCondition(fetchWorkspace(workspace), joczboxv1alpha1.ConditionValid,
			metav1.ConditionFalse, joczboxv1alpha1.ReasonReadFailed)
		Expect(result.RequeueAfter).To(Equal(time.Minute))
		created, _ := harness.writer.Snapshot()
		Expect(created).To(BeEmpty())
	})

	It("leaves a running workspace untouched", func() {
		harness := newCreateHarness()
		workspace := createWorkspace("running-policy", creating())
		reconciler := harness.reconciler()
		reconcileOnce(reconciler, workspace)
		harness.sandboxes["running-policy"] = gateway.Sandbox{
			Name: "running-policy", Phase: "Ready",
			Labels: map[string]string{labelWorkspace: "running-policy", labelManagedBy: managedByOperator},
		}
		reconcileOnce(reconciler, fetchWorkspace(workspace))

		latest := fetchWorkspace(workspace)
		latest.Spec.PolicyProfile = "no-such-profile"
		Expect(k8sClient.Update(ctx, latest)).To(Succeed())
		reconcileOnce(reconciler, latest)

		got := fetchWorkspace(workspace)
		expectCondition(got, joczboxv1alpha1.ConditionValid, metav1.ConditionFalse, joczboxv1alpha1.ReasonReadFailed)
		expectCondition(got, joczboxv1alpha1.ConditionDeployed, metav1.ConditionTrue, joczboxv1alpha1.ReasonSandboxFound)
		expectCondition(got, joczboxv1alpha1.ConditionReady, metav1.ConditionTrue, joczboxv1alpha1.ReasonReconciled)
		created, _ := harness.writer.Snapshot()
		Expect(created).To(HaveLen(1), "a bad policy reference must not recreate the sandbox")
	})
})

var _ = Describe("Credentials across a recreate (US3)", func() {
	BeforeEach(func() {
		ensurePolicyProfile()
	})

	It("keeps the runtime password and environment when the sandbox is recreated", func() {
		harness := newCreateHarness()
		workspace := createWorkspace("revived", creating())
		reconciler := harness.reconciler()

		reconcileOnce(reconciler, workspace)
		created, _ := harness.writer.Snapshot()
		Expect(created).To(HaveLen(1))
		firstEnvironment := created[0].Spec.Environment
		firstImage := created[0].Spec.Image
		Expect(firstEnvironment[keyServerPassword]).NotTo(BeEmpty())

		secretKey := types.NamespacedName{Namespace: testNamespace, Name: testRuntimeName}
		secret := &corev1.Secret{}
		Expect(k8sClient.Get(ctx, secretKey, secret)).To(Succeed())
		firstPassword := string(secret.Data[keyServerPassword])
		firstVersion := secret.ResourceVersion

		// The sandbox disappears out of band: deleted through the gateway, not by
		// the operator. The next reconcile must create it again.
		delete(harness.sandboxes, "revived")
		reconcileOnce(reconciler, fetchWorkspace(workspace))

		created, _ = harness.writer.Snapshot()
		Expect(created).To(HaveLen(2))
		Expect(created[1].Name).To(Equal("revived"))
		Expect(created[1].Spec.Image).To(Equal(firstImage), "a recreate must use the same resolved image")
		Expect(created[1].Spec.Environment).To(Equal(firstEnvironment), "a recreate must apply the same environment")
		Expect(created[1].Spec.Policy).NotTo(BeNil(), "a recreate must carry the policy again")

		// The password was reused, not rotated or rewritten.
		Expect(k8sClient.Get(ctx, secretKey, secret)).To(Succeed())
		Expect(string(secret.Data[keyServerPassword])).To(Equal(firstPassword))
		Expect(secret.ResourceVersion).To(Equal(firstVersion), "the password Secret must not be rewritten")

		// It never reaches status.
		got := fetchWorkspace(workspace)
		Expect(fmt.Sprintf("%+v", got.Status)).NotTo(ContainSubstring(firstPassword))
	})

	It("creates and repairs the pull RoleBinding for the sandbox service account", func() {
		harness := newCreateHarness()
		workspace := createWorkspace("puller", creating())
		reconciler := harness.reconciler()

		reconcileOnce(reconciler, workspace)

		key := types.NamespacedName{Namespace: testNamespace, Name: "puller-image-puller"}
		binding := &rbacv1.RoleBinding{}
		Expect(k8sClient.Get(ctx, key, binding)).To(Succeed())
		Expect(binding.Subjects).To(HaveLen(1))
		Expect(binding.Subjects[0].Name).To(Equal("openshell-gateway-sandbox"))
		Expect(binding.Subjects[0].Namespace).To(Equal(gatewayRecord.Namespace + "-" + gateway.DefaultWorkspace))

		// Drift: someone repointed the grant. The recreate path re-ensures it.
		binding.Subjects = []rbacv1.Subject{{Kind: "ServiceAccount", Name: "someone-else", Namespace: "elsewhere"}}
		Expect(k8sClient.Update(ctx, binding)).To(Succeed())
		delete(harness.sandboxes, "puller")
		reconcileOnce(reconciler, fetchWorkspace(workspace))

		Expect(k8sClient.Get(ctx, key, binding)).To(Succeed())
		Expect(binding.Subjects).To(HaveLen(1))
		Expect(binding.Subjects[0].Name).To(Equal("openshell-gateway-sandbox"))
		Expect(binding.Subjects[0].Namespace).To(Equal(gatewayRecord.Namespace + "-" + gateway.DefaultWorkspace))
	})
})
