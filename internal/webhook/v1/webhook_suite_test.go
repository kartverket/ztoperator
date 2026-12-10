package v1_test

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"os"
	"path"
	"path/filepath"
	"testing"
	"time"

	ztoperatorv1 "github.com/kartverket/ztoperator/api/v1alpha1"
	"github.com/kartverket/ztoperator/internal/names"
	"github.com/kartverket/ztoperator/internal/webhook/authpolicy"
	v1 "github.com/kartverket/ztoperator/internal/webhook/v1"
	"github.com/kartverket/ztoperator/pkg/config"
	"github.com/kartverket/ztoperator/pkg/constants"
	"github.com/kartverket/ztoperator/pkg/helperfunctions"
	"github.com/kartverket/ztoperator/pkg/validation"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	admissionregistrationv1 "k8s.io/api/admissionregistration/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/scheme"
	k8srest "k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"
	"sigs.k8s.io/controller-runtime/pkg/webhook"
	"sigs.k8s.io/kustomize/api/krusty"
	"sigs.k8s.io/kustomize/kyaml/filesys"
	"sigs.k8s.io/yaml"
	// +kubebuilder:scaffold:imports
)

// These tests use Ginkgo (BDD-style Go testing framework). Refer to
// http://onsi.github.io/ginkgo/ to learn more about Ginkgo.

const (
	authPolicyName           = "auth-policy"
	skiperatorAppName        = "skiperator-app"
	testWellKnownURI         = "http://mock-oauth2.auth:8080/entraid/.well-known/openid-configuration"
	testOptionalWellKnownURI = "http://mock-oauth2.auth:8080/maskinporten/.well-known/openid-configuration"
)

var (
	ctx       context.Context
	cancel    context.CancelFunc
	k8sClient client.Client
	cfg       *k8srest.Config
	testEnv   *envtest.Environment
)

func TestAPIs(t *testing.T) {
	RegisterFailHandler(Fail)

	RunSpecs(t, "Webhook Suite")
}

var _ = BeforeSuite(func() {
	logf.SetLogger(zap.New(zap.WriteTo(GinkgoWriter), zap.UseDevMode(true)))

	ctx, cancel = context.WithCancel(context.TODO())

	var err error
	err = corev1.AddToScheme(scheme.Scheme)
	Expect(err).NotTo(HaveOccurred())
	err = ztoperatorv1.AddToScheme(scheme.Scheme)
	Expect(err).NotTo(HaveOccurred())

	// Load environment variables
	providers := `{
		"required": {
			"wellKnownURI": "` + testWellKnownURI + `",
			"requireAudience": true,
			"issuer": "https://required.example.com",
			"authorizationEndpoint": "https://required.example.com/authorize",
			"tokenEndpoint": "https://required.example.com/token",
			"jwksURI": "https://required.example.com/jwks",
			"endSessionEndpoint": "https://required.example.com/endsession"
		},
		"optional": {
			"wellKnownURI": "` + testOptionalWellKnownURI + `",
			"requireAudience": false,
			"issuer": "https://optional.example.com",
			"tokenEndpoint": "https://optional.example.com/token",
			"jwksURI": "https://optional.example.com/jwks"
		}
	}`
	Expect(os.Setenv("ZTOPERATOR_ALLOWED_OAUTH_PROVIDERS", providers)).To(Succeed())
	err = config.Load()
	Expect(err).NotTo(HaveOccurred())

	mutatingWebhooks, validatingWebhooks, err := buildWebhookConfigurationsWithKustomize()
	Expect(err).NotTo(HaveOccurred())

	// +kubebuilder:scaffold:scheme

	By("bootstrapping test environment")
	testEnv = &envtest.Environment{
		CRDDirectoryPaths: []string{
			filepath.Join("..", "..", "..", "config", "crd", "bases"),
			filepath.Join("..", "..", "..", "hack", "crd", "bases"),
		},
		ErrorIfCRDPathMissing: true,

		WebhookInstallOptions: envtest.WebhookInstallOptions{
			MutatingWebhooks:   mutatingWebhooks,
			ValidatingWebhooks: validatingWebhooks,
		},
	}

	// Retrieve the first found binary directory to allow running tests from IDEs
	if getFirstFoundEnvTestBinaryDir() != "" {
		testEnv.BinaryAssetsDirectory = getFirstFoundEnvTestBinaryDir()
	}

	// cfg is defined in this file globally.
	cfg, err = testEnv.Start()
	Expect(err).NotTo(HaveOccurred())
	Expect(cfg).NotTo(BeNil())

	k8sClient, err = client.New(cfg, client.Options{Scheme: scheme.Scheme})
	Expect(err).NotTo(HaveOccurred())
	Expect(k8sClient).NotTo(BeNil())

	// start webhook server using Manager.
	webhookInstallOptions := &testEnv.WebhookInstallOptions
	mgr, err := ctrl.NewManager(cfg, ctrl.Options{
		Scheme: scheme.Scheme,
		WebhookServer: webhook.NewServer(webhook.Options{
			Host:    webhookInstallOptions.LocalServingHost,
			Port:    webhookInstallOptions.LocalServingPort,
			CertDir: webhookInstallOptions.LocalServingCertDir,
		}),
		LeaderElection: false,
		Metrics:        metricsserver.Options{BindAddress: "0"},
	})
	Expect(err).NotTo(HaveOccurred())

	err = v1.SetupPodWebhookWithManager(mgr)
	Expect(err).NotTo(HaveOccurred())
	err = authpolicy.SetupAuthPolicyWebhookWithManager(mgr)
	Expect(err).NotTo(HaveOccurred())

	// +kubebuilder:scaffold:webhook

	go func() {
		defer GinkgoRecover()
		err = mgr.Start(ctx)
		Expect(err).NotTo(HaveOccurred())
	}()

	// wait for the webhook server to get ready.
	dialer := &net.Dialer{Timeout: time.Second}
	addrPort := fmt.Sprintf("%s:%d", webhookInstallOptions.LocalServingHost, webhookInstallOptions.LocalServingPort)
	Eventually(func() error {
		conn, err := tls.DialWithDialer(dialer, "tcp", addrPort, &tls.Config{InsecureSkipVerify: true})
		if err != nil {
			return err
		}

		return conn.Close()
	}).Should(Succeed())
})

