package rbac_test

import (
	"fmt"
	"testing"

	rbacconfigv3 "github.com/envoyproxy/go-control-plane/envoy/config/rbac/v3"
	uritemplatev3 "github.com/envoyproxy/go-control-plane/envoy/extensions/path/match/uri_template/v3"
	matcherv3 "github.com/envoyproxy/go-control-plane/envoy/type/matcher/v3"
	"github.com/kartverket/ztoperator/api/v1alpha1"
	"github.com/kartverket/ztoperator/pkg/authrules"
	"github.com/kartverket/ztoperator/pkg/envoy/httpfilter"
	"github.com/kartverket/ztoperator/pkg/envoy/httpfilter/jwtauthn"
	"github.com/kartverket/ztoperator/pkg/envoy/httpfilter/rbac"
	"github.com/kartverket/ztoperator/pkg/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const issuerURI = "http://mock-oauth2.auth:8080/ztoperator"

var policyNames = rbac.PolicyNames{
	Deny:    "auth-policy-deny-auth-rules",
	Ignore:  "auth-policy-ignore-auth",
	Require: "auth-policy-require-auth",
}

func roleClaim(values ...string) v1alpha1.Condition {
	return v1alpha1.Condition{Claim: "role", Values: values}
}

func resolve(spec v1alpha1.AuthPolicySpec) authrules.RuleSet {
	spec.Enabled = true
	return authrules.ResolveFrom(
		v1alpha1.AuthPolicy{Spec: spec},
		model.IdentityProviderUris{IssuerURI: issuerURI},
		nil,
	)
}

func requirePolicy(t *testing.T, rules *rbacconfigv3.RBAC, name string) *rbacconfigv3.Policy {
	t.Helper()
	policy, ok := rules.GetPolicies()[name]
	require.Truef(t, ok, "expected policy %q", name)
	require.Len(t, policy.GetPrincipals(), 1)
	return policy
}

// requireClaimMatcher asserts that the principal matches the claim, given as its path of nested claims, in the
// jwt_authn payload, whether the claim is a string or a list of strings, and returns the matcher for the claim values.
func requireClaimMatcher(
	t *testing.T,
	principal *rbacconfigv3.Principal,
	claimPath ...string,
) *matcherv3.ValueMatcher {
	t.Helper()
	metadata := principal.GetMetadata() //nolint:staticcheck // Matches the deprecated matcher used by the filter.
	require.NotNil(t, metadata, "expected a metadata principal, got %v", principal)
	assert.Equal(t, httpfilter.EnvoyExtensionHttpFilterJwtAuthentication, metadata.GetFilter())
	keys := make([]string, 0, len(metadata.GetPath()))
	for _, segment := range metadata.GetPath() {
		keys = append(keys, segment.GetKey())
	}
	assert.Equal(t, append([]string{jwtauthn.JwtAuthenticationFilterPayloadMetadataKey}, claimPath...), keys)

	stringOrList := metadata.GetValue().GetOrMatch().GetValueMatchers()
	require.Len(t, stringOrList, 2)
	valueMatcher := stringOrList[1]
	assert.Equal(t, valueMatcher.String(), stringOrList[0].GetListMatch().GetOneOf().String())
	return valueMatcher
}

// claimValues describes the string matchers for the claim values as "<match type>:<value>".
func claimValues(valueMatcher *matcherv3.ValueMatcher) []string {
	matchers := []*matcherv3.ValueMatcher{valueMatcher}
	if valueMatcher.GetOrMatch() != nil {
		matchers = valueMatcher.GetOrMatch().GetValueMatchers()
	}
	described := make([]string, 0, len(matchers))
	for _, matcher := range matchers {
		described = append(described, describe(matcher.GetStringMatch()))
	}
	return described
}

func describe(matcher *matcherv3.StringMatcher) string {
	switch pattern := matcher.GetMatchPattern().(type) {
	case *matcherv3.StringMatcher_Exact:
		return "exact:" + pattern.Exact
	case *matcherv3.StringMatcher_Prefix:
		return "prefix:" + pattern.Prefix
	case *matcherv3.StringMatcher_Suffix:
		return "suffix:" + pattern.Suffix
	case *matcherv3.StringMatcher_SafeRegex:
		return "regex:" + pattern.SafeRegex.GetRegex()
	}
	return fmt.Sprintf("unexpected:%v", matcher)
}

func TestFromRuleSet_DisabledYieldsNoFilters(t *testing.T) {
	filters, err := rbac.FromRuleSet(authrules.RuleSet{}, policyNames)
	require.NoError(t, err)
	assert.Nil(t, filters.Deny)
	assert.Nil(t, filters.Allow)
}

func TestFromRuleSet_WithoutRulesRequiresIssuerOnAllPathsAndHasNoDenyFilter(t *testing.T) {
	filters, err := rbac.FromRuleSet(resolve(v1alpha1.AuthPolicySpec{}), policyNames)
	require.NoError(t, err)

	assert.Nil(t, filters.Deny)
	require.NotNil(t, filters.Allow)
	assert.Equal(t, rbacconfigv3.RBAC_ALLOW, filters.Allow.GetRules().GetAction())
	require.Len(t, filters.Allow.GetRules().GetPolicies(), 1)
	policy := requirePolicy(t, filters.Allow.GetRules(), "auth-policy-require-auth-rule-0")
	require.Len(t, policy.GetPermissions(), 1)

	// "*" matches any non-empty path, like in Istio
	assert.Equal(t, ".+", policy.GetPermissions()[0].GetUrlPath().GetPath().GetSafeRegex().GetRegex())
	issuer := requireClaimMatcher(t, policy.GetPrincipals()[0], authrules.ClaimIssuer)
	assert.Equal(t, []string{"exact:" + issuerURI}, claimValues(issuer))
}

func TestFromRuleSet_DeniesAuthRuleRequestsUnlessEachConditionHolds(t *testing.T) {
	filters, err := rbac.FromRuleSet(resolve(v1alpha1.AuthPolicySpec{
		BaselineAuth: &v1alpha1.BaselineAuth{Claims: []v1alpha1.Condition{roleClaim("baseline")}},
		AuthRules: &[]v1alpha1.RequestAuthRule{{
			Paths:   []string{"/api*"},
			Methods: []string{"POST"},
			When:    &[]v1alpha1.Condition{roleClaim("writer", "admin")},
		}},
	}), policyNames)
	require.NoError(t, err)
	require.NotNil(t, filters.Deny)
	assert.Equal(t, rbacconfigv3.RBAC_DENY, filters.Deny.GetRules().GetAction())

	// One deny policy per condition (issuer, baseline, when), since negated conditions cannot be AND'ed in a policy
	require.Len(t, filters.Deny.GetRules().GetPolicies(), 3)
	expected := []struct {
		claim  string
		values []string
	}{
		{authrules.ClaimIssuer, []string{"exact:" + issuerURI}},
		{"role", []string{"exact:baseline"}},
		{"role", []string{"exact:writer", "exact:admin"}},
	}
	for i, condition := range expected {
		policy := requirePolicy(t, filters.Deny.GetRules(), fmt.Sprintf("auth-policy-deny-auth-rules-rule-%d", i))
		require.Len(t, policy.GetPermissions(), 1)

		and := policy.GetPermissions()[0].GetAndRules().GetRules()
		require.Len(t, and, 2)
		method := and[0].GetHeader()
		assert.Equal(t, ":method", method.GetName())
		assert.Equal(t, "POST", method.GetStringMatch().GetExact())
		assert.True(t, method.GetStringMatch().GetIgnoreCase())
		assert.Equal(t, "/api", and[1].GetUrlPath().GetPath().GetPrefix())

		negated := policy.GetPrincipals()[0].GetNotId()
		require.NotNil(t, negated)
		assert.Equal(t, condition.values, claimValues(requireClaimMatcher(t, negated, condition.claim)))
	}
}

func TestFromRuleSet_AllowsIgnoredRequestsWithoutConditionsAndRequiresConditionsOtherwise(t *testing.T) {
	filters, err := rbac.FromRuleSet(resolve(v1alpha1.AuthPolicySpec{
		IgnoreAuthRules: &[]v1alpha1.RequestMatcher{{Paths: []string{"/public*"}, Methods: []string{"GET"}}},
		AuthRules: &[]v1alpha1.RequestAuthRule{{
			Paths: []string{"/admin"},
			When:  &[]v1alpha1.Condition{roleClaim("admin")},
		}},
	}), policyNames)
	require.NoError(t, err)
	require.NotNil(t, filters.Allow)
	assert.Equal(t, rbacconfigv3.RBAC_ALLOW, filters.Allow.GetRules().GetAction())
	require.Len(t, filters.Allow.GetRules().GetPolicies(), 3)

	ignore := requirePolicy(t, filters.Allow.GetRules(), "auth-policy-ignore-auth-rule-0")
	assert.True(t, ignore.GetPrincipals()[0].GetAny())

	// Rule 0 requires the issuer for requests not covered by a rule: the mentioned paths with other methods,
	// and all paths not mentioned.
	unspecified := requirePolicy(t, filters.Allow.GetRules(), "auth-policy-require-auth-rule-0")
	assert.Len(t, unspecified.GetPermissions(), 3)
	requireClaimMatcher(t, unspecified.GetPrincipals()[0], authrules.ClaimIssuer)

	adminRule := requirePolicy(t, filters.Allow.GetRules(), "auth-policy-require-auth-rule-1")
	require.Len(t, adminRule.GetPermissions(), 1)
	assert.Equal(t, "/admin", adminRule.GetPermissions()[0].GetUrlPath().GetPath().GetExact())
	conditions := adminRule.GetPrincipals()[0].GetAndIds().GetIds()
	require.Len(t, conditions, 2)
	requireClaimMatcher(t, conditions[0], authrules.ClaimIssuer)
	assert.Equal(t, []string{"exact:admin"}, claimValues(requireClaimMatcher(t, conditions[1], "role")))
}

func TestFromRuleSet_TranslatesPathTemplatesAndWildcardClaimValues(t *testing.T) {
	ruleSet := authrules.RuleSet{Require: []authrules.Rule{{
		Operations: []authrules.Operation{{
			Paths:    []string{"/api/{*}/items", "/files/{**}", "/legacy{**}", "*.js"},
			NotPaths: []string{"/files/private"},
		}},
		Conditions: []authrules.Condition{{Claim: "scope", Values: []string{"read:*", "*:admin", "*"}}},
	}}}

	filters, err := rbac.FromRuleSet(ruleSet, policyNames)
	require.NoError(t, err)
	policy := requirePolicy(t, filters.Allow.GetRules(), "auth-policy-require-auth-rule-0")
	require.Len(t, policy.GetPermissions(), 1)

	and := policy.GetPermissions()[0].GetAndRules().GetRules()
	require.Len(t, and, 2)
	paths := and[0].GetOrRules().GetRules()
	require.Len(t, paths, 4)
	for i, template := range []string{"/api/*/items", "/files/**"} {
		uriTemplate := paths[i].GetUriTemplate()
		require.NotNil(t, uriTemplate, "expected %q to be a URI template", template)
		config := &uritemplatev3.UriTemplateMatchConfig{}
		require.NoError(t, uriTemplate.GetTypedConfig().UnmarshalTo(config))
		assert.Equal(t, template, config.GetPathTemplate())
	}
	assert.Equal(t, "/legacy", paths[2].GetUrlPath().GetPath().GetPrefix()) // "/legacy{**}" is "/legacy*" in Istio
	assert.Equal(t, ".js", paths[3].GetUrlPath().GetPath().GetSuffix())
	assert.Equal(t, "/files/private", and[1].GetNotRule().GetUrlPath().GetPath().GetExact())

	assert.Equal(t,
		[]string{"prefix:read:", "suffix::admin", "regex:.+"},
		claimValues(requireClaimMatcher(t, policy.GetPrincipals()[0], "scope")),
	)
}

func TestFromRuleSet_LooksUpNestedClaimsOneLevelPerPathSegment(t *testing.T) {
	ruleSet := authrules.RuleSet{Require: []authrules.Rule{{
		Conditions: []authrules.Condition{
			{Claim: "realm_access][roles", Values: []string{"admin"}},
			{Claim: "a]b", Values: []string{"literal"}},
		},
	}}}

	filters, err := rbac.FromRuleSet(ruleSet, policyNames)
	require.NoError(t, err)
	policy := requirePolicy(t, filters.Allow.GetRules(), "auth-policy-require-auth-rule-0")

	conditions := policy.GetPrincipals()[0].GetAndIds().GetIds()
	require.Len(t, conditions, 2)
	assert.Equal(t, []string{"exact:admin"}, claimValues(requireClaimMatcher(t, conditions[0], "realm_access", "roles")))
	assert.Equal(t, []string{"exact:literal"}, claimValues(requireClaimMatcher(t, conditions[1], "a]b")))
}
