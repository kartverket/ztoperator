# Share one authorization rule set between AuthorizationPolicies and Envoy RBAC filters, mirroring Istio's RBAC output

Status: proposed  
Deciders: tilgangsstyring

## Context and Problem Statement
In sidecar mode Ztoperator turns an `AuthPolicy` into three Istio `AuthorizationPolicy` resources (DENY, ignore-ALLOW, require-ALLOW). For Istio ambient workloads it generates an Envoy bootstrap instead, which already contains the Lua, OAuth2 and `jwt_authn` filters. The authorization part must now be expressed as Envoy RBAC HTTP filters.

How do we produce RBAC filters that behave exactly like what Istio generates from the AuthorizationPolicies, without maintaining two independent copies of the authorization semantics?

## Decision Drivers
* The RBAC filters must be behaviourally identical to Istio's, since this is a security boundary.
* Sidecar and ambient mode must never diverge in what they allow or deny.
* The semantics (baseline claims, ignore rules, auth rules, path templates, `acceptedResources`) should be defined once.
* Compatibility is defined by the Istio version in `go.mod` (`istio.io/api`, `istio.io/client-go`).
* The bootstrap code path has no `state.Scope`.

## Considered Options
* Duplicate the logic: write a separate RBAC generator next to the AuthorizationPolicy generators
* Shared format-agnostic rule set (`pkg/authrules`) with an Istio renderer and an Envoy RBAC renderer, validated by e2e tests against an ambient workload
* Let Istio translate: build AuthorizationPolicies and convert them to RBAC with Istio's own (internal) translation code

## Decision Outcome
Chosen option: "Shared format-agnostic rule set with two renderers", because it keeps one source of authorization semantics and lets e2e tests verify the ambient behaviour against real Envoy.

* `pkg/authrules` resolves an `AuthPolicy`, identity provider URIs and audiences into a `RuleSet` (`Resolve` from a scope, `ResolveFrom` from raw inputs) and renders it to Istio rules (`ToIstioAllowRules`, `ToIstioDenyRules`). The `deny`, `ignore` and `require` generators are thin wrappers.
* `pkg/envoy/httpfilter/rbac` renders the same `RuleSet` as two `envoy.filters.http.rbac` filters: DENY first, then ALLOW. The ignore and require policies are two named policies in the one ALLOW filter. An ALLOW filter with zero policies is never emitted, as it would deny everything.
* The filters run after `jwt_authn` and before the router. Claim conditions are metadata matchers on `jwt_authn` payload metadata.
* The matchers are ported from Istio 1.31.4, since they define the behaviour: `*` is `.+`, `x*`/`*x` are prefix/suffix matches, `{*}`/`{**}` use the URI template extension, methods match case-insensitively and a claim matches whether it is a string or a list. Structure that only exists in Istio's output (namespaced policy names, the dry-run shadow stat prefix, single-element `and`/`or` sets) is left out, and our `jwt_authn` stores the payload under `jwt_payload` instead of Istio's `payload`.
* Behaviour is verified end to end: every Chainsaw test with Hurl assertions reruns them after switching the workload to ambient mode, so both modes must pass the same assertions. Unit tests assert the translation of each matcher, not the exact config.

### Positive Consequences
* Sidecar and ambient authorization share the same semantics; a rule change is made once.
* Divergence from sidecar behaviour is caught by e2e assertions, without asserting on Istio's exact config.
* Fixed a latent bug where rule slices were appended to in loops and could be shared.

### Negative Consequences
* The RBAC renderer copies Istio's translation logic, so it must be re-verified on Istio upgrades.
* Uses Envoy's deprecated metadata principal, as Istio does (`//nolint:staticcheck`).
* Only the scenarios covered by the Hurl-based Chainsaw tests are verified against real Envoy, and the ambient step roughly doubles their run time.

## Pros and Cons of the Options
### Duplicate the logic
* Good, because it is quick and each renderer stays simple
* Bad, because semantics will drift between sidecar and ambient
* Bad, because every rule change must be made twice

### Shared rule set with two renderers
* Good, because there is one source of truth and thin, testable renderers
* Good, because the same behaviour can be asserted end to end in both modes
* Bad, because it adds an intermediate representation and a refactor of the existing generators
* Bad, because Istio's translation is still re-implemented

### Let Istio translate
* Good, because behaviour would be identical by construction
* Bad, because Istio's translation code is internal and not a stable API
* Bad, because it would tie the operator to Istio's control-plane packages and needs data (e.g. JWT metadata keys) that differs in our bootstrap

## References
* Istio 1.31.4 RBAC matcher and policy translation (`pilot/pkg/security/authz`)