var _ = AfterSuite(func() {
	By("tearing down the test environment")
	cancel()
	err := testEnv.Stop()
	Expect(err).NotTo(HaveOccurred())
})

// getFirstFoundEnvTestBinaryDir locates the first binary in the specified path.
// ENVTEST-based tests depend on specific binaries, usually located in paths set by
// controller-runtime. When running tests directly (e.g., via an IDE) without using
// Makefile targets, the 'BinaryAssetsDirectory' must be explicitly configured.
//
// This function streamlines the process by finding the required binaries, similar to
// setting the 'KUBEBUILDER_ASSETS' environment variable. To ensure the binaries are
// properly set up, run 'make setup-envtest' beforehand.
func getFirstFoundEnvTestBinaryDir() string {
	basePath := filepath.Join("..", "..", "..", "bin", "k8s")
	entries, err := os.ReadDir(basePath)
	if err != nil {
		logf.Log.Error(err, "Failed to read directory", "path", basePath)
		return ""
	}
	for _, entry := range entries {
		if entry.IsDir() {
			return filepath.Join(basePath, entry.Name())
		}
	}
	return ""
}

// buildWebhookConfigurationsWithKustomize builds config/webhook with Kustomize, like it is deployed, so the tests run
// against the namespace selectors and match conditions added by its patches.
func buildWebhookConfigurationsWithKustomize() (
	[]*admissionregistrationv1.MutatingWebhookConfiguration,
	[]*admissionregistrationv1.ValidatingWebhookConfiguration,
	error,
) {
	resources, err := krusty.MakeKustomizer(krusty.MakeDefaultOptions()).
		Run(filesys.MakeFsOnDisk(), filepath.Join("..", "..", "..", "config", "webhook"))
	if err != nil {
		return nil, nil, fmt.Errorf("failed to build config/webhook with kustomize: %w", err)
	}

	var mutatingWebhooks []*admissionregistrationv1.MutatingWebhookConfiguration
	var validatingWebhooks []*admissionregistrationv1.ValidatingWebhookConfiguration
	for _, resource := range resources.Resources() {
		manifest, err := resource.AsYAML()
		if err != nil {
			return nil, nil, fmt.Errorf("failed to render %s: %w", resource.CurId(), err)
		}
		switch resource.GetKind() {
		case "MutatingWebhookConfiguration":
			webhookConfiguration := &admissionregistrationv1.MutatingWebhookConfiguration{}
			if err := yaml.Unmarshal(manifest, webhookConfiguration); err != nil {
				return nil, nil, fmt.Errorf("failed to decode %s: %w", resource.CurId(), err)
			}
			mutatingWebhooks = append(mutatingWebhooks, webhookConfiguration)
		case "ValidatingWebhookConfiguration":
			webhookConfiguration := &admissionregistrationv1.ValidatingWebhookConfiguration{}
			if err := yaml.Unmarshal(manifest, webhookConfiguration); err != nil {
				return nil, nil, fmt.Errorf("failed to decode %s: %w", resource.CurId(), err)
			}
			validatingWebhooks = append(validatingWebhooks, webhookConfiguration)
		}
	}

	return mutatingWebhooks, validatingWebhooks, nil
}

