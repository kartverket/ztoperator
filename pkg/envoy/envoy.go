package envoy

import (
	"errors"
	"slices"

	clusterv3 "github.com/envoyproxy/go-control-plane/envoy/config/cluster/v3"
	oauth2v3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/oauth2/v3"
	httpconnectionmanagerv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/network/http_connection_manager/v3"
	"github.com/kartverket/ztoperator/api/v1alpha1"
	"github.com/kartverket/ztoperator/internal/names"
	"github.com/kartverket/ztoperator/pkg/authrules"
	"github.com/kartverket/ztoperator/pkg/envoy/cluster"
	"github.com/kartverket/ztoperator/pkg/envoy/httpfilter"
	"github.com/kartverket/ztoperator/pkg/envoy/httpfilter/rbac"
	"github.com/kartverket/ztoperator/pkg/luascript"
	"github.com/kartverket/ztoperator/pkg/model"
	istionetworkingv1alpha3 "istio.io/api/networking/v1alpha3"
)

const (
	JwksClusterName          = "jwks"
	TokenEndpointClusterName = "token"
)

type HttpFiltersAndClusters interface {
	GetHttpFilters() []*httpconnectionmanagerv3.HttpFilter
	GetClusters() []*clusterv3.Cluster
}

type AutoLoginFiltersAndClusters struct {
	Lua          *httpconnectionmanagerv3.HttpFilter
	OAuth2       *httpconnectionmanagerv3.HttpFilter
	TokenCluster *clusterv3.Cluster
}

func (a *AutoLoginFiltersAndClusters) GetHttpFilters() []*httpconnectionmanagerv3.HttpFilter {
	if a == nil {
		return []*httpconnectionmanagerv3.HttpFilter{}
	}
	if a.Lua == nil || a.OAuth2 == nil {
		panic("AutoLoginFiltersAndClusters.Lua or AutoLoginFiltersAndClusters.OAuth2 is nil, this should never happen")
	}
	return []*httpconnectionmanagerv3.HttpFilter{a.Lua, a.OAuth2}
}
func (a *AutoLoginFiltersAndClusters) GetClusters() []*clusterv3.Cluster {
	if a == nil {
		return []*clusterv3.Cluster{}
	}
	if a.TokenCluster == nil {
		panic("AutoLoginFiltersAndClusters.TokenCluster is nil, this should never happen")
	}
	return []*clusterv3.Cluster{a.TokenCluster}
}

func (a AutoLoginFiltersAndClusters) ToEnvoyFilterConfigPatches() (
	*[]*istionetworkingv1alpha3.EnvoyFilter_EnvoyConfigObjectPatch,
	error,
) {
	configPatches := make([]*istionetworkingv1alpha3.EnvoyFilter_EnvoyConfigObjectPatch, 0, 3)
	for _, httpFilter := range a.GetHttpFilters() {
		if configPatch, err := HttpFilterToEnvoyFilterConfigPatch(httpFilter); err != nil {
			return nil, err
		} else {
			configPatches = append(configPatches, configPatch)
		}
	}
	for _, autoLoginCluster := range a.GetClusters() {
		if configPatch, err := ClusterToEnvoyFilterConfigPatch(autoLoginCluster); err != nil {
			return nil, err
		} else {
			configPatches = append(configPatches, configPatch)
		}
	}

	return &configPatches, nil
}

type JwtAuthenticationFiltersAndClusters struct {
	JwtAuthn    *httpconnectionmanagerv3.HttpFilter
	JwksCluster *clusterv3.Cluster
}

func (j *JwtAuthenticationFiltersAndClusters) GetHttpFilters() []*httpconnectionmanagerv3.HttpFilter {
	if j == nil {
		return []*httpconnectionmanagerv3.HttpFilter{}
	}
	if j.JwtAuthn == nil {
		panic("JwtAuthenticationFiltersAndClusters.JwtAuthn is nil, this should never happen")
	}
	return []*httpconnectionmanagerv3.HttpFilter{j.JwtAuthn}
}
func (j *JwtAuthenticationFiltersAndClusters) GetClusters() []*clusterv3.Cluster {
	if j == nil {
		return []*clusterv3.Cluster{}
	}
	if j.JwksCluster == nil {
		panic("JwtAuthenticationFiltersAndClusters.JwksCluster is nil, this should never happen")
	}
	return []*clusterv3.Cluster{j.JwksCluster}
}

// HttpFilterConfig holds the HTTP filters for the ambient Envoy ingress listener. Fields are listed in filter
// chain order, which GetHttpFilters must preserve:
//  1. auto-login (lua, oauth2) logs the user in and sets the Authorization header,
//  2. jwt_authn validates the token and writes its claims to dynamic metadata,
//  3. RBAC DENY rejects requests matching a deny rule, mirroring Istio's DENY-before-ALLOW precedence,
//  4. RBAC ALLOW rejects requests that match no allow rule.
//
// Each filter depends on the output of the ones before it. The router filter is appended last by the listener
type HttpFilterConfig struct {
	AutoLoginHttpFiltersAndClusters        *AutoLoginFiltersAndClusters
	JwtAuthenticationHttpFilterAndClusters *JwtAuthenticationFiltersAndClusters
	RbacDeny                               *httpconnectionmanagerv3.HttpFilter
	RbacAllow                              *httpconnectionmanagerv3.HttpFilter
}

