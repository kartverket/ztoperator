package authrules

import (
	"fmt"

	"github.com/kartverket/ztoperator/pkg/validation"
	"istio.io/api/security/v1beta1"
)

// ToIstioAllowRules renders rules as Istio ALLOW rules: a request is allowed if it matches any of the
// operations and all of the conditions.
func ToIstioAllowRules(rules []Rule) []*v1beta1.Rule {
	istioRules := make([]*v1beta1.Rule, 0, len(rules))
	for _, rule := range rules {
		istioRule := &v1beta1.Rule{To: toIstioOperations(rule.Operations)}
		for _, condition := range rule.Conditions {
			istioRule.When = append(istioRule.When, &v1beta1.Condition{
				Key:    istioClaimKey(condition.Claim),
				Values: condition.Values,
			})
		}
		istioRules = append(istioRules, istioRule)
	}
	return istioRules
}

// ToIstioDenyRules renders the RuleSet's deny semantics as Istio DENY rules: deny if the operation matches and
// the claim does not hold (negated values).
func ToIstioDenyRules(ruleSet RuleSet) []*v1beta1.Rule {
	denyRules := DenyRules(ruleSet)
	istioRules := make([]*v1beta1.Rule, 0, len(denyRules))
	for _, denyRule := range denyRules {
		istioRules = append(istioRules, &v1beta1.Rule{
			To: toIstioOperations(denyRule.Operations),
			When: []*v1beta1.Condition{{
				Key:       istioClaimKey(denyRule.UnlessCondition.Claim),
				NotValues: denyRule.UnlessCondition.Values,
			}},
		})
	}
	return istioRules
}

func toIstioOperations(operations []Operation) []*v1beta1.Rule_To {
	istioOperations := make([]*v1beta1.Rule_To, 0, len(operations))
	for _, operation := range operations {
		istioOperations = append(istioOperations, &v1beta1.Rule_To{
			Operation: &v1beta1.Operation{
				Paths:      validation.TransformPathsForIstio(operation.Paths),
				NotPaths:   toIstioNotPaths(operation.NotPaths),
				Methods:    operation.Methods,
				NotMethods: operation.NotMethods,
			},
		})
	}
	return istioOperations
}

func toIstioNotPaths(paths []string) []string {
	if len(paths) == 0 {
		return nil
	}
	return validation.TransformPathsForIstio(paths)
}

func istioClaimKey(claim string) string {
	return fmt.Sprintf("request.auth.claims[%s]", claim)
}
