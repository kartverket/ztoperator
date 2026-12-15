package secret_test

import (
	"testing"

	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	tlsv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/transport_sockets/tls/v3"
	"github.com/kartverket/ztoperator/api/v1alpha1"
	"github.com/kartverket/ztoperator/pkg/constants"
	"github.com/kartverket/ztoperator/pkg/model"
	secretgen "github.com/kartverket/ztoperator/pkg/resourcegenerators/secret"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestGetDesiredReturnsNilWithoutAutoLogin(t *testing.T) {
	objectMeta := metav1.ObjectMeta{Name: "envoy-secret", Namespace: "default"}
	for _, spec := range []v1alpha1.AuthPolicySpec{
		{Enabled: false, AutoLogin: &v1alpha1.AutoLogin{Enabled: true}},
		{Enabled: true},
		{Enabled: true, AutoLogin: &v1alpha1.AutoLogin{Enabled: false}},
	} {
		scope := &model.Scope{AuthPolicy: v1alpha1.AuthPolicy{Spec: spec}}
		require.Nil(t, secretgen.GetDesired(scope, objectMeta))
	}
}

func TestGetDesiredWritesEnvoySdsSecrets(t *testing.T) {
	tokenSecret, err := model.GetTokenSecret(
		map[string][]byte{"CLIENT_SECRET": []byte("dummy_secret")}, "", "CLIENT_SECRET", "",
	)
	require.NoError(t, err)
	scope := &model.Scope{
		AuthPolicy: v1alpha1.AuthPolicy{Spec: v1alpha1.AuthPolicySpec{
			Enabled:   true,
			AutoLogin: &v1alpha1.AutoLogin{Enabled: true},
		}},
		OAuthCredentials: model.OAuthCredentials{
			HmacSecret: model.HmacSecret{Value: &tlsv3.Secret{
				Name: "hmac",
				Type: &tlsv3.Secret_GenericSecret{GenericSecret: &tlsv3.GenericSecret{
					Secret: &corev3.DataSource{Specifier: &corev3.DataSource_InlineBytes{InlineBytes: []byte("hmac")}},
				}},
			}},
			TokenSecret: *tokenSecret,
		},
	}
	objectMeta := metav1.ObjectMeta{Name: "envoy-secret", Namespace: "default"}

	result := secretgen.GetDesired(scope, objectMeta)

	require.NotNil(t, result)
	require.Equal(t, objectMeta, result.ObjectMeta)
	require.Equal(t, corev1.SecretTypeOpaque, result.Type)
	require.Equal(t, `resources:
- '@type': type.googleapis.com/envoy.extensions.transport_sockets.tls.v3.Secret
  generic_secret:
    secret:
      inline_string: dummy_secret
  name: token
`, string(result.Data[constants.EnvoyOAuth2TokenSecretFileName]))
	require.Equal(t, `resources:
- '@type': type.googleapis.com/envoy.extensions.transport_sockets.tls.v3.Secret
  generic_secret:
    secret:
      inline_bytes: aG1hYw==
  name: hmac
`, string(result.Data[constants.EnvoyOAuth2HmacSecretFileName]))
}
