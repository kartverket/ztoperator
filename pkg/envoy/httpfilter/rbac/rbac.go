package rbac

import (
	"fmt"
	"strings"

	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	rbacconfigv3 "github.com/envoyproxy/go-control-plane/envoy/config/rbac/v3"
	routev3 "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	rbacv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/rbac/v3"
	uritemplatev3 "github.com/envoyproxy/go-control-plane/envoy/extensions/path/match/uri_template/v3"
	matcherv3 "github.com/envoyproxy/go-control-plane/envoy/type/matcher/v3"
	"github.com/kartverket/ztoperator/pkg/authrules"
	"github.com/kartverket/ztoperator/pkg/envoy/httpfilter"
	"github.com/kartverket/ztoperator/pkg/envoy/httpfilter/jwtauthn"
	"github.com/kartverket/ztoperator/pkg/validation"
	"google.golang.org/protobuf/types/known/anypb"
)

const (
	methodHeader             = ":method"
	uriTemplateExtensionName = "uri-template"
)

// PolicyNames are the names of the AuthorizationPolicies the rules correspond to in sidecar mode, used as prefixes
// for the RBAC policy names, so that a policy name in Envoy logs and stats can be traced back to its rule.
type PolicyNames struct {
	Deny    string
	Ignore  string
	Require string
}

// Filters are the RBAC filter configs, evaluated in order: Deny, then Allow. A nil filter must not be added.
type Filters struct {
	Deny  *rbacv3.RBAC
	Allow *rbacv3.RBAC
}

// FromRuleSet renders the RuleSet. The Allow filter is nil if there are no allow rules, since an ALLOW filter
// without policies would deny every request.
func FromRuleSet(ruleSet authrules.RuleSet, policyNames PolicyNames) (Filters, error) {
	var filters Filters

	denyPolicies := map[string]*rbacconfigv3.Policy{}
	for i, denyRule := range authrules.DenyRules(ruleSet) {
		denyPolicies[policyName(policyNames.Deny, i)] = &rbacconfigv3.Policy{
			Permissions: toPermissions(denyRule.Operations),
			Principals:  []*rbacconfigv3.Principal{principalNot(claimPrincipal(denyRule.UnlessCondition))},
		}
	}
	if len(denyPolicies) > 0 {
		filters.Deny = newRBAC(rbacconfigv3.RBAC_DENY, denyPolicies)
	}

	allowPolicies := map[string]*rbacconfigv3.Policy{}
	for i, rule := range ruleSet.Ignore {
		allowPolicies[policyName(policyNames.Ignore, i)] = allowPolicy(rule)
	}
	for i, rule := range ruleSet.Require {
		allowPolicies[policyName(policyNames.Require, i)] = allowPolicy(rule)
	}
	if len(allowPolicies) > 0 {
		filters.Allow = newRBAC(rbacconfigv3.RBAC_ALLOW, allowPolicies)
	}

	for _, filter := range []*rbacv3.RBAC{filters.Deny, filters.Allow} {
		if filter == nil {
			continue
		}
		if err := filter.ValidateAll(); err != nil {
			return Filters{}, fmt.Errorf("error validating RBAC filter: %w", err)
		}
	}
	return filters, nil
}

func newRBAC(action rbacconfigv3.RBAC_Action, policies map[string]*rbacconfigv3.Policy) *rbacv3.RBAC {
	return &rbacv3.RBAC{Rules: &rbacconfigv3.RBAC{Action: action, Policies: policies}}
}

func policyName(authorizationPolicyName string, ruleIndex int) string {
	return fmt.Sprintf("%s-rule-%d", authorizationPolicyName, ruleIndex)
}

func allowPolicy(rule authrules.Rule) *rbacconfigv3.Policy {
	principals := make([]*rbacconfigv3.Principal, 0, len(rule.Conditions))
	for _, condition := range rule.Conditions {
		principals = append(principals, claimPrincipal(condition))
	}
	return &rbacconfigv3.Policy{
		Permissions: toPermissions(rule.Operations),
		Principals:  []*rbacconfigv3.Principal{principalAnd(principals)},
	}
}

// toPermissions renders each Operation as one permission, the permissions being OR'd.
func toPermissions(operations []authrules.Operation) []*rbacconfigv3.Permission {
	if len(operations) == 0 {
		return []*rbacconfigv3.Permission{permissionAny()}
	}
	permissions := make([]*rbacconfigv3.Permission, 0, len(operations))
	for _, operation := range operations {
		// Each of methods and paths matches any of its values and none of its negated values.
		var and []*rbacconfigv3.Permission
		and = appendValuesAndNotValues(and, operation.Methods, operation.NotMethods, methodPermission)
		and = appendValuesAndNotValues(
			and,
			validation.TransformPathsForIstio(operation.Paths),
			validation.TransformPathsForIstio(operation.NotPaths),
			pathPermission,
		)
		permissions = append(permissions, permissionAnd(and...))
	}
	return permissions
}

