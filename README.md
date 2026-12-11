<p align="center">
  <img src="ztoperator_logo.png" alt="Ztoperator Logo" width="600"/>
</p>

**Ztoperator** is a Kubernetes Operator that simplifies and enforces Zero Trust security for workloads by integrating with **Istio** and **OAuth 2.0**.

At the heart of Ztoperator is the custom resource definition (**CRD**) `AuthPolicy`, which provides a high-level abstraction for configuring authentication and authorization rules using **OAuth 2.0** and **OpenID Connect (OIDC)**.

## 📚 Table of Contents

- [✨ Core Functionality](#-core-functionality)
- [🔧 Example AuthPolicy](#-example-authpolicy)
- [⚙️ Configuration](#️-configuration)
- [🧪 Local Development](#-local-development)
- [🔍 How Ztoperator Works](#-how-ztoperator-works)
- [🛠️ EnvoyFilter Execution Order](#️-envoyfilter-execution-order)
- [📊 Ztoperator Prometheus Metrics](#-ztoperator-prometheus-metrics)



---

## ✨ Core Functionality

Ztoperator introduces a single CRD: `AuthPolicy`. It allows you to:

- Define authentication and authorization policies for workloads.
- Integrate with any identity provider that supports OAuth 2.0 and OIDC.
- Validate request authenticity using [Istio's `RequestAuthentication`](https://istio.io/latest/docs/reference/config/security/request_authentication/).
- Authorize access based on JWT claims using [Istio's `AuthorizationPolicy`](https://istio.io/latest/docs/reference/config/security/authorization-policy/).
- Optionally support the **OAuth 2.0 Authorization Code Flow** using Envoy’s [OAuth2 filter](https://www.envoyproxy.io/docs/envoy/latest/configuration/http/http_filters/oauth2_filter), including RP-initiated logout.
- Require claims on every non-ignored request with `baselineAuth`, restrict audiences with `allowedAudiences` and `acceptedResources` ([RFC 8707](https://datatracker.ietf.org/doc/html/rfc8707)), and copy claims to request headers with `outputClaimsToHeaders`.

An `AuthPolicy` selects workloads with `spec.selector.matchLabels` and generates the following resources, all owned by the `AuthPolicy`:

| Resource | Name | Purpose |
|---|---|---|
| `RequestAuthentication` | `<authpolicy-name>` | JWT validation (issuer, JWKS, audiences, claim-to-header mapping) |
| `AuthorizationPolicy` (DENY) | `<authpolicy-name>-deny-auth-rules` | Denies requests that fail claim-based conditions |
| `AuthorizationPolicy` (ALLOW) | `<authpolicy-name>-ignore-auth` | Allows unauthenticated requests matching `ignoreAuthRules` |
| `AuthorizationPolicy` (ALLOW) | `<authpolicy-name>-require-auth` | Allows authenticated requests matching `authRules` / `baselineAuth` |
| `EnvoyFilter` | `<authpolicy-name>-login` | OAuth2 Authorization Code Flow (only when `autoLogin.enabled: true`) |
| `Secret` | `<authpolicy-name>-envoy-secret` | HMAC and client secret for Envoy (only when `autoLogin.enabled: true`) |

`status.phase` is `Pending` until the resources are reconciled, then `Ready`, or `Failed` if reconciliation errors out.
Invalid configuration is rejected at admission by the CRD validation and the webhooks.

## 🔧 Example `AuthPolicy`

The following `AuthPolicy` manifest configures access control for workloads labeled `app: some-app`. 
It integrates with an external OAuth 2.0 and OpenID Connect (OIDC) provider with a well-known endpoint at `https://example.com/.well-known/openid-configuration`.
It allows unauthenticated GET requests to `/public` and enforces that GET, POST and PUT towards `/admin` requires an authenticated JWT with the claim `role` set to `admin`. 
It also supports automatic OAuth 2.0 login with specified scopes and redirect/logout paths. Automatic OAuth 2.0 login will trigger on requests towards protected endpoints, 
except for requests towards `/api*` where `denyRedirect` is set to `true`. Endpoints not explicitly mentioned in the manifest require authentication by default. 

```yaml
apiVersion: ztoperator.kartverket.no/v1alpha1
kind: AuthPolicy
metadata:
  name: auth-policy
spec:
  selector:
    matchLabels:
      app: some-app
  enabled: true
  wellKnownURI: https://example.com/.well-known/openid-configuration
  allowedAudiences:
    - value: static-audience-1
    - value: static-audience-2
    - valueFrom:
        configMapKeyRef:
          name: configmap
          key: AUDIENCE
    - valueFrom:
        secretKeyRef:
          name: secret
          key: AUDIENCE
  acceptedResources:
    - https://some-app.com
  autoLogin:
    enabled: true
    logoutPath: /logout
    redirectPath: /oauth2/callback
    postLogoutRedirectUri: https://some-app.com
    loginParams:
      acr_values: substantial
    scopes:
      - openid
      - profile
  oAuthCredentials:
    clientIDKey: CLIENT_ID
    clientSecretKey: CLIENT_SECRET
    secretRef: oauth-secret
  authRules:
    - paths:
        - /api*
      denyRedirect: true
    - paths:
        - /admin
      methods:
        - GET
        - POST
        - PUT
      when:
        - claim: role
          values:
            - "admin"
  ignoreAuthRules:
    - paths:
        - /public
      methods:
        - GET
```

## ⚙️ Configuration

Ztoperator is configured through environment variables:

| Variable | Description |
|---|---|
| `ZTOPERATOR_ALLOWED_OAUTH_PROVIDERS` | Required JSON object containing allowed OAuth providers and the endpoint values from their discovery documents. |
| `ZTOPERATOR_GIT_REF` | Git reference used in links to documentation. Defaults to `main`. |
| `ZTOPERATOR_FEATURE_ISTIO_AMBIENT` | Enables support for workloads in Istio ambient mode. Defaults to `false`. |
| `ZTOPERATOR_ENVOY_PORT`, `ZTOPERATOR_ENVOY_PROBE_PORT`, `ZTOPERATOR_ENVOY_ADMIN_PORT` | Ports of the Envoy proxy used for ambient workloads. Default to `18080`, `18081` and `18082`. |

Ztoperator always runs with webhooks enabled.

Example provider configuration:

```yaml
ZTOPERATOR_ALLOWED_OAUTH_PROVIDERS: |
  {
    "login.microsoftonline.com": {
      "wellKnownURI": "https://login.microsoftonline.com/example/v2.0/.well-known/openid-configuration",
      "requireAudience": true,
      "issuer": "https://login.microsoftonline.com/example/v2.0",
      "authorizationEndpoint": "https://login.microsoftonline.com/example/oauth2/v2.0/authorize",
      "tokenEndpoint": "https://login.microsoftonline.com/example/oauth2/v2.0/token",
      "jwksURI": "https://login.microsoftonline.com/example/discovery/v2.0/keys",
      "endSessionEndpoint": "https://login.microsoftonline.com/example/oauth2/v2.0/logout"
    },
    "test.maskinporten.no": {
      "wellKnownURI": "https://test.maskinporten.no/.well-known/oauth-authorization-server",
      "requireAudience": false,
      "issuer": "https://test.maskinporten.no/",
      "tokenEndpoint": "https://test.maskinporten.no/token",
      "jwksURI": "https://test.maskinporten.no/jwk"
    }
  }
```

When `requireAudience` is enabled, the webhook requires `allowedAudiences` in the `AuthPolicy`.
`issuer`, `tokenEndpoint`, and `jwksURI` are required for every provider. `authorizationEndpoint` is
optional, but required when an `AuthPolicy` enables auto-login. `endSessionEndpoint` is optional and enables
RP-initiated logout; without it, the webhook rejects `AuthPolicy` resources that set
`autoLogin.postLogoutRedirectUri`. `privateKeyJwtAssertionAudience` is optional, but required when an `AuthPolicy` uses
`oAuthCredentials.privateJwkKey` (`private_key_jwt` client authentication).
Ztoperator reads these values from configuration and does not fetch the `wellKnownURI` at runtime.

## 🧪 Local Development

Refer to [CONTRIBUTING.md](CONTRIBUTING.md) for instructions on how to run and test Ztoperator locally.

## 🔍 How Ztoperator Works

Ztoperator enforces **authentication** and **authorization** for incoming traffic by leveraging Istio's capabilities in combination with a generated **EnvoyFilter** for auto-login. Together they:

- Handle OAuth 2.0 Authorization Code Flow (EnvoyFilter, only with auto-login).
- Validate JWT tokens (`RequestAuthentication`).
- Enforce access rules based on claims (`AuthorizationPolicy`).

The diagram below shows how the Envoy filters are executed inside the Istio sidecar proxy for each pod. All incoming traffic flows through the sidecar proxy **before reaching the application container**.

- **Pod A** has both authentication/authorization and auto-login enabled.
- **Pod B** has only authentication/authorization enabled (no auto-login).

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="./ztoperator_arch_dark.png">
  <img alt="The EnvoyFilters used and their execution in the Istio sidecar proxy." src="./ztoperator_arch_light.png" width="600">
</picture>

### ⛰ Mounting OAuth Credentials in the Istio Sidecar

The protected workload must mount a Secret generated by Ztoperator into the `istio-proxy` sidecar to enable the OAuth 2.0 Authorization Code Flow. 
This Secret contains the credentials required by the Envoy OAuth2 filter and follows a naming convention based on the associated AuthPolicy: `<authpolicy-name>-envoy-secret`. 
For example, an AuthPolicy named `auth-policy` will result in a Secret named `auth-policy-envoy-secret`.

Ztoperator mounts the Secret for you through a mutating webhook. For Skiperator-managed pods with the `ztoperator.kartverket.no/inject: "true"` annotation, 
the webhook adds the Secret as a volume and mounts it read-only at `/etc/istio/config` in the `istio-proxy` container. No Istio annotations are needed.
A validating webhook then checks the final pod spec. It acts on `ztoperator.kartverket.no/inject: "true"` and on `ztoperator.kartverket.no/verify-authpolicy: "true"`,
and rejects the pod if there is no matching `AuthPolicy`. Both webhooks only apply to Skiperator-managed pods in namespaces labeled `skip.kartverket.no/skip-managed: "true"`.

The webhook does nothing if you have already set the `sidecar.istio.io/userVolume` / `sidecar.istio.io/userVolumeMount` annotations yourself, 
or if the Secret is already mounted in `istio-proxy`. Pods with `sidecar.istio.io/inject: "false"` are rejected when an enabled AuthPolicy targets them, 
since the policy is enforced by the sidecar.

### Istio ambient mode

With `ZTOPERATOR_FEATURE_ISTIO_AMBIENT` enabled, Ztoperator also supports workloads in ambient mode. There is no sidecar, so Ztoperator generates an Envoy bootstrap
(`<authpolicy-name>-envoy-bootstrap`) with the OAuth2, Lua, `jwt_authn` and RBAC filters. The RBAC filters behave like the ones Istio generates from the `AuthorizationPolicy` resources.
The workload runs Envoy as a native sidecar that mounts the bootstrap. See [docs/adrs](docs/adrs) for the reasoning behind the design.

## 🛠️ EnvoyFilter Execution Order

The Envoy filters are applied in a strict sequence:

1. **`login` filter**: Handles auto-login logic. If login is triggered and successfully performed, it injects an `Authorization` header with a bearer token.
2. **`jwt-auth` filter**: Validates the JWT token included in the request.
3. **`rbac` filter**: Processes access control rules based on claims in the validated JWT.

> [!NOTE]
> The `rbac` filter only evaluates rules **after** successful JWT validation, and enforce rules based on claims provided by the `jwt-auth` filter. Consequently, if JWT validation fails, the request is denied before authorization rules are checked.

## 📊 Ztoperator Prometheus Metrics

Ztoperator exposes both the **standard out-of-the-box metrics** provided by
[operator-sdk](https://sdk.operatorframework.io/docs/building-operators/golang/advanced-topics/metrics/)
as well as a **custom metric** called `ztoperator_authpolicy_info`.

`ztoperator_authpolicy_info` is a gauge vector with the following labels:

- `name`: Name of the `AuthPolicy`
- `namespace`: Namespace where the `AuthPolicy` resides
- `state`: Observed state of the `AuthPolicy` (`Pending`, `Ready`, `Failed`)
- `owner`: Value of the `team` label on the namespace resource where the `AuthPolicy` resides
- `issuer`: Configured OAuth 2.0 issuer
- `enabled`: Whether the `AuthPolicy` is enabled
- `auto_login_enabled`: Whether auto-login is enabled
- `protected_pod`: The name of the pod protected by the `AuthPolicy`
