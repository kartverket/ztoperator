# One Chainsaw test per behaviour

## Status

Accepted.

Deciders: Team tilgangsstyring

## Context

The Chainsaw suite had 31 tests. Each test deploys its own application and AuthPolicy, waits for them, and runs its
Hurl files twice: once with the workload in sidecar mode and once in ambient mode, which redeploys ztoperator to toggle
`ZTOPERATOR_FEATURE_ISTIO_AMBIENT`. The tests run one at a time, so the cost of a test is mostly this setup and not the
requests it sends.

An audit of the suite showed that many tests asserted the same behaviour:

- Some had identical AuthPolicies and identical Hurl files, differing only in how the Envoy secret was mounted
  (`auto_login_callback_path`, `auto_login_istio_annotations`, `auto_login_webhook_mount`) or in a path syntax that
  renders to the same rule (`auto_login_saas`, `auto_login_saas_match_any_suffix`).
- Some used the same AuthPolicy as another test and only added a few requests (`auto_login_rp_initiated_logout`,
  `auto_login_cookie_samesite`, `auto_login_authorization_header_pass_through`).
- Some were subsets of another test (`only_authentication`), or tested the same rule and claim semantics on different
  paths (`one_provider`, `overlapping_authrules`, `smapi`, `multiple_when_claims` and the `baseline_auth_with_*` claim
  tests).
- Some only checked admission (`webhook_invocation`, `webhook_sidecar_injection_disabled`,
  `auto_login_istio_annotations_wrong_secret`), which the envtest webhook suite in `internal/webhook/v1` already covers.
- `auto_login_private_jwk` only asserted the redirect to the authorize endpoint, which does not use the private key,
  and `ambient-workload` set up an ambient workload by hand that every test now gets in its ambient step.

## Decision

Chainsaw tests cover behaviour that needs real Istio and Envoy, and there is one test per area of behaviour. Tests
with the same purpose are merged into one AuthPolicy and one set of Hurl files, and tests that assert nothing beyond
other tests or the Go tests are removed. The suite goes from 31 to 10 tests:

| Test                             | Replaces                                                                                                                                                                                             |
|----------------------------------|------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| `authz_rules`                    | `only_authentication`, `only_ignore_auth_rules`, `one_provider`, `overlapping_authrules`, `smapi`                                                                                                    |
| `claim_conditions`               | `multiple_when_claims`, `baseline_auth_with_multiple_claims_different_keys`, `baseline_auth_with_multiple_claims_same_key`, `baseline_auth_with_single_claim_multiple_values`                         |
| `auto_login_saas`                | `auto_login_saas`, `auto_login_saas_match_any_suffix`, `auto_login_authorization_header_pass_through`, `auto_login_rp_initiated_logout`, `auto_login_cookie_samesite`, part of `auto_login_post_logout_redirect_uri` |
| `auto_login_authorize_params`    | `accepted_resources`, `auto_login_with_login_params`, part of `auto_login_post_logout_redirect_uri`                                                                                                  |
| `auto_login_rule_matching`       | `auto_login_overlapping_rules`, `paths_with_hyphen`                                                                                                                                                  |
| `auto_login_callback_path`       | `auto_login_callback_path`, `auto_login_webhook_mount` (the secret is mounted by the mutating webhook)                                                                                               |
| `auto_login_ignore_auth_on_root` | unchanged                                                                                                                                                                                            |
| `auto_login_spa`                 | unchanged                                                                                                                                                                                            |
| `baseline_auth_with_auth_rules`  | unchanged                                                                                                                                                                                            |
| `output_claims_to_headers`       | unchanged                                                                                                                                                                                            |

Removed without replacement: `ambient-workload`, `webhook_invocation`, `webhook_sidecar_injection_disabled`,
`auto_login_istio_annotations_wrong_secret`, `auto_login_istio_annotations` (mounting a volume from the
`sidecar.istio.io/userVolume` annotations is Istio's behaviour, and the webhook tests cover that ztoperator leaves
such pods alone) and `auto_login_private_jwk`.

New behaviour is tested by extending the AuthPolicy and Hurl files of the test for that area, and a new test is only
added for an area no test covers.

## Consequences

- The suite deploys 10 applications instead of 31 and toggles the ambient feature flag 10 times instead of 31.
- Merged policies share one application, so their rules can interact. Merged cases are kept apart with path prefixes
  (for example `/v2/` in `authz_rules` and `/open/` in `auto_login_rule_matching`), and a new rule must not change the
  result of existing requests in the same test.
- Hurl keeps cookies set by responses for later requests in the same file, so the order of requests matters. In
  `auto_login_saas`, requests that must not have a session run before the request that establishes one.
- A failing test covers more behaviour than before, so the failing request, not the test name, shows what broke.
- Admission and generated manifests are only tested in the Go tests (envtest and unit tests), not in Chainsaw.
- Accepted ADRs that name removed tests are left as they are: the logout checks from
  `auto_login_rp_initiated_logout` ([2026-11-02-reject-cross-site-logout-requests](2026-11-02-reject-cross-site-logout-requests.md))
  are now in `auto_login_saas`, and the end-to-end check of the mutating webhook from `auto_login_webhook_mount`
  ([2026-11-06-mutating-webhook-reinvocation-and-edge-cases](2026-11-06-mutating-webhook-reinvocation-and-edge-cases.md))
  is now in `auto_login_callback_path`.
