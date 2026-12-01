package authrules

import (
	"slices"

	"github.com/kartverket/ztoperator/api/v1alpha1"
	"github.com/kartverket/ztoperator/pkg/model"
	"github.com/kartverket/ztoperator/pkg/validation"
)

const (
	ClaimIssuer   = "iss"
	ClaimAudience = "aud"
)

// Operation matches requests on paths and methods. Paths use the validated AuthPolicy syntax
// (e.g. "/api/{**}", "/api{**}", "/legacy*"); renderers are responsible for translating them.
// Within an Operation all non-empty fields must match (AND).
type Operation struct {
	Paths      []string
	NotPaths   []string
	Methods    []string
	NotMethods []string
}

// Condition requires the JWT claim to have at least one of the given values.
type Condition struct {
	Claim  string
	Values []string
}

// Rule matches a request when any Operation matches (OR).
type Rule struct {
	Operations []Operation
	// Conditions are the JWT claim requirements for the matched requests. All must hold (AND).
	Conditions []Condition
}

// RuleSet is the resolved authorization semantics of an AuthPolicy.
type RuleSet struct {
	// DenyUnlessConditions deny a request matching a rule's Operations unless all of its Conditions hold.
	DenyUnlessConditions []Rule
	// Ignore allows requests matching the Operations without any condition.
	Ignore []Rule
	// Require allows requests matching the Operations if all Conditions hold.
	Require []Rule
}

// Resolve builds the RuleSet for the scope. A disabled AuthPolicy yields an empty RuleSet.
func Resolve(scope *model.Scope) RuleSet {
	return ResolveFrom(scope.AuthPolicy, scope.IdentityProviderUris, scope.Audiences)
}

// ResolveFrom builds the RuleSet from the resolved inputs. A disabled AuthPolicy yields an empty RuleSet.
func ResolveFrom(
	authPolicy v1alpha1.AuthPolicy,
	identityProviderUris model.IdentityProviderUris,
	audiences []string,
) RuleSet {
	if !authPolicy.Spec.Enabled {
		return RuleSet{}
	}

	base := baseConditions(authPolicy, identityProviderUris.IssuerURI, audiences)
	return RuleSet{
		DenyUnlessConditions: resolveDenyRules(authPolicy, base),
		Ignore:               resolveIgnoreRules(authPolicy),
		Require:              resolveRequireRules(authPolicy, base),
	}
}

// AcceptedResources returns the audiences and accepted resources a token must match one of.
func AcceptedResources(scope model.Scope) []string {
	return acceptedResources(scope.AuthPolicy, scope.Audiences)
}

func acceptedResources(authPolicy v1alpha1.AuthPolicy, audiences []string) []string {
	var resources []string
	resources = append(resources, audiences...)

	if authPolicy.Spec.AcceptedResources != nil {
		resources = append(resources, *authPolicy.Spec.AcceptedResources...)
	}
	return resources
}

// baseConditions are always required: issuer, audience (if any) and the baseline auth claims.
func baseConditions(authPolicy v1alpha1.AuthPolicy, issuerURI string, audiences []string) []Condition {
	conditions := []Condition{{Claim: ClaimIssuer, Values: []string{issuerURI}}}
	if resources := acceptedResources(authPolicy, audiences); len(resources) > 0 {
		conditions = append(conditions, Condition{Claim: ClaimAudience, Values: resources})
	}
	if baselineAuth := authPolicy.Spec.BaselineAuth; baselineAuth != nil {
		for _, claim := range baselineAuth.Claims {
			conditions = append(conditions, Condition{Claim: claim.Claim, Values: claim.Values})
		}
	}
	return conditions
}

func authRuleConditions(base []Condition, authRule v1alpha1.RequestAuthRule) []Condition {
	conditions := slices.Clone(base)
	if authRule.When != nil {
		for _, when := range *authRule.When {
			conditions = append(conditions, Condition{Claim: when.Claim, Values: when.Values})
		}
	}
	return conditions
}