func getWebhookNamespace(name string, webhookEnabled bool) *corev1.Namespace {
	ns := &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{
			Name:   name,
			Labels: map[string]string{},
		},
	}
	if webhookEnabled {
		ns.Labels[v1.CreatedBySkipNamespaceLabel] = v1.CreatedBySkipNamespaceLabelValue
	}
	return ns
}

func getIstioAmbientWebhookNamespace(name string, webhookEnabled bool) *corev1.Namespace {
	ns := &corev1.Namespace{
		Name: name,
		Labels: map[string]string{
			constants.IstioAmbientLabelKey: constants.IstioAmbientLabelValue,
		},
	}
	if webhookEnabled {
		ns.Labels[v1.CreatedBySkipNamespaceLabel] = v1.CreatedBySkipNamespaceLabelValue
	}
	return ns
}

var _ = Describe("Pod validating webhook", func() {
	It("does not block pod creation when pod is annotated correctly and AuthPolicy does not exists, because it lies in webhook disabled namespace", func() {
		ns := getWebhookNamespace("pod-webhook-create-succeeds-disabled-ns", false)
		skiperatorAppName := skiperatorAppName
		Expect(k8sClient.Create(ctx, ns)).To(Succeed())
		DeferCleanup(func() { _ = k8sClient.Delete(ctx, ns) })

		pod := &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "pod-webhook-create",
				Namespace: ns.Name,
				Annotations: map[string]string{
					v1.ZtoperatorVerifyAnnotationKey: v1.ZtoperatorVerifyAnnotationValue,
				},
			},
			Spec: corev1.PodSpec{
				Containers: []corev1.Container{{
					Name:  skiperatorAppName,
					Image: "nginx:stable",
				}},
			},
		}
		if pod.Labels == nil {
			pod.Labels = make(map[string]string)
		}
		pod.Labels[constants.SkiperatorApplicationRefLabel] = skiperatorAppName

		Expect(k8sClient.Create(ctx, pod)).To(Succeed())
	})

	It("does not block pod creation when pod is annotated correctly and AuthPolicy exists, but it lies in webhook disabled namespace", func() {
		ns := getWebhookNamespace("pod-webhook-create-failed-disabled-ns", false)
		skiperatorAppName := skiperatorAppName
		authPolicyName := authPolicyName
		Expect(k8sClient.Create(ctx, ns)).To(Succeed())
		DeferCleanup(func() { _ = k8sClient.Delete(ctx, ns) })

		authPolicy := ztoperatorv1.AuthPolicy{
			ObjectMeta: metav1.ObjectMeta{
				Name:      authPolicyName,
				Namespace: ns.GetName(),
			},
			Spec: ztoperatorv1.AuthPolicySpec{
				WellKnownURI: testWellKnownURI,
				AllowedAudiences: []ztoperatorv1.AllowedAudience{{
					Value: helperfunctions.Ptr("entraid_server"),
				}},
				Selector: ztoperatorv1.WorkloadSelector{
					MatchLabels: map[string]string{"app": skiperatorAppName},
				},
			},
		}
		Expect(k8sClient.Create(ctx, &authPolicy)).To(Succeed())
		authPolicy.Status.Ready = true
		Expect(k8sClient.Status().Update(ctx, &authPolicy)).To(Succeed())

		pod := &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "pod-webhook-create",
				Namespace: ns.Name,
				Annotations: map[string]string{
					v1.ZtoperatorVerifyAnnotationKey: v1.ZtoperatorVerifyAnnotationValue,
				},
			},
			Spec: corev1.PodSpec{
				Containers: []corev1.Container{{
					Name:  skiperatorAppName,
					Image: "nginx:stable",
				}},
			},
		}
		if pod.Labels == nil {
			pod.Labels = make(map[string]string)
		}
		pod.Labels[constants.SkiperatorApplicationRefLabel] = skiperatorAppName

		Expect(k8sClient.Create(ctx, pod)).To(Succeed())
	})

	It("does not create when pod is annotated correctly and authpolicy does not exist", func() {
		ns := getWebhookNamespace("pod-webhook-create-fail-ns", true)
		Expect(k8sClient.Create(ctx, ns)).To(Succeed())
		skiperatorAppName := skiperatorAppName
		DeferCleanup(func() { _ = k8sClient.Delete(ctx, ns) })

		pod := &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "pod-webhook-create",
				Namespace: ns.Name,
				Annotations: map[string]string{
					v1.ZtoperatorVerifyAnnotationKey: v1.ZtoperatorVerifyAnnotationValue,
				},
			},
			Spec: corev1.PodSpec{
				Containers: []corev1.Container{{
					Name:  skiperatorAppName,
					Image: "nginx:stable",
				}},
			},
		}
		if pod.Labels == nil {
			pod.Labels = make(map[string]string)
		}
		pod.Labels[constants.SkiperatorApplicationRefLabel] = skiperatorAppName

		Expect(k8sClient.Create(ctx, pod)).To(MatchError(ContainSubstring("no AuthPolicy resource was found for the corresponding Application")))
	})

	It("creates when pod is annotated correctly and authpolicy exists", func() {
		ns := getWebhookNamespace("pod-webhook-create-succeed-ns", true)
		skiperatorAppName := skiperatorAppName
		authPolicyName := authPolicyName
		Expect(k8sClient.Create(ctx, ns)).To(Succeed())
		DeferCleanup(func() { _ = k8sClient.Delete(ctx, ns) })

		authPolicy := ztoperatorv1.AuthPolicy{
			ObjectMeta: metav1.ObjectMeta{
				Name:      authPolicyName,
				Namespace: ns.GetName(),
			},
			Spec: ztoperatorv1.AuthPolicySpec{
				WellKnownURI: testWellKnownURI,
				AllowedAudiences: []ztoperatorv1.AllowedAudience{{
					Value: helperfunctions.Ptr("entraid_server"),
				}},
				Selector: ztoperatorv1.WorkloadSelector{
					MatchLabels: map[string]string{"app": skiperatorAppName},
				},
			},
		}
		Expect(k8sClient.Create(ctx, &authPolicy)).To(Succeed())
		authPolicy.Status.Ready = true
		Expect(k8sClient.Status().Update(ctx, &authPolicy)).To(Succeed())

		pod := &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "pod-webhook-create",
				Namespace: ns.Name,
				Annotations: map[string]string{
					v1.ZtoperatorVerifyAnnotationKey: v1.ZtoperatorVerifyAnnotationValue,
				},
			},
			Spec: corev1.PodSpec{
				Containers: []corev1.Container{{
					Name:  skiperatorAppName,
					Image: "nginx:stable",
				}},
			},
		}
		if pod.Labels == nil {
			pod.Labels = make(map[string]string)
		}
		pod.Labels[constants.SkiperatorApplicationRefLabel] = skiperatorAppName

		Expect(k8sClient.Create(ctx, pod)).To(Succeed())
	})

	It("does not create when pod is annotated correctly and authpolicy for different app exists", func() {
		ns := getWebhookNamespace("pod-webhook-different-app-ns", true)
		skiperatorAppName := skiperatorAppName
		authPolicyName := authPolicyName
		Expect(k8sClient.Create(ctx, ns)).To(Succeed())
		DeferCleanup(func() { _ = k8sClient.Delete(ctx, ns) })

		authPolicy := ztoperatorv1.AuthPolicy{
			ObjectMeta: metav1.ObjectMeta{
				Name:      authPolicyName,
				Namespace: ns.GetName(),
			},
			Spec: ztoperatorv1.AuthPolicySpec{
				WellKnownURI: testWellKnownURI,
				AllowedAudiences: []ztoperatorv1.AllowedAudience{{
					Value: helperfunctions.Ptr("entraid_server"),
				}},
				Selector: ztoperatorv1.WorkloadSelector{
					MatchLabels: map[string]string{"app": skiperatorAppName + "not"},
				},
			},
		}
		Expect(k8sClient.Create(ctx, &authPolicy)).To(Succeed())
		authPolicy.Status.Ready = true
		Expect(k8sClient.Status().Update(ctx, &authPolicy)).To(Succeed())

		pod := &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "pod-webhook-create",
				Namespace: ns.Name,
				Annotations: map[string]string{
					v1.ZtoperatorVerifyAnnotationKey: v1.ZtoperatorVerifyAnnotationValue,
				},
			},
			Spec: corev1.PodSpec{
				Containers: []corev1.Container{{
					Name:  skiperatorAppName,
					Image: "nginx:stable",
				}},
			},
		}
		if pod.Labels == nil {
			pod.Labels = make(map[string]string)
		}
		pod.Labels[constants.SkiperatorApplicationRefLabel] = skiperatorAppName

		Expect(k8sClient.Create(ctx, pod)).To(MatchError(ContainSubstring("no AuthPolicy resource was found for the corresponding Application")))
	})

	It("mounts the envoy secret in istio-proxy when pod is missing annotations (authPolicy has enabled autoLogin)", func() {
		ns := getWebhookNamespace("pod-webhook-invalid-annotations", true)
		skiperatorAppName := skiperatorAppName
		authPolicyName := authPolicyName
		Expect(k8sClient.Create(ctx, ns)).To(Succeed())
		DeferCleanup(func() { _ = k8sClient.Delete(ctx, ns) })

		authPolicy := ztoperatorv1.AuthPolicy{
			ObjectMeta: metav1.ObjectMeta{
				Name:      authPolicyName,
				Namespace: ns.GetName(),
			},
			Spec: ztoperatorv1.AuthPolicySpec{
				Enabled:      true,
				WellKnownURI: testWellKnownURI,
				AllowedAudiences: []ztoperatorv1.AllowedAudience{{
					Value: helperfunctions.Ptr("entraid_server"),
				}},
				Selector: ztoperatorv1.WorkloadSelector{
					MatchLabels: map[string]string{"app": skiperatorAppName},
				},
				AutoLogin: &ztoperatorv1.AutoLogin{
					Enabled: true,
					Scopes:  []string{"openid"},
				},
				OAuthCredentials: &ztoperatorv1.OAuthCredentials{
					SecretRef:       "secret",
					ClientSecretKey: "CLIENT_ID",
					ClientIDKey:     "CLIENT_SECRET",
				},
			},
		}
		Expect(k8sClient.Create(ctx, &authPolicy)).To(Succeed())
		authPolicy.Status.Ready = true
		Expect(k8sClient.Status().Update(ctx, &authPolicy)).To(Succeed())

		pod := &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "pod-webhook-create",
				Namespace: ns.Name,
				Labels: map[string]string{
					constants.SkiperatorApplicationRefLabel: skiperatorAppName,
				},
				Annotations: map[string]string{
					v1.ZtoperatorVerifyAnnotationKey: v1.ZtoperatorVerifyAnnotationValue,
					v1.ZtoperatorInjectAnnotationKey: v1.ZtoperatorInjectAnnotationValue,
				},
			},
			Spec: corev1.PodSpec{
				// Stand-in for the sidecar Istio's injector has already added when our webhook runs.
				Containers: []corev1.Container{
					{Name: skiperatorAppName, Image: "nginx:stable"},
					{Name: "istio-proxy", Image: "nginx:stable"},
				},
			},
		}
		if pod.Labels == nil {
			pod.Labels = make(map[string]string)
		}
		pod.Labels[constants.SkiperatorApplicationRefLabel] = skiperatorAppName

		Expect(k8sClient.Create(ctx, pod)).To(Succeed())
		Expect(pod.Spec.Volumes).To(HaveLen(1))
		Expect(pod.Spec.Volumes[0].Secret.SecretName).To(Equal(names.EnvoySecret(authPolicyName)))
		Expect(pod.Spec.Containers).To(ContainElement(SatisfyAll(
			HaveField("Name", "istio-proxy"),
			HaveField("VolumeMounts", ContainElement(HaveField("MountPath", "/etc/istio/config"))),
		)))

		// Without the inject annotation nothing is mounted, so the verify annotation rejects the pod.
		verifyOnlyPod := pod.DeepCopy()
		verifyOnlyPod.ResourceVersion = ""
		verifyOnlyPod.Name = "pod-webhook-verify-only"
		delete(verifyOnlyPod.Annotations, v1.ZtoperatorInjectAnnotationKey)
		verifyOnlyPod.Spec = corev1.PodSpec{Containers: []corev1.Container{{Name: skiperatorAppName, Image: "nginx:stable"}}}
		Expect(k8sClient.Create(ctx, verifyOnlyPod)).To(MatchError(ContainSubstring("is not mounted at '/etc/istio/config'")))

		blockedPod := pod.DeepCopy()
		blockedPod.ResourceVersion = ""
		blockedPod.Name = "pod-webhook-no-sidecar"
		blockedPod.Labels["sidecar.istio.io/inject"] = "false"
		blockedPod.Spec = corev1.PodSpec{Containers: []corev1.Container{{Name: skiperatorAppName, Image: "nginx:stable"}}}
		Expect(k8sClient.Create(ctx, blockedPod)).To(MatchError(ContainSubstring("opts out of Istio sidecar injection")))

		// Istio annotations alone are not enough: without an injected istio-proxy mounting the secret, the pod is rejected.
		annotatedPod := pod.DeepCopy()
		annotatedPod.ResourceVersion = ""
		annotatedPod.Name = "pod-webhook-annotations-only"
		annotatedPod.Annotations["sidecar.istio.io/userVolume"] = "[]"
		annotatedPod.Spec = corev1.PodSpec{Containers: []corev1.Container{{Name: skiperatorAppName, Image: "nginx:stable"}}}
		Expect(k8sClient.Create(ctx, annotatedPod)).To(MatchError(ContainSubstring("is not mounted at '/etc/istio/config' in the istio-proxy container")))
	})

	When("the pod is Istio Ambient enabled", func() {
		BeforeEach(func() {
			Expect(os.Setenv("ZTOPERATOR_FEATURE_ISTIO_AMBIENT", "true")).To(Succeed())
			Expect(config.Load()).To(Succeed())
			DeferCleanup(func() {
				Expect(os.Unsetenv("ZTOPERATOR_FEATURE_ISTIO_AMBIENT")).To(Succeed())
				Expect(config.Load()).To(Succeed())
			})
		})

		It("creates a pod even when it is missing annotations (authPolicy has enabled autoLogin)", func() {
			ns := getIstioAmbientWebhookNamespace(
				"pod-webhook-istio-ambient-invalid-annotations",
				true,
			)
			skiperatorAppName := skiperatorAppName
			authPolicyName := authPolicyName
			Expect(k8sClient.Create(ctx, ns)).To(Succeed())
			DeferCleanup(func() { _ = k8sClient.Delete(ctx, ns) })

			authPolicy := ztoperatorv1.AuthPolicy{
				Name:      authPolicyName,
				Namespace: ns.GetName(),
				Spec: ztoperatorv1.AuthPolicySpec{
					WellKnownURI: testWellKnownURI,
					AllowedAudiences: []ztoperatorv1.AllowedAudience{{
						Value: helperfunctions.Ptr("entraid_server"),
					}},
					Selector: ztoperatorv1.WorkloadSelector{
						MatchLabels: map[string]string{"app": skiperatorAppName},
					},
					AutoLogin: &ztoperatorv1.AutoLogin{
						Enabled: true,
						Scopes:  []string{"openid"},
					},
					OAuthCredentials: &ztoperatorv1.OAuthCredentials{
						SecretRef:       "secret",
						ClientSecretKey: "CLIENT_ID",
						ClientIDKey:     "CLIENT_SECRET",
					},
				},
			}
			Expect(k8sClient.Create(ctx, &authPolicy)).To(Succeed())
			authPolicy.Status.Ready = true
			Expect(k8sClient.Status().Update(ctx, &authPolicy)).To(Succeed())

			pod := &corev1.Pod{
				Name:      "pod-webhook-create",
				Namespace: ns.Name,
				Labels: map[string]string{
					constants.SkiperatorApplicationRefLabel: skiperatorAppName,
				},
				Annotations: map[string]string{
					v1.ZtoperatorVerifyAnnotationKey: v1.ZtoperatorVerifyAnnotationValue,
				},
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{{
						Name:  skiperatorAppName,
						Image: "nginx:stable",
					}},
				},
			}
			if pod.Labels == nil {
				pod.Labels = make(map[string]string)
			}
			pod.Labels[constants.SkiperatorApplicationRefLabel] = skiperatorAppName

			Expect(k8sClient.Create(ctx, pod)).To(Succeed())
		})
	})
})