func (e *HttpFilterConfig) GetHttpFilters() []*httpconnectionmanagerv3.HttpFilter {
	filters := slices.Concat(
		e.AutoLoginHttpFiltersAndClusters.GetHttpFilters(),
		e.JwtAuthenticationHttpFilterAndClusters.GetHttpFilters(),
	)
	if e.RbacDeny != nil {
		filters = append(filters, e.RbacDeny)
	}
	if e.RbacAllow != nil {
		filters = append(filters, e.RbacAllow)
	}

	return filters
}
func (e *HttpFilterConfig) GetClusters() []*clusterv3.Cluster {
	return slices.Concat(
		e.AutoLoginHttpFiltersAndClusters.GetClusters(),
		e.JwtAuthenticationHttpFilterAndClusters.GetClusters(),
	)
}

func GetEnvoyHttpFilterConfig(
	authPolicy v1alpha1.AuthPolicy,
	autoLoginConfig model.AutoLoginConfig,
	identityProviderUris model.IdentityProviderUris,
	audiences []string,
	clientID *string,
	authType oauth2v3.OAuth2Config_AuthType,
	privateKeyJwtConfig *oauth2v3.PrivateKeyJwtConfig,
	credentialsDirectory string,
) (*HttpFilterConfig, error) {
	envoyHttpFilterConfig := HttpFilterConfig{}
	if !authPolicy.Spec.Enabled {
		return &envoyHttpFilterConfig, nil
	}

	if autoLoginConfig.Enabled {
		autoLoginFiltersAndClusters, err := GetAutoLoginFiltersAndClusters(
			authPolicy,
			autoLoginConfig,
			identityProviderUris,
			clientID,
			authType,
			privateKeyJwtConfig,
			credentialsDirectory,
		)
		if err != nil {
			return nil, err
		}
		envoyHttpFilterConfig.AutoLoginHttpFiltersAndClusters = autoLoginFiltersAndClusters
	}
	var claimToHeaders []v1alpha1.ClaimToHeader
	if authPolicy.Spec.OutputClaimToHeaders != nil {
		claimToHeaders = *authPolicy.Spec.OutputClaimToHeaders
	}
	jwtAuthenticationFiltersAndClusters, err := GetJwtAuthenticationFiltersAndClusters(
		identityProviderUris.IssuerURI,
		identityProviderUris.JwksURI,
		audiences,
		claimToHeaders,
	)
	if err != nil {
		return nil, err
	}
	envoyHttpFilterConfig.JwtAuthenticationHttpFilterAndClusters = jwtAuthenticationFiltersAndClusters

	ruleSet := authrules.ResolveFrom(authPolicy, identityProviderUris, audiences)
	rbacFilters, err := rbac.FromRuleSet(ruleSet, rbac.PolicyNames{
		Deny:    names.DenyPolicy(authPolicy.Name),
		Ignore:  names.IgnorePolicy(authPolicy.Name),
		Require: names.RequirePolicy(authPolicy.Name),
	})
	if err != nil {
		return nil, err
	}
	if rbacFilters.Deny != nil {
		if envoyHttpFilterConfig.RbacDeny, err = httpfilter.RbacHttpFilter(rbacFilters.Deny); err != nil {
			return nil, err
		}
	}
	if rbacFilters.Allow != nil {
		if envoyHttpFilterConfig.RbacAllow, err = httpfilter.RbacHttpFilter(rbacFilters.Allow); err != nil {
			return nil, err
		}
	}
	return &envoyHttpFilterConfig, nil
}

func GetAutoLoginFiltersAndClusters(
	authPolicy v1alpha1.AuthPolicy,
	autoLoginConfig model.AutoLoginConfig,
	identityProviderUris model.IdentityProviderUris,
	clientID *string,
	authType oauth2v3.OAuth2Config_AuthType,
	privateKeyJwtConfig *oauth2v3.PrivateKeyJwtConfig,
	credentialsDirectory string,
) (*AutoLoginFiltersAndClusters, error) {
	if clientID == nil {
		return nil, errors.New(
			"encountered client ID as nil when generating auto-login filters and clusters, this should never happen",
		)
	}
	luaFilter, err := httpfilter.LuaHttpFilter(
		luascript.GenerateLuaScript(
			authPolicy,
			autoLoginConfig,
			identityProviderUris,
		),
	)
	if err != nil {
		return nil, err
	}
	oauth2Filter, err := httpfilter.OAuth2HttpFilter(
		autoLoginConfig,
		identityProviderUris,
		*clientID,
		authType,
		privateKeyJwtConfig,
		TokenEndpointClusterName,
		credentialsDirectory,
	)
	if err != nil {
		return nil, err
	}

	tokenEndpointCluster, err := cluster.FromURI(TokenEndpointClusterName, identityProviderUris.TokenURI)
	if err != nil {
		return nil, err
	}

	return &AutoLoginFiltersAndClusters{
		Lua:          luaFilter,
		OAuth2:       oauth2Filter,
		TokenCluster: tokenEndpointCluster,
	}, nil
}

func GetJwtAuthenticationFiltersAndClusters(
	issuerURI, jwksURI string,
	audiences []string,
	claimToHeaders []v1alpha1.ClaimToHeader,
) (*JwtAuthenticationFiltersAndClusters, error) {
	jwtAuthenticationFilter, err := httpfilter.JwtAuthenticationHttpFilter(
		issuerURI,
		jwksURI,
		JwksClusterName,
		audiences,
		claimToHeaders,
	)
	if err != nil {
		return nil, err
	}

	jwksCluster, err := cluster.FromURI(JwksClusterName, jwksURI)
	if err != nil {
		return nil, err
	}
	return &JwtAuthenticationFiltersAndClusters{
		JwtAuthn:    jwtAuthenticationFilter,
		JwksCluster: jwksCluster,
	}, nil
}