func appendValuesAndNotValues(
	permissions []*rbacconfigv3.Permission,
	values, notValues []string,
	toPermission func(string) *rbacconfigv3.Permission,
) []*rbacconfigv3.Permission {
	if len(values) > 0 {
		permissions = append(permissions, permissionOr(mapValues(values, toPermission)...))
	}
	if len(notValues) > 0 {
		permissions = append(permissions, permissionNot(permissionOr(mapValues(notValues, toPermission)...)))
	}
	return permissions
}

func mapValues(values []string, toPermission func(string) *rbacconfigv3.Permission) []*rbacconfigv3.Permission {
	permissions := make([]*rbacconfigv3.Permission, 0, len(values))
	for _, value := range values {
		permissions = append(permissions, toPermission(value))
	}
	return permissions
}

func pathPermission(path string) *rbacconfigv3.Permission {
	if strings.Contains(path, validation.MatchOneTemplate) || strings.Contains(path, validation.MatchAnyTemplate) {
		return uriTemplatePermission(path)
	}
	return &rbacconfigv3.Permission{
		Rule: &rbacconfigv3.Permission_UrlPath{
			UrlPath: &matcherv3.PathMatcher{Rule: &matcherv3.PathMatcher_Path{Path: stringMatcher(path, false)}},
		},
	}
}

func uriTemplatePermission(path string) *rbacconfigv3.Permission {
	pathTemplate := strings.NewReplacer(validation.MatchOneTemplate, "*", validation.MatchAnyTemplate, "**").Replace(path)
	typedConfig, err := anypb.New(&uritemplatev3.UriTemplateMatchConfig{PathTemplate: pathTemplate})
	if err != nil {
		// Marshalling a freshly built, well-known message cannot fail.
		panic(fmt.Errorf("marshal URI template config: %w", err))
	}
	return &rbacconfigv3.Permission{
		Rule: &rbacconfigv3.Permission_UriTemplate{
			UriTemplate: &corev3.TypedExtensionConfig{Name: uriTemplateExtensionName, TypedConfig: typedConfig},
		},
	}
}

// methodPermission matches the :method header case-insensitively, like Istio. The CRD only allows concrete
// methods, so unlike paths and claims, methods never contain wildcards.
func methodPermission(method string) *rbacconfigv3.Permission {
	return &rbacconfigv3.Permission{Rule: &rbacconfigv3.Permission_Header{Header: &routev3.HeaderMatcher{
		Name: methodHeader,
		HeaderMatchSpecifier: &routev3.HeaderMatcher_StringMatch{
			StringMatch: &matcherv3.StringMatcher{
				IgnoreCase:   true,
				MatchPattern: &matcherv3.StringMatcher_Exact{Exact: method},
			},
		},
	}}}
}

// stringMatcher converts Istio's wildcard syntax: "*" matches any non-empty string (".+", not ".*"),
// "*x" is a suffix match, "x*" a prefix match and anything else an exact match.
func stringMatcher(value string, ignoreCase bool) *matcherv3.StringMatcher {
	switch {
	case value == "*":
		return &matcherv3.StringMatcher{
			MatchPattern: &matcherv3.StringMatcher_SafeRegex{SafeRegex: &matcherv3.RegexMatcher{Regex: ".+"}},
		}
	case strings.HasPrefix(value, "*"):
		return &matcherv3.StringMatcher{
			IgnoreCase:   ignoreCase,
			MatchPattern: &matcherv3.StringMatcher_Suffix{Suffix: strings.TrimPrefix(value, "*")},
		}
	case strings.HasSuffix(value, "*"):
		return &matcherv3.StringMatcher{
			IgnoreCase:   ignoreCase,
			MatchPattern: &matcherv3.StringMatcher_Prefix{Prefix: strings.TrimSuffix(value, "*")},
		}
	default:
		return &matcherv3.StringMatcher{
			IgnoreCase:   ignoreCase,
			MatchPattern: &matcherv3.StringMatcher_Exact{Exact: value},
		}
	}
}

