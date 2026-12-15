package controller_test

import (
	"context"
	"os"
	"strings"

	ztoperatorv1alpha1 "github.com/kartverket/ztoperator/api/v1alpha1"
	"github.com/kartverket/ztoperator/internal/controller"
	"github.com/kartverket/ztoperator/internal/names"
	"github.com/kartverket/ztoperator/pkg/config"
	"github.com/kartverket/ztoperator/pkg/constants"
	"github.com/kartverket/ztoperator/pkg/helperfunctions"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	istiotypev1beta1 "istio.io/api/type/v1beta1"
	v1alpha4 "istio.io/client-go/pkg/apis/networking/v1alpha3"
	securityv1 "istio.io/client-go/pkg/apis/security/v1"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	k8sevents "k8s.io/client-go/tools/events"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

var _ = Describe("AuthPolicy Controller Reconcile", func() {
	var (
		testCtx    context.Context
		testScheme *runtime.Scheme
		fakeClient client.Client
		reconciler *controller.AuthPolicyReconciler
	)

	const (
		namespace = "test-controller"
		appName   = "my-app"
	)

	BeforeEach(func() {
		testCtx = context.Background()

		testScheme = runtime.NewScheme()
		Expect(ztoperatorv1alpha1.AddToScheme(testScheme)).To(Succeed())
		Expect(v1alpha4.AddToScheme(testScheme)).To(Succeed())
		Expect(securityv1.AddToScheme(testScheme)).To(Succeed())
		Expect(corev1.AddToScheme(testScheme)).To(Succeed())
		Expect(appsv1.AddToScheme(testScheme)).To(Succeed())

		authPolicy := &ztoperatorv1alpha1.AuthPolicy{
			ObjectMeta: metav1.ObjectMeta{
				Name:       appName,
				Namespace:  namespace,
				Generation: 1,
			},
			Spec: ztoperatorv1alpha1.AuthPolicySpec{
				Enabled:      true,
				WellKnownURI: "http://mock-oauth2.auth:8080/entraid/.well-known/openid-configuration",
				AllowedAudiences: []ztoperatorv1alpha1.AllowedAudience{{
					Value: helperfunctions.Ptr("test-audience"),
				}},
				Selector: ztoperatorv1alpha1.WorkloadSelector{
					MatchLabels: map[string]string{"app": appName},
				},
			},
		}

		fakeClient = fake.NewClientBuilder().
			WithScheme(testScheme).
			WithObjects(authPolicy).
			WithStatusSubresource(authPolicy).
			Build()

		reconciler = &controller.AuthPolicyReconciler{
			Client:   fakeClient,
			Scheme:   testScheme,
			Recorder: k8sevents.NewFakeRecorder(100),
		}
	})

	Context("a simple enabled AuthPolicy without auto-login", func() {
		It("creates auth resources, skips auto-login resources, and reports Ready status", func() {
			result, err := reconciler.Reconcile(testCtx, ctrl.Request{
				NamespacedName: types.NamespacedName{Name: appName, Namespace: namespace},
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(result).To(Equal(ctrl.Result{}))

			ra := &securityv1.RequestAuthentication{}
			Expect(fakeClient.Get(testCtx, types.NamespacedName{Name: appName, Namespace: namespace}, ra)).To(Succeed())
			Expect(ra.Spec.GetJwtRules()).To(HaveLen(1))
			Expect(ra.Spec.GetJwtRules()[0].GetIssuer()).To(Equal("http://mock-oauth2.auth:8080/entraid"))
			Expect(ra.Spec.GetJwtRules()[0].GetJwksUri()).To(Equal("http://mock-oauth2.auth:8080/entraid/jwks"))
			Expect(ra.Spec.GetSelector().GetMatchLabels()).To(Equal(map[string]string{"app": appName}))

			owner := &ztoperatorv1alpha1.AuthPolicy{}
			Expect(fakeClient.Get(testCtx, types.NamespacedName{Name: appName, Namespace: namespace}, owner)).To(Succeed())
			Expect(metav1.IsControlledBy(ra, owner)).To(BeTrue())

			requirePolicy := &securityv1.AuthorizationPolicy{}
			Expect(fakeClient.Get(testCtx, types.NamespacedName{
				Name:      names.RequirePolicy(appName),
				Namespace: namespace,
			}, requirePolicy)).To(Succeed())
			Expect(metav1.IsControlledBy(requirePolicy, owner)).To(BeTrue())

			ef := &v1alpha4.EnvoyFilter{}
			efErr := fakeClient.Get(testCtx, types.NamespacedName{Name: names.EnvoyFilter(appName), Namespace: namespace}, ef)
			Expect(apierrors.IsNotFound(efErr)).To(BeTrue())

			envoySecret := &corev1.Secret{}
			secretErr := fakeClient.Get(
				testCtx,
				types.NamespacedName{Name: names.EnvoySecret(appName), Namespace: namespace},
				envoySecret,
			)
			Expect(apierrors.IsNotFound(secretErr)).To(BeTrue())

			denyPolicy := &securityv1.AuthorizationPolicy{}
			denyErr := fakeClient.Get(testCtx, types.NamespacedName{Name: names.DenyPolicy(appName), Namespace: namespace}, denyPolicy)
			Expect(apierrors.IsNotFound(denyErr)).To(BeTrue())

			ignorePolicy := &securityv1.AuthorizationPolicy{}
			ignoreErr := fakeClient.Get(testCtx, types.NamespacedName{Name: names.IgnorePolicy(appName), Namespace: namespace}, ignorePolicy)
			Expect(apierrors.IsNotFound(ignoreErr)).To(BeTrue())

			updatedPolicy := &ztoperatorv1alpha1.AuthPolicy{}
			Expect(fakeClient.Get(testCtx, types.NamespacedName{Name: appName, Namespace: namespace}, updatedPolicy)).To(Succeed())
			Expect(updatedPolicy.Status.Phase).To(Equal(ztoperatorv1alpha1.PhaseReady))
			Expect(updatedPolicy.Status.Ready).To(BeTrue())
			Expect(updatedPolicy.Status.ObservedGeneration).To(Equal(int64(1)))
		})
	})

	Context("when a resolved audience reference is deleted", func() {
		It("sets Failed status and keeps the last successfully reconciled resources", func() {
			secret := &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{Name: "audience-secret", Namespace: namespace},
				Data:       map[string][]byte{"audience": []byte("resolved-audience")},
			}
			Expect(fakeClient.Create(testCtx, secret)).To(Succeed())

			authPolicy := &ztoperatorv1alpha1.AuthPolicy{}
			policyKey := types.NamespacedName{Name: appName, Namespace: namespace}
			Expect(fakeClient.Get(testCtx, policyKey, authPolicy)).To(Succeed())
			authPolicy.Spec.AllowedAudiences = []ztoperatorv1alpha1.AllowedAudience{{
				ValueFrom: &ztoperatorv1alpha1.ValueFrom{
					SecretKeyRef: &ztoperatorv1alpha1.KeyRef{Name: secret.Name, Key: "audience"},
				},
			}}
			Expect(fakeClient.Update(testCtx, authPolicy)).To(Succeed())

			request := ctrl.Request{NamespacedName: policyKey}
			_, err := reconciler.Reconcile(testCtx, request)
			Expect(err).NotTo(HaveOccurred())

			requestAuthentication := &securityv1.RequestAuthentication{}
			Expect(fakeClient.Get(testCtx, policyKey, requestAuthentication)).To(Succeed())
			Expect(requestAuthentication.Spec.JwtRules[0].Audiences).To(Equal([]string{"resolved-audience"}))

			Expect(fakeClient.Delete(testCtx, secret)).To(Succeed())

			_, err = reconciler.Reconcile(testCtx, request)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("failed to resolve audiences"))

			updatedPolicy := &ztoperatorv1alpha1.AuthPolicy{}
			Expect(fakeClient.Get(testCtx, policyKey, updatedPolicy)).To(Succeed())
			Expect(updatedPolicy.Status.Phase).To(Equal(ztoperatorv1alpha1.PhaseFailed))

			unchangedRequestAuthentication := &securityv1.RequestAuthentication{}
			Expect(fakeClient.Get(testCtx, policyKey, unchangedRequestAuthentication)).To(Succeed())
			Expect(unchangedRequestAuthentication.Spec.JwtRules[0].Audiences).
				To(Equal([]string{"resolved-audience"}))
		})
	})

	Context("when child resource names are taken by resources not owned by the AuthPolicy", func() {
		policyKey := types.NamespacedName{Name: appName, Namespace: namespace}

		It("leaves a foreign resource that is not desired untouched and reports Ready status", func() {
			foreignEnvoyFilter := &v1alpha4.EnvoyFilter{
				ObjectMeta: metav1.ObjectMeta{Name: names.EnvoyFilter(appName), Namespace: namespace},
			}
			foreignEnvoyFilter.Spec.Priority = 42
			Expect(fakeClient.Create(testCtx, foreignEnvoyFilter)).To(Succeed())

			_, err := reconciler.Reconcile(testCtx, ctrl.Request{NamespacedName: policyKey})
			Expect(err).NotTo(HaveOccurred())

			envoyFilter := &v1alpha4.EnvoyFilter{}
			Expect(fakeClient.Get(testCtx, client.ObjectKeyFromObject(foreignEnvoyFilter), envoyFilter)).To(Succeed())
			Expect(envoyFilter.Spec.Priority).To(Equal(int32(42)))
			Expect(envoyFilter.OwnerReferences).To(BeEmpty())

			Expect(fakeClient.Get(testCtx, policyKey, &securityv1.RequestAuthentication{})).To(Succeed())

			updatedPolicy := &ztoperatorv1alpha1.AuthPolicy{}
			Expect(fakeClient.Get(testCtx, policyKey, updatedPolicy)).To(Succeed())
			Expect(updatedPolicy.Status.Phase).To(Equal(ztoperatorv1alpha1.PhaseReady))
		})

		It("leaves a foreign resource that should be updated untouched, reconciles the rest and reports Failed status",
			func() {
				foreignRequestAuthentication := &securityv1.RequestAuthentication{
					ObjectMeta: metav1.ObjectMeta{Name: appName, Namespace: namespace},
				}
				foreignRequestAuthentication.Spec.Selector = &istiotypev1beta1.WorkloadSelector{
					MatchLabels: map[string]string{"app": "foreign-app"},
				}
				Expect(fakeClient.Create(testCtx, foreignRequestAuthentication)).To(Succeed())

				_, _ = reconciler.Reconcile(testCtx, ctrl.Request{NamespacedName: policyKey})

				requestAuthentication := &securityv1.RequestAuthentication{}
				Expect(fakeClient.Get(testCtx, policyKey, requestAuthentication)).To(Succeed())
				Expect(requestAuthentication.Spec.GetSelector().GetMatchLabels()).
					To(Equal(map[string]string{"app": "foreign-app"}))
				Expect(requestAuthentication.Spec.GetJwtRules()).To(BeEmpty())
				Expect(requestAuthentication.OwnerReferences).To(BeEmpty())

				Expect(fakeClient.Get(testCtx, types.NamespacedName{
					Name:      names.RequirePolicy(appName),
					Namespace: namespace,
				}, &securityv1.AuthorizationPolicy{})).To(Succeed())

				updatedPolicy := &ztoperatorv1alpha1.AuthPolicy{}
				Expect(fakeClient.Get(testCtx, policyKey, updatedPolicy)).To(Succeed())
				Expect(updatedPolicy.Status.Phase).To(Equal(ztoperatorv1alpha1.PhaseFailed))
				Expect(updatedPolicy.Status.Ready).To(BeFalse())
				condition := meta.FindStatusCondition(updatedPolicy.Status.Conditions, "RequestAuthentication-"+appName)
				Expect(condition).NotTo(BeNil())
				Expect(condition.Status).To(Equal(metav1.ConditionFalse))
				Expect(condition.Reason).To(Equal("Error"))
				Expect(condition.Message).To(ContainSubstring("not owned by AuthPolicy"))
			})
	})

	Context("when audiences are given as values and ConfigMap/Secret references", func() {
		policyKey := types.NamespacedName{Name: appName, Namespace: namespace}

		expectAudiences := func(expected ...string) {
			requestAuthentication := &securityv1.RequestAuthentication{}
			Expect(fakeClient.Get(testCtx, policyKey, requestAuthentication)).To(Succeed())
			Expect(requestAuthentication.Spec.GetJwtRules()[0].GetAudiences()).To(Equal(expected))

			requirePolicy := &securityv1.AuthorizationPolicy{}
			Expect(fakeClient.Get(testCtx, types.NamespacedName{
				Name:      names.RequirePolicy(appName),
				Namespace: namespace,
			}, requirePolicy)).To(Succeed())
			when := requirePolicy.Spec.GetRules()[0].GetWhen()
			Expect(when[1].GetKey()).To(Equal("request.auth.claims[aud]"))
			Expect(when[1].GetValues()).To(Equal(expected))
		}

		It("keeps the resources in sync with the referenced values and rejects empty ones", func() {
			configMap := &corev1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{Name: "audience-configmap", Namespace: namespace},
				Data:       map[string]string{"AUDIENCE": "configmap-audience-v1"},
			}
			secret := &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{Name: "audience-secret", Namespace: namespace},
				Data:       map[string][]byte{"AUDIENCE": []byte("secret-audience-v1")},
			}
			Expect(fakeClient.Create(testCtx, configMap)).To(Succeed())
			Expect(fakeClient.Create(testCtx, secret)).To(Succeed())

			authPolicy := &ztoperatorv1alpha1.AuthPolicy{}
			Expect(fakeClient.Get(testCtx, policyKey, authPolicy)).To(Succeed())
			authPolicy.Spec.AllowedAudiences = []ztoperatorv1alpha1.AllowedAudience{
				{Value: helperfunctions.Ptr("inline-audience")},
				{ValueFrom: &ztoperatorv1alpha1.ValueFrom{
					ConfigMapKeyRef: &ztoperatorv1alpha1.KeyRef{Name: configMap.Name, Key: "AUDIENCE"},
				}},
				{ValueFrom: &ztoperatorv1alpha1.ValueFrom{
					SecretKeyRef: &ztoperatorv1alpha1.KeyRef{Name: secret.Name, Key: "AUDIENCE"},
				}},
			}
			Expect(fakeClient.Update(testCtx, authPolicy)).To(Succeed())

			request := ctrl.Request{NamespacedName: policyKey}
			_, err := reconciler.Reconcile(testCtx, request)
			Expect(err).NotTo(HaveOccurred())
			expectAudiences("inline-audience", "configmap-audience-v1", "secret-audience-v1")

			By("updating the referenced ConfigMap")
			configMap.Data["AUDIENCE"] = "configmap-audience-v2"
			Expect(fakeClient.Update(testCtx, configMap)).To(Succeed())
			_, err = reconciler.Reconcile(testCtx, request)
			Expect(err).NotTo(HaveOccurred())
			expectAudiences("inline-audience", "configmap-audience-v2", "secret-audience-v1")

			By("updating the referenced Secret")
			secret.Data["AUDIENCE"] = []byte("secret-audience-v2")
			Expect(fakeClient.Update(testCtx, secret)).To(Succeed())
			_, err = reconciler.Reconcile(testCtx, request)
			Expect(err).NotTo(HaveOccurred())
			expectAudiences("inline-audience", "configmap-audience-v2", "secret-audience-v2")

			for _, emptyValue := range []func(){
				func() {
					configMap.Data["AUDIENCE"] = ""
					Expect(fakeClient.Update(testCtx, configMap)).To(Succeed())
				},
				func() {
					configMap.Data["AUDIENCE"] = "configmap-audience-v2"
					Expect(fakeClient.Update(testCtx, configMap)).To(Succeed())
					secret.Data["AUDIENCE"] = []byte{}
					Expect(fakeClient.Update(testCtx, secret)).To(Succeed())
				},
			} {
				By("emptying a referenced value")
				emptyValue()
				_, err = reconciler.Reconcile(testCtx, request)
				Expect(err).To(MatchError(ContainSubstring("is empty or missing")))

				updatedPolicy := &ztoperatorv1alpha1.AuthPolicy{}
				Expect(fakeClient.Get(testCtx, policyKey, updatedPolicy)).To(Succeed())
				Expect(updatedPolicy.Status.Phase).To(Equal(ztoperatorv1alpha1.PhaseFailed))
				expectAudiences("inline-audience", "configmap-audience-v2", "secret-audience-v2")
			}
		})
	})

	Context("when the AuthPolicy selects an Istio Ambient enrolled workload", func() {
		policyKey := types.NamespacedName{Name: appName, Namespace: namespace}

		BeforeEach(func() {
			Expect(os.Setenv("ZTOPERATOR_FEATURE_ISTIO_AMBIENT", "true")).To(Succeed())
			Expect(config.Load()).To(Succeed())
			DeferCleanup(func() {
				Expect(os.Unsetenv("ZTOPERATOR_FEATURE_ISTIO_AMBIENT")).To(Succeed())
				Expect(config.Load()).To(Succeed())
			})
		})

		createAmbientWorkload := func() {
			Expect(fakeClient.Create(testCtx, &corev1.Namespace{
				Name:   namespace,
				Labels: map[string]string{constants.IstioAmbientLabelKey: constants.IstioAmbientLabelValue},
			})).To(Succeed())

			Expect(fakeClient.Create(testCtx, &appsv1.Deployment{
				Name:      appName,
				Namespace: namespace,
				Labels:    map[string]string{constants.SkiperatorApplicationRefLabel: appName},
				Spec: appsv1.DeploymentSpec{
					Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": appName}},
					Template: corev1.PodTemplateSpec{
						ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"app": appName}},
						Spec: corev1.PodSpec{
							Containers: []corev1.Container{{
								Name:  appName,
								Image: "empty",
								Ports: []corev1.ContainerPort{{
									Name:          constants.SkiperatorAppContainerPortName,
									ContainerPort: 8080,
								}},
							}},
						},
					},
				},
			})).To(Succeed())
		}

		expectNotFound := func(obj client.Object, name string) {
			err := fakeClient.Get(testCtx, types.NamespacedName{Name: name, Namespace: namespace}, obj)
			Expect(apierrors.IsNotFound(err)).To(BeTrue(), "expected %T %s to not exist", obj, name)
		}

		expectSidecarResourcesAbsent := func() {
			expectNotFound(&securityv1.RequestAuthentication{}, appName)
			expectNotFound(&securityv1.AuthorizationPolicy{}, names.DenyPolicy(appName))
			expectNotFound(&securityv1.AuthorizationPolicy{}, names.IgnorePolicy(appName))
			expectNotFound(&securityv1.AuthorizationPolicy{}, names.RequirePolicy(appName))
			expectNotFound(&v1alpha4.EnvoyFilter{}, names.EnvoyFilter(appName))
		}

		expectBootstrapConfigMap := func(owner *ztoperatorv1alpha1.AuthPolicy) {
			cm := &corev1.ConfigMap{}
			Expect(fakeClient.Get(testCtx, types.NamespacedName{
				Name:      names.EnvoyBootstrapConfigMap(appName),
				Namespace: namespace,
			}, cm)).To(Succeed())
			Expect(cm.Data).To(HaveKey(constants.EnvoyBootstrapConfigMapKey))
			Expect(cm.Data[constants.EnvoyBootstrapConfigMapKey]).NotTo(BeEmpty())
			Expect(metav1.IsControlledBy(cm, owner)).To(BeTrue())
		}

		reconcileAndGetPolicy := func() *ztoperatorv1alpha1.AuthPolicy {
			result, err := reconciler.Reconcile(testCtx, ctrl.Request{NamespacedName: policyKey})
			Expect(err).NotTo(HaveOccurred())
			Expect(result).To(Equal(ctrl.Result{}))

			updated := &ztoperatorv1alpha1.AuthPolicy{}
			Expect(fakeClient.Get(testCtx, policyKey, updated)).To(Succeed())
			return updated
		}

		When("and auto login is disabled", func() {
			It("creates a ONLY a ConfigMap holding the Envoy bootstrap configuration", func() {
				createAmbientWorkload()

				updated := reconcileAndGetPolicy()

				expectBootstrapConfigMap(updated)
				expectNotFound(&corev1.Secret{}, names.EnvoySecret(appName))
				expectSidecarResourcesAbsent()

				Expect(updated.Status.Phase).To(Equal(ztoperatorv1alpha1.PhaseReady))
				Expect(updated.Status.IstioAmbientConfig.Enabled).To(BeTrue())
				Expect(updated.Status.IstioAmbientConfig.EnvoyBootstrap.ConfigMapName).
					To(Equal(names.EnvoyBootstrapConfigMap(appName)))
			})
		})

		When("and auto login is enabled", func() {
			It("creates a ConfigMap holding the Envoy bootstrap configuration AND the Secret holding the OAuth credentials", func() {
				createAmbientWorkload()

				Expect(fakeClient.Create(testCtx, &corev1.Secret{
					Name: "oauth-credentials", Namespace: namespace,
					Data: map[string][]byte{
						"CLIENT_ID":     []byte("my-client-id"),
						"CLIENT_SECRET": []byte("my-client-secret"),
					},
				})).To(Succeed())

				authPolicy := &ztoperatorv1alpha1.AuthPolicy{}
				Expect(fakeClient.Get(testCtx, policyKey, authPolicy)).To(Succeed())
				authPolicy.Spec.AutoLogin = &ztoperatorv1alpha1.AutoLogin{Enabled: true}
				authPolicy.Spec.OAuthCredentials = &ztoperatorv1alpha1.OAuthCredentials{
					SecretRef:       "oauth-credentials",
					ClientIDKey:     "CLIENT_ID",
					ClientSecretKey: "CLIENT_SECRET",
				}
				Expect(fakeClient.Update(testCtx, authPolicy)).To(Succeed())

				updated := reconcileAndGetPolicy()

				expectBootstrapConfigMap(updated)

				envoySecret := &corev1.Secret{}
				Expect(fakeClient.Get(testCtx, types.NamespacedName{
					Name:      names.EnvoySecret(appName),
					Namespace: namespace,
				}, envoySecret)).To(Succeed())
				Expect(envoySecret.Data).To(HaveKey(constants.EnvoyOAuth2TokenSecretFileName))
				Expect(envoySecret.Data).To(HaveKey(constants.EnvoyOAuth2HmacSecretFileName))
				Expect(metav1.IsControlledBy(envoySecret, updated)).To(BeTrue())

				expectSidecarResourcesAbsent()

				Expect(updated.Status.Phase).To(Equal(ztoperatorv1alpha1.PhaseReady))
				Expect(updated.Status.IstioAmbientConfig.Enabled).To(BeTrue())
			})

			When("the OAuth credentials hold a private JWK", func() {
				const privateJwkWithAlg = `{"kty":"EC","kid":"test-key","crv":"P-256","alg":"ES256",` +
					`"x":"PYuI5ShhEUCEYQh5XF8k1iGqXwV3O7woKYGvj-6aeKA",` +
					`"y":"h2Vbpep2Kv8tCo6D2HSowCpquv39lUg7csHM8v5WEgg",` +
					`"d":"gF-axGvZ3hItLVcPVWDoNxeiSPU_2hIICK1kO7wWrQI"}`

				setUpPrivateJwkPolicy := func(privateJwk string) {
					createAmbientWorkload()

					Expect(fakeClient.Create(testCtx, &corev1.Secret{
						Name: "oauth-credentials", Namespace: namespace,
						Data: map[string][]byte{
							"CLIENT_ID":   []byte("my-client-id"),
							"PRIVATE_JWK": []byte(privateJwk),
						},
					})).To(Succeed())

					authPolicy := &ztoperatorv1alpha1.AuthPolicy{}
					Expect(fakeClient.Get(testCtx, policyKey, authPolicy)).To(Succeed())
					authPolicy.Spec.AutoLogin = &ztoperatorv1alpha1.AutoLogin{Enabled: true}
					authPolicy.Spec.WellKnownURI = "http://mock-oauth2.auth:8080/private-jwk/.well-known/openid-configuration"
					authPolicy.Spec.OAuthCredentials = &ztoperatorv1alpha1.OAuthCredentials{
						SecretRef:     "oauth-credentials",
						ClientIDKey:   "CLIENT_ID",
						PrivateJwkKey: "PRIVATE_JWK",
					}
					Expect(fakeClient.Update(testCtx, authPolicy)).To(Succeed())
				}

				It("creates the Envoy Secret and sets Ready status", func() {
					setUpPrivateJwkPolicy(privateJwkWithAlg)

					updated := reconcileAndGetPolicy()

					envoySecret := &corev1.Secret{}
					Expect(fakeClient.Get(testCtx, types.NamespacedName{
						Name:      names.EnvoySecret(appName),
						Namespace: namespace,
					}, envoySecret)).To(Succeed())
					Expect(envoySecret.Data).To(HaveKey(constants.EnvoyOAuth2TokenSecretFileName))
					Expect(updated.Status.Phase).To(Equal(ztoperatorv1alpha1.PhaseReady))
				})

				It("returns an error and creates no Envoy Secret when the JWK has no supported alg", func() {
					setUpPrivateJwkPolicy(strings.Replace(privateJwkWithAlg, `"alg":"ES256",`, "", 1))

					_, err := reconciler.Reconcile(testCtx, ctrl.Request{NamespacedName: policyKey})

					Expect(err).To(MatchError(ContainSubstring("unsupported signing algorithm")))
					expectNotFound(&corev1.Secret{}, names.EnvoySecret(appName))
				})
			})
		})
	})
})
