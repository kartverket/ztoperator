package deny

import (
	"github.com/kartverket/ztoperator/pkg/authrules"
	"github.com/kartverket/ztoperator/pkg/model"
	"github.com/kartverket/ztoperator/pkg/resourcegenerators/authorizationpolicy"
	istioclientsecurityv1 "istio.io/client-go/pkg/apis/security/v1"
	v1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func GetDesired(scope *model.Scope, objectMeta v1.ObjectMeta) *istioclientsecurityv1.AuthorizationPolicy {
	ruleSet := authrules.Resolve(scope)
	if len(ruleSet.DenyUnlessConditions) == 0 {
		return nil
	}

	return authorizationpolicy.DenyAuthorizationPolicy(scope, objectMeta, authrules.ToIstioDenyRules(ruleSet))
}