// claimPrincipal matches a JWT claim in the payload written by the jwt_authn filter. The claim may be a string or
// a list of strings, and matches if any of the condition's values equals (or wildcard matches) it. Nested claims,
// such as "realm_access][roles", are looked up one path segment per level, like Istio does.
func claimPrincipal(condition authrules.Condition) *rbacconfigv3.Principal {
	valueMatcher := func() *matcherv3.ValueMatcher { return stringOrMatcher(condition.Values) }
	claimPath := authrules.ClaimPath(condition.Claim)
	path := make([]*matcherv3.MetadataMatcher_PathSegment, 0, 1+len(claimPath))
	path = append(path, &matcherv3.MetadataMatcher_PathSegment{
		Segment: &matcherv3.MetadataMatcher_PathSegment_Key{Key: jwtauthn.JwtAuthenticationFilterPayloadMetadataKey},
	})
	for _, key := range claimPath {
		path = append(path, &matcherv3.MetadataMatcher_PathSegment{
			Segment: &matcherv3.MetadataMatcher_PathSegment_Key{Key: key},
		})
	}
	return &rbacconfigv3.Principal{
		//nolint:staticcheck // Istio uses the same (deprecated) metadata matcher.
		Identifier: &rbacconfigv3.Principal_Metadata{
			Metadata: &matcherv3.MetadataMatcher{
				Filter: httpfilter.EnvoyExtensionHttpFilterJwtAuthentication,
				Path:   path,
				Value: &matcherv3.ValueMatcher{
					MatchPattern: &matcherv3.ValueMatcher_OrMatch{
						OrMatch: &matcherv3.OrMatcher{ValueMatchers: []*matcherv3.ValueMatcher{
							{MatchPattern: &matcherv3.ValueMatcher_ListMatch{
								ListMatch: &matcherv3.ListMatcher{
									MatchPattern: &matcherv3.ListMatcher_OneOf{OneOf: valueMatcher()},
								},
							}},
							valueMatcher(),
						}},
					},
				},
			},
		},
	}
}

func stringOrMatcher(values []string) *matcherv3.ValueMatcher {
	matchers := make([]*matcherv3.ValueMatcher, 0, len(values))
	for _, value := range values {
		matchers = append(matchers, &matcherv3.ValueMatcher{
			MatchPattern: &matcherv3.ValueMatcher_StringMatch{StringMatch: stringMatcher(value, false)},
		})
	}
	if len(matchers) == 1 {
		return matchers[0]
	}
	return &matcherv3.ValueMatcher{
		MatchPattern: &matcherv3.ValueMatcher_OrMatch{OrMatch: &matcherv3.OrMatcher{ValueMatchers: matchers}},
	}
}

func permissionAny() *rbacconfigv3.Permission {
	return &rbacconfigv3.Permission{Rule: &rbacconfigv3.Permission_Any{Any: true}}
}

// permissionAnd matches if all permissions match. It matches any request if there are none.
func permissionAnd(permissions ...*rbacconfigv3.Permission) *rbacconfigv3.Permission {
	switch len(permissions) {
	case 0:
		return permissionAny()
	case 1:
		return permissions[0]
	}
	return &rbacconfigv3.Permission{
		Rule: &rbacconfigv3.Permission_AndRules{AndRules: &rbacconfigv3.Permission_Set{Rules: permissions}},
	}
}

func permissionOr(permissions ...*rbacconfigv3.Permission) *rbacconfigv3.Permission {
	if len(permissions) == 1 {
		return permissions[0]
	}
	return &rbacconfigv3.Permission{
		Rule: &rbacconfigv3.Permission_OrRules{OrRules: &rbacconfigv3.Permission_Set{Rules: permissions}},
	}
}

func permissionNot(permission *rbacconfigv3.Permission) *rbacconfigv3.Permission {
	return &rbacconfigv3.Permission{Rule: &rbacconfigv3.Permission_NotRule{NotRule: permission}}
}

// principalAnd matches if all principals match. It matches any request if there are none.
func principalAnd(principals []*rbacconfigv3.Principal) *rbacconfigv3.Principal {
	switch len(principals) {
	case 0:
		return &rbacconfigv3.Principal{Identifier: &rbacconfigv3.Principal_Any{Any: true}}
	case 1:
		return principals[0]
	}
	return &rbacconfigv3.Principal{
		Identifier: &rbacconfigv3.Principal_AndIds{AndIds: &rbacconfigv3.Principal_Set{Ids: principals}},
	}
}

func principalNot(principal *rbacconfigv3.Principal) *rbacconfigv3.Principal {
	return &rbacconfigv3.Principal{Identifier: &rbacconfigv3.Principal_NotId{NotId: principal}}
}