var _ = Describe("Pod webhook annotation handling and validation", func() {
	newPod := func(namespace string, annotations map[string]string) *corev1.Pod {
		return &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:        "pod-webhook-annotations",
				Namespace:   namespace,
				Annotations: annotations,
				Labels:      map[string]string{constants.SkiperatorApplicationRefLabel: skiperatorAppName},
			},
			Spec: corev1.PodSpec{
				Containers: []corev1.Container{{Name: skiperatorAppName, Image: "nginx:stable"}},
			},
		}
	}

	newNamespace := func(name string) *corev1.Namespace {
		ns := getWebhookNamespace(name, true)
		Expect(k8sClient.Create(ctx, ns)).To(Succeed())
		DeferCleanup(func() { _ = k8sClient.Delete(ctx, ns) })
		return ns
	}

	for _, key := range []string{v1.ZtoperatorInjectAnnotationKey, v1.ZtoperatorVerifyAnnotationKey} {
		It("rejects a pod where "+key+" has a value other than true or false", func() {
			ns := newNamespace("pod-webhook-invalid-" + path.Base(key))
			pod := newPod(ns.Name, map[string]string{key: "yes"})

			Expect(k8sClient.Create(ctx, pod)).To(MatchError(ContainSubstring(
				"invalid value \"yes\" for annotation " + key,
			)))
		})
	}

	It("rejects a pod with an unsupported annotation under the Ztoperator prefix", func() {
		ns := newNamespace("pod-webhook-annotation-unknown-key-ns")
		pod := newPod(ns.Name, map[string]string{v1.ZtoperatorWebhookAnnotationPrefix + "does-not-exist": "true"})

		Expect(k8sClient.Create(ctx, pod)).To(MatchError(ContainSubstring(
			"unsupported annotation " + v1.ZtoperatorWebhookAnnotationPrefix + "does-not-exist",
		)))
	})

	createAuthPolicy := func(namespace string, autoLogin bool) {
		authPolicy := ztoperatorv1.AuthPolicy{
			ObjectMeta: metav1.ObjectMeta{Name: authPolicyName, Namespace: namespace},
			Spec: ztoperatorv1.AuthPolicySpec{
				Enabled:      true,
				WellKnownURI: testWellKnownURI,
				AllowedAudiences: []ztoperatorv1.AllowedAudience{{
					Value: helperfunctions.Ptr("entraid_server"),
				}},
				Selector: ztoperatorv1.WorkloadSelector{
					MatchLabels: map[string]string{"app": skiperatorAppName},
				},
			},
		}
		if autoLogin {
			authPolicy.Spec.AutoLogin = &ztoperatorv1.AutoLogin{Enabled: true, Scopes: []string{"openid"}}
			authPolicy.Spec.OAuthCredentials = &ztoperatorv1.OAuthCredentials{
				SecretRef:       "secret",
				ClientSecretKey: "CLIENT_SECRET",
				ClientIDKey:     "CLIENT_ID",
			}
		}
		Expect(k8sClient.Create(ctx, &authPolicy)).To(Succeed())
		authPolicy.Status.Ready = true
		Expect(k8sClient.Status().Update(ctx, &authPolicy)).To(Succeed())
	}

	withIstioProxyMountingEnvoySecret := func(pod *corev1.Pod) *corev1.Pod {
		pod.Spec.Volumes = []corev1.Volume{{
			Name:         "envoy-secret",
			VolumeSource: corev1.VolumeSource{Secret: &corev1.SecretVolumeSource{SecretName: names.EnvoySecret(authPolicyName)}},
		}}
		pod.Spec.Containers = append(pod.Spec.Containers, corev1.Container{
			Name:         "istio-proxy",
			Image:        "nginx:stable",
			VolumeMounts: []corev1.VolumeMount{{Name: "envoy-secret", MountPath: constants.EnvoyOAuth2CredentialsDirectory}},
		})
		return pod
	}

	// The validating webhook validates the final pod when either annotation is "true".
	for _, key := range []string{v1.ZtoperatorInjectAnnotationKey, v1.ZtoperatorVerifyAnnotationKey} {
		suffix := path.Base(key)
		enabled := map[string]string{key: "true"}

		It("rejects a pod when "+key+" is true and no AuthPolicy exists", func() {
			ns := newNamespace("pod-webhook-no-authpolicy-" + suffix)

			Expect(k8sClient.Create(ctx, newPod(ns.Name, enabled))).To(MatchError(ContainSubstring(
				"no AuthPolicy resource was found for the corresponding Application",
			)))
		})

		It("rejects a pod that opts out of sidecar injection when "+key+" is true", func() {
			ns := newNamespace("pod-webhook-no-sidecar-" + suffix)
			createAuthPolicy(ns.Name, false)
			pod := newPod(ns.Name, map[string]string{key: "true", validation.IstioInjectKey: "false"})

			Expect(k8sClient.Create(ctx, pod)).To(MatchError(ContainSubstring("opts out of Istio sidecar injection")))
		})

		It("rejects a pod without the envoy secret mounted in istio-proxy when "+key+" is true and autoLogin is enabled", func() {
			ns := newNamespace("pod-webhook-no-mount-" + suffix)
			createAuthPolicy(ns.Name, true)

			Expect(k8sClient.Create(ctx, newPod(ns.Name, enabled))).To(MatchError(ContainSubstring(
				"is not mounted at '/etc/istio/config' in the istio-proxy container",
			)))
		})

		It("allows a pod with the envoy secret mounted in istio-proxy when "+key+" is true and autoLogin is enabled", func() {
			ns := newNamespace("pod-webhook-mounted-" + suffix)
			createAuthPolicy(ns.Name, true)

			Expect(k8sClient.Create(ctx, withIstioProxyMountingEnvoySecret(newPod(ns.Name, enabled)))).To(Succeed())
		})

		It("allows a pod without any mount when "+key+" is true and autoLogin is disabled", func() {
			ns := newNamespace("pod-webhook-no-autologin-" + suffix)
			createAuthPolicy(ns.Name, false)

			Expect(k8sClient.Create(ctx, newPod(ns.Name, enabled))).To(Succeed())
		})

		It("does not validate the pod when "+key+" is false", func() {
			ns := newNamespace("pod-webhook-false-" + suffix)
			pod := newPod(ns.Name, map[string]string{key: "false", validation.IstioInjectKey: "false"})

			Expect(k8sClient.Create(ctx, pod)).To(Succeed())
		})
	}
})

