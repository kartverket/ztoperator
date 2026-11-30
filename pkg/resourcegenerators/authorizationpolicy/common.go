package authorizationpolicy

import (
	"github.com/kartverket/ztoperator/pkg/model"
	"istio.io/api/security/v1beta1"
	v1beta2 "istio.io/api/type/v1beta1"
	istioclientsecurityv1 "istio.io/client-go/pkg/apis/security/v1"
	v1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func AllowAuthorizationPolicy(
	scope *model.Scope,
	objectMeta v1.ObjectMeta,
	allowRules []*v1beta1.Rule,
) *istioclientsecurityv1.AuthorizationPolicy {
	return authorizationPolicy(
		scope,
		objectMeta,
		v1beta1.AuthorizationPolicy_ALLOW,
		allowRules,
	)
}

func DenyAuthorizationPolicy(
	scope *model.Scope,
	objectMeta v1.ObjectMeta,
	denyRules []*v1beta1.Rule,
) *istioclientsecurityv1.AuthorizationPolicy {
	return authorizationPolicy(
		scope,
		objectMeta,
		v1beta1.AuthorizationPolicy_DENY,
		denyRules,
	)
}

func authorizationPolicy(
	scope *model.Scope,
	objectMeta v1.ObjectMeta,
	action v1beta1.AuthorizationPolicy_Action,
	rules []*v1beta1.Rule,
) *istioclientsecurityv1.AuthorizationPolicy {
	return &istioclientsecurityv1.AuthorizationPolicy{
		ObjectMeta: objectMeta,
		Spec: v1beta1.AuthorizationPolicy{
			Action: action,
			Selector: &v1beta2.WorkloadSelector{
				MatchLabels: scope.AuthPolicy.Spec.Selector.MatchLabels,
			},
			Rules: rules,
		},
	}
}
