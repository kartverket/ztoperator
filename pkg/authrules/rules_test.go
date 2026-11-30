package authrules_test

import (
	"testing"

	"github.com/kartverket/ztoperator/api/v1alpha1"
	"github.com/kartverket/ztoperator/pkg/authrules"
	"github.com/kartverket/ztoperator/pkg/model"
	"github.com/stretchr/testify/assert"
)

func scopeWith(spec v1alpha1.AuthPolicySpec) *model.Scope {
	spec.Enabled = true
	scope := &model.Scope{AuthPolicy: v1alpha1.AuthPolicy{Spec: spec}}
	scope.IdentityProviderUris.IssuerURI = "https://issuer"
	return scope
}

func TestAcceptedResourcesCombinesAudiencesAndAcceptedResources(t *testing.T) {
	resources := []string{"https://a.com"}
	scope := model.Scope{
		Audiences:  []string{"aud1"},
		AuthPolicy: v1alpha1.AuthPolicy{Spec: v1alpha1.AuthPolicySpec{AcceptedResources: &resources}},
	}
	assert.Equal(t, []string{"aud1", "https://a.com"}, authrules.AcceptedResources(scope))
	assert.Empty(t, authrules.AcceptedResources(model.Scope{}))
}

func TestResolveDisabled(t *testing.T) {
	assert.Equal(t, authrules.RuleSet{}, authrules.Resolve(&model.Scope{}))
}

func TestResolveWithoutRulesRequiresBaseConditionsOnAllPaths(t *testing.T) {
	scope := scopeWith(v1alpha1.AuthPolicySpec{BaselineAuth: &v1alpha1.BaselineAuth{
		Claims: []v1alpha1.Condition{{Claim: "role", Values: []string{"admin"}}},
	}})
	scope.Audiences = []string{"aud"}

	ruleSet := authrules.Resolve(scope)

	assert.Empty(t, ruleSet.DenyUnlessConditions)
	assert.Empty(t, ruleSet.Ignore)
	assert.Equal(t, []authrules.Rule{{
		Operations: []authrules.Operation{{Paths: []string{"*"}}},
		Conditions: []authrules.Condition{
			{Claim: "iss", Values: []string{"https://issuer"}},
			{Claim: "aud", Values: []string{"aud"}},
			{Claim: "role", Values: []string{"admin"}},
		},
	}}, ruleSet.Require)
}

func TestResolveAuthRuleConditionsDoNotLeakBetweenRules(t *testing.T) {
	when := func(value string) *[]v1alpha1.Condition {
		return &[]v1alpha1.Condition{{Claim: "c", Values: []string{value}}}
	}
	rules := []v1alpha1.RequestAuthRule{
		{RequestMatcher: v1alpha1.RequestMatcher{Paths: []string{"/a"}}, When: when("1")},
		{RequestMatcher: v1alpha1.RequestMatcher{Paths: []string{"/b"}}, When: when("2")},
	}
	ruleSet := authrules.Resolve(scopeWith(v1alpha1.AuthPolicySpec{AuthRules: &rules}))

	for _, ruleList := range [][]authrules.Rule{ruleSet.DenyUnlessConditions, ruleSet.Require[1:]} {
		assert.Len(t, ruleList, 2)
		assert.Equal(t, authrules.Condition{Claim: "c", Values: []string{"1"}}, ruleList[0].Conditions[1])
		assert.Equal(t, authrules.Condition{Claim: "c", Values: []string{"2"}}, ruleList[1].Conditions[1])
	}
}

func TestResolveUnspecifiedRequestsRuleExcludesMentionedPathsAndMethods(t *testing.T) {
	authRules := []v1alpha1.RequestAuthRule{
		{RequestMatcher: v1alpha1.RequestMatcher{Paths: []string{"/a"}, Methods: []string{"GET"}}},
	}
	ignoreRules := []v1alpha1.RequestMatcher{{Paths: []string{"/open"}}}
	ruleSet := authrules.Resolve(scopeWith(v1alpha1.AuthPolicySpec{
		AuthRules: &authRules, IgnoreAuthRules: &ignoreRules,
	}))

	assert.Equal(t, []authrules.Rule{{Operations: []authrules.Operation{{Paths: []string{"/open"}}}}}, ruleSet.Ignore)
	assert.Equal(t, []authrules.Operation{
		{Paths: []string{"/a"}, NotMethods: []string{"GET"}},
		{Paths: []string{"/open"}, NotMethods: v1alpha1.GetAcceptedHTTPMethods()},
		{Paths: []string{"*"}, NotPaths: []string{"/a", "/open"}},
	}, ruleSet.Require[0].Operations)
}

func TestClaimPathSplitsNestedClaimsLikeIstio(t *testing.T) {
	for claim, expected := range map[string][]string{
		"role":                    {"role"},
		"realm_access][roles":     {"realm_access", "roles"},
		"a][b][c":                 {"a", "b", "c"},
		"resource_access.account": {"resource_access.account"},
		"a[b":                     {"a[b"},
		"a]b":                     {"a]b"},
		"a][b[c":                  {"a][b[c"},
	} {
		assert.Equal(t, expected, authrules.ClaimPath(claim), "claim %q", claim)
	}
}