var _ = Describe("AuthPolicy validating webhook", func() {
	It("allows a valid AuthPolicy on create", func() {
		authPolicy := newWebhookAuthPolicy("authpolicy-webhook-valid-create", testWellKnownURI)
		DeferCleanup(func() { _ = k8sClient.Delete(ctx, authPolicy) })

		Expect(k8sClient.Create(ctx, authPolicy)).To(Succeed())
	})

	It("allows an AuthPolicy whose audience Secret does not exist yet", func() {
		authPolicy := newWebhookAuthPolicy("authpolicy-webhook-missing-audience", testWellKnownURI)
		authPolicy.Spec.AllowedAudiences = []ztoperatorv1.AllowedAudience{{
			ValueFrom: &ztoperatorv1.ValueFrom{
				SecretKeyRef: &ztoperatorv1.KeyRef{Name: "missing-secret", Key: "audience"},
			},
		}}

		DeferCleanup(func() { _ = k8sClient.Delete(ctx, authPolicy) })

		Expect(k8sClient.Create(ctx, authPolicy)).To(Succeed())
	})

	It("rejects an AuthPolicy without audiences when the identity provider requires them", func() {
		authPolicy := newWebhookAuthPolicy("authpolicy-webhook-audience-required", testWellKnownURI)
		authPolicy.Spec.AllowedAudiences = nil

		err := k8sClient.Create(ctx, authPolicy)

		Expect(err).To(MatchError(ContainSubstring("allowedAudiences must be non-empty")))
	})

	It("allows an AuthPolicy without audiences when the identity provider does not require them", func() {
		authPolicy := newWebhookAuthPolicy("authpolicy-webhook-audience-optional", testOptionalWellKnownURI)
		authPolicy.Spec.AllowedAudiences = nil
		DeferCleanup(func() { _ = k8sClient.Delete(ctx, authPolicy) })

		Expect(k8sClient.Create(ctx, authPolicy)).To(Succeed())
	})

	It("rejects an AuthPolicy whose wellKnownURI is not in the allowlist on create", func() {
		authPolicy := newWebhookAuthPolicy(
			"authpolicy-webhook-disallowed-create",
			"https://not-configured.example.com/.well-known/openid-configuration",
		)

		err := k8sClient.Create(ctx, authPolicy)

		Expect(err).To(MatchError(ContainSubstring("is not in the configured allowlist")))
	})

	It("rejects an AuthPolicy with invalid paths on create", func() {
		authPolicy := newWebhookAuthPolicy("authpolicy-webhook-invalid-path-create", testWellKnownURI)
		authPolicy.Spec.AuthRules = &[]ztoperatorv1.RequestAuthRule{{
			RequestMatcher: ztoperatorv1.RequestMatcher{Paths: []string{"/api?query"}},
		}}

		err := k8sClient.Create(ctx, authPolicy)

		Expect(err).To(MatchError(ContainSubstring("invalid string literal")))
	})

	It("rejects an invalid wellKnownURI on update", func() {
		authPolicy := newWebhookAuthPolicy("authpolicy-webhook-invalid-update", testWellKnownURI)
		Expect(k8sClient.Create(ctx, authPolicy)).To(Succeed())
		DeferCleanup(func() { _ = k8sClient.Delete(ctx, authPolicy) })

		authPolicy.Spec.WellKnownURI = "https://not-configured.example.com/.well-known/openid-configuration"

		err := k8sClient.Update(ctx, authPolicy)

		Expect(err).To(MatchError(ContainSubstring("is not in the configured allowlist")))
	})

	It("allows a valid AuthPolicy update", func() {
		authPolicy := newWebhookAuthPolicy("authpolicy-webhook-valid-update", testWellKnownURI)
		Expect(k8sClient.Create(ctx, authPolicy)).To(Succeed())
		DeferCleanup(func() { _ = k8sClient.Delete(ctx, authPolicy) })

		authPolicy.Spec.AuthRules = &[]ztoperatorv1.RequestAuthRule{{
			RequestMatcher: ztoperatorv1.RequestMatcher{Paths: []string{"/admin"}},
		}}

		Expect(k8sClient.Update(ctx, authPolicy)).To(Succeed())
	})
})

func newWebhookAuthPolicy(name, wellKnownURI string) *ztoperatorv1.AuthPolicy {
	return &ztoperatorv1.AuthPolicy{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "default"},
		Spec: ztoperatorv1.AuthPolicySpec{
			Enabled:      true,
			WellKnownURI: wellKnownURI,
			AllowedAudiences: []ztoperatorv1.AllowedAudience{{
				Value: helperfunctions.Ptr("entraid_server"),
			}},
			Selector: ztoperatorv1.WorkloadSelector{
				MatchLabels: map[string]string{"app": "application"},
			},
		},
	}
}
