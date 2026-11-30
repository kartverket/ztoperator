package authrules_test

import (
	"testing"

	"github.com/kartverket/ztoperator/pkg/authrules"
	"github.com/stretchr/testify/assert"
)

func TestToIstioDenyRulesNegatesEachConditionInOwnRule(t *testing.T) {
	ruleSet := authrules.RuleSet{DenyUnlessConditions: []authrules.Rule{{
		Operations: []authrules.Operation{{Paths: []string{"/api{**}"}, Methods: []string{"GET"}}},
		Conditions: []authrules.Condition{
			{Claim: "iss", Values: []string{"issuer"}},
			{Claim: "role", Values: []string{"admin"}},
		},
	}}}

	rules := authrules.ToIstioDenyRules(ruleSet)

	assert.Len(t, rules, 2)
	assert.Equal(t, []string{"/api*"}, rules[0].GetTo()[0].GetOperation().GetPaths())
	assert.Equal(t, []string{"GET"}, rules[0].GetTo()[0].GetOperation().GetMethods())
	assert.Equal(t, "request.auth.claims[iss]", rules[0].GetWhen()[0].GetKey())
	assert.Equal(t, []string{"issuer"}, rules[0].GetWhen()[0].GetNotValues())
	assert.Empty(t, rules[0].GetWhen()[0].GetValues())
	assert.Equal(t, "request.auth.claims[role]", rules[1].GetWhen()[0].GetKey())
}

func TestToIstioAllowRulesKeepsOperationsInOneRule(t *testing.T) {
	rules := authrules.ToIstioAllowRules([]authrules.Rule{{
		Operations: []authrules.Operation{
			{Paths: []string{"/a"}, NotMethods: []string{"GET"}},
			{Paths: []string{"*"}, NotPaths: []string{"/b{**}"}},
		},
		Conditions: []authrules.Condition{{Claim: "aud", Values: []string{"x"}}},
	}})

	assert.Len(t, rules, 1)
	assert.Len(t, rules[0].GetTo(), 2)
	assert.Equal(t, []string{"GET"}, rules[0].GetTo()[0].GetOperation().GetNotMethods())
	assert.Equal(t, []string{"/b*"}, rules[0].GetTo()[1].GetOperation().GetNotPaths())
	assert.Equal(t, []string{"x"}, rules[0].GetWhen()[0].GetValues())
}