func resolveDenyRules(authPolicy v1alpha1.AuthPolicy, base []Condition) []Rule {
	if authPolicy.Spec.AuthRules == nil {
		return nil
	}
	var rules []Rule
	for _, authRule := range *authPolicy.Spec.AuthRules {
		rules = append(rules, Rule{
			Operations: []Operation{{Paths: authRule.Paths, Methods: authRule.Methods}},
			Conditions: authRuleConditions(base, authRule),
		})
	}
	return rules
}

func resolveIgnoreRules(authPolicy v1alpha1.AuthPolicy) []Rule {
	matchers := authPolicy.GetIgnoreAuthRequestMatchers()
	if len(matchers) == 0 {
		return nil
	}
	operations := make([]Operation, 0, len(matchers))
	for _, matcher := range matchers {
		operations = append(operations, Operation{Paths: matcher.Paths, Methods: matcher.Methods})
	}
	return []Rule{{Operations: operations}}
}

func resolveRequireRules(authPolicy v1alpha1.AuthPolicy, base []Condition) []Rule {
	hasAuthRules := authPolicy.Spec.AuthRules != nil && len(*authPolicy.Spec.AuthRules) > 0
	hasIgnoreAuthRules := authPolicy.Spec.IgnoreAuthRules != nil &&
		len(*authPolicy.Spec.IgnoreAuthRules) > 0

	if !hasAuthRules && !hasIgnoreAuthRules {
		// Nothing specific configured: all paths and methods just need a valid token.
		return []Rule{{
			Operations: []Operation{{Paths: []string{validation.MatchAllPaths}}},
			Conditions: base,
		}}
	}

	rules := []Rule{unspecifiedRequestsRule(authPolicy, base)}
	if hasAuthRules {
		for _, authRule := range *authPolicy.Spec.AuthRules {
			rules = append(rules, Rule{
				Operations: []Operation{{Paths: authRule.Paths, Methods: authRule.Methods}},
				Conditions: authRuleConditions(base, authRule),
			})
		}
	}
	return rules
}

// unspecifiedRequestsRule covers all requests not explicitly mentioned in any auth rule or ignore auth rule,
// which only need to satisfy the base conditions.
func unspecifiedRequestsRule(authPolicy v1alpha1.AuthPolicy, base []Condition) Rule {
	matchers := append(
		authPolicy.GetRequireAuthRequestMatchers(),
		authPolicy.GetIgnoreAuthRequestMatchers()...,
	)

	// +1 for the operation matching all paths not mentioned in any matcher
	operations := make([]Operation, 0, len(matchers)+1)
	mentionedPaths := make([]string, 0, len(matchers))
	for _, matcher := range matchers {
		methods := matcher.Methods
		if len(methods) == 0 {
			methods = v1alpha1.GetAcceptedHTTPMethods()
		}
		// Mentioned paths with any method other than the ones mentioned
		operations = append(operations, Operation{Paths: matcher.Paths, NotMethods: methods})
		mentionedPaths = append(mentionedPaths, matcher.Paths...)
	}
	operations = append(operations, Operation{Paths: []string{validation.MatchAllPaths}, NotPaths: mentionedPaths})

	return Rule{Operations: operations, Conditions: base}
}

// DenyRule denies requests matching Operations unless the claim UnlessCondition holds.
type DenyRule struct {
	Operations      []Operation
	UnlessCondition Condition
}

// DenyRules expands the deny semantics into one DenyRule per condition, since rendered deny rules cannot AND
// negated conditions. The order is stable and shared by all renderers.
func DenyRules(ruleSet RuleSet) []DenyRule {
	var denyRules []DenyRule
	for _, rule := range ruleSet.DenyUnlessConditions {
		for _, condition := range rule.Conditions {
			denyRules = append(denyRules, DenyRule{Operations: rule.Operations, UnlessCondition: condition})
		}
	}
	return denyRules
}
