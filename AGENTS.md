# Agent Instructions for Ztoperator

## Project Overview

Ztoperator is a Kubernetes Operator built with **Kubebuilder** that enforces Zero Trust security for workloads by integrating with **Istio** and **OAuth 2.0**. It is part of Kartverket's **SKIP platform** (`skip.kartverket.no`) and works alongside **Skiperator** (`github.com/kartverket/skiperator`), which manages the lifecycle of workloads.

The operator is owned by team **tilgangsstyring** (access management) and is registered in Backstage (`catalog-info.yaml`).

## Domain Model

### Custom Resource: `AuthPolicy`

The single CRD `AuthPolicy` (`ztoperator.kartverket.no/v1alpha1`) is the only user-facing resource. It provides a high-level abstraction for configuring authentication and authorization using OAuth 2.0 / OIDC.

An `AuthPolicy` targets workloads via `spec.selector.matchLabels` and generates the following child resources (owned via `ownerReference`):

| Generated Resource | Naming Convention | Purpose |
|---|---|---|
| `RequestAuthentication` | `<authpolicy-name>` | JWT validation rules (issuer, JWKS, audiences, claim-to-header mapping) |
| `AuthorizationPolicy` (DENY) | `<authpolicy-name>-deny-auth-rules` | Denies requests that fail claim-based conditions (DENY takes precedence over ALLOW) |
| `AuthorizationPolicy` (ALLOW/ignore) | `<authpolicy-name>-ignore-auth` | Allows unauthenticated requests matching `ignoreAuthRules` |
| `AuthorizationPolicy` (ALLOW/require) | `<authpolicy-name>-require-auth` | Allows authenticated requests matching `authRules` / `baselineAuth` |
| `EnvoyFilter` | `<authpolicy-name>-login` | OAuth2 Authorization Code Flow via Envoy's OAuth2 + Lua filters (only when `autoLogin.enabled: true`) |
| `Secret` | `<authpolicy-name>-envoy-secret` | HMAC + OAuth client secret for Envoy (only when `autoLogin.enabled: true`) |

### Status Phases

`AuthPolicy.status.phase` transitions through: `Pending` → `Ready` | `Failed`. Invalid configuration is rejected at admission (CRD validation and webhooks), so the controller never reconciles it.

- **Failed**: Reconciliation of child resources errors out.
- **Ready**: All child resources reconciled successfully.

## Architecture & Code Structure

### Reconciliation Flow

```
Controller.Reconcile()
  ├─ Fetch AuthPolicy
  ├─ resolveAuthPolicy()         ← Resolvers (internal/resolver/)
  │   ├─ ResolveOAuthCredentials   (reads Secret for clientID/clientSecret)
  │   ├─ ResolveDiscoveryDocument  (reads configured issuer, jwks, token, auth, endsession URIs)
  │   ├─ ResolveAutoLoginConfig    (builds Lua script config, sane defaults for redirect/logout paths)
  │   └─ ResolveAudiences          (static values or from ConfigMap/Secret references)
  ├─ validateAuthPolicy()        ← Validators (pkg/validation/)
  │   ├─ Path validation           (RFC 3986 pchar, template syntax {*}, {**})
  │   └─ Pod validation (final pod spec must have the envoy secret mounted in istio-proxy; sidecar injection must not be disabled)
  ├─ ControllerResources()        ← Builds list of 6 controller resources (internal/reconciler/resources.go)
  │   ├─ Secret
  │   ├─ EnvoyFilter
  │   ├─ RequestAuthentication
  │   ├─ AuthorizationPolicy (deny)
  │   ├─ AuthorizationPolicy (ignore)
  │   └─ AuthorizationPolicy (require)
  ├─ doReconcile()                ← Iterates and executes all actions
  └─ UpdateAuthPolicyStatus()     ← Status manager (internal/statusmanager/)
```

### Key Packages

| Package | Responsibility |
|---|---|
| `api/v1alpha1/` | CRD type definitions with kubebuilder markers; `AuthPolicy`, `AuthPolicySpec`, status, conditions |
| `cmd/main.go` | Entrypoint; scheme registration (Istio + K8s + ztoperator), manager setup |
| `internal/controller/` | Reconciler loop; resolves, validates, reconciles, updates status |
| `internal/reconciler/` | Generic adapter pattern for reconciling any `client.Object`. `resources.go` defines the 6 reconcile resources |
| `internal/names/` | Centralised child resource name generation functions (e.g. `EnvoyFilter`, `DenyPolicy`) |
| `internal/resolver/` | Resolvers: audience, OAuth credentials, discovery document, auto-login config |
| `internal/state/` | `Scope` struct — the resolved state bag passed through reconciliation (AuthPolicy + resolved values + descendants) |
| `internal/statusmanager/` | Condition building, phase/readiness determination, status updates |
| `internal/eventhandler/` | Base event handler logic shared by the three watchers below |
| `internal/eventhandler/pod/` | Watches Pods → enqueues all AuthPolicies in the same namespace for re-reconciliation |
| `internal/eventhandler/secret/` | Watches Secrets → same re-reconciliation trigger |
| `internal/eventhandler/configmap/` | Watches ConfigMaps → same re-reconciliation trigger |
| `internal/webhook/` | Admission webhooks: `pod_webhook.go` (mutating + validating) and `authpolicy_config.go` (validating/defaulting) |
| `pkg/resourcegenerators/` | Desired-state generators for each child resource type |
| `pkg/resourcegenerators/envoyfilter/` | EnvoyFilter generation (OAuth2 filter + Lua filter config patches) |
| `pkg/authrules/` | Format-agnostic authorization `RuleSet` resolved from the scope (`Resolve`) or from raw inputs (`ResolveFrom`), plus the Istio renderers (`ToIstioAllowRules`, `ToIstioDenyRules`). Single source of authorization semantics |
| `pkg/envoy/httpfilter/rbac/` | Envoy RBAC renderer for ambient (`FromRuleSet`): a DENY and an ALLOW `envoy.filters.http.rbac` filter behaving like the ones Istio generates from the AuthorizationPolicies (verified end to end by the `ambient mode` step of the Chainsaw tests). Filters run after `jwt_authn`, DENY first. Claims are read from `jwt_authn` payload metadata under `jwt_payload` (Istio uses `payload`) |
| `pkg/resourcegenerators/authorizationpolicy/` | Split into `deny/`, `ignore/`, `require/` sub-packages; thin wrappers rendering `authrules` as Istio policies |
| `pkg/resourcegenerators/requestauthentication/` | RequestAuthentication generation |
| `pkg/resourcegenerators/secret/` | Envoy Secret generation (HMAC + token secret) |
| `pkg/luascript/` | Lua script templating (`ztoperator.lua` embedded via `//go:embed`); handles login/logout/redirect/deny-redirect logic |
| `pkg/validation/` | Path validation (RFC 3986, template patterns `{*}` / `{**}`), pod validation (`pod_validation.go`); `path_classifier.go` distinguishes exact/prefix/template paths, `path_transformation.go` normalises them before matching |
| `pkg/reconciliation/` | `ControllerResource` interface and generic `ReconcilerAdapter[T]` / `ResourceReconciler[T]` types |
| `pkg/metrics/` | Prometheus gauge `ztoperator_authpolicy_info` with labels: name, namespace, state, owner, issuer, enabled, auto_login_enabled, protected_pod |
| `pkg/config/` | Env-based config via `envconfig`, including the allowed OAuth providers and their discovery endpoint values |
| `pkg/model/` | Resolved controller models and configured OIDC discovery values |
| `pkg/log/` | Thin wrapper around `logr.Logger` with Debug/Info/Warning/Error levels |
| `pkg/helperfunctions/` | Shared utilities (ObjectMeta builder, URL parsing, pod lookup, generic `Ptr()`, etc.) |

### Adapter Pattern for Reconciliation

The reconciler uses a **generic adapter pattern** with Go generics:

```go
ReconcilerAdapter[T client.Object]  →  ResourceReconciler[T]
```

Each `ResourceReconciler[T]` specifies:
- `DesiredResource`: the desired state (or nil to trigger deletion)
- `ShouldUpdate(current, desired T) bool`: comparison function
- `UpdateFields(current, desired T)`: field-level update function

The adapter handles the full lifecycle: **create if not found**, **update if changed**, **delete if desired is nil**.

### Scope (State Bag)

`state.Scope` is the central state object created during resolution and threaded through the entire reconciliation:

```go
type Scope struct {
    AuthPolicy           AuthPolicy
    Audiences            []string
    AutoLoginConfig      AutoLoginConfig
    OAuthCredentials     OAuthCredentials
    IdentityProviderUris IdentityProviderUris
    IstioAmbientConfig   IstioAmbientConfig
    Descendants          []Descendant[client.Object]  // tracks reconciled child resources + their status
}
```

## Coding Conventions

### Go Style

- **Go version**: see `go.mod`
- **Linter**: golangci-lint with config in `.golangci.yml`. Key linters: `revive`, `gocyclo`, `govet`, `staticcheck`, `errcheck`, `ginkgolinter`.
- **Formatting**: `gofmt` + `goimports` enforced.
- **Import shadowing**: Disallowed (`revive` rule `import-shadowing`).
- **Comment spacing**: Enforced (`revive` rule `comment-spacings`).
- **Line length**: `lll` linter enabled (relaxed for `api/` and `internal/` paths).
- Use structured key-value pairs for log messages: `rLog.Info("msg", "key1", value, "key2", value, ...)`. The `Logger` type in `pkg/log/` accepts `keysAndValues ...interface{}` for all levels.
- Use `helperfunctions.Ptr(value)` to create pointers from literal values.
- Use `helperfunctions.BuildObjectMeta(name, namespace)` to create ObjectMeta for child resources.

### Naming Conventions

- Child resource names derive from AuthPolicy name: `<authpolicy-name>`, `<authpolicy-name>-login`, `<authpolicy-name>-deny-auth-rules`, `<authpolicy-name>-ignore-auth`, `<authpolicy-name>-require-auth`, `<authpolicy-name>-envoy-secret`.
- Package naming follows Go convention (single lowercase word).
- Resource generator packages export a single `GetDesired(scope, objectMeta)` function.

### CRD / API Changes

When modifying `api/v1alpha1/authpolicy_types.go`:
1. Add appropriate `+kubebuilder:validation:*` markers for validation.
2. Run `mise run generate` to regenerate CRD manifests (`config/crd/bases/`) and `zz_generated.deepcopy.go`.
3. Update `examples/example.yaml` if the change affects user-facing fields.
4. Add Chainsaw e2e tests for new behavior.

### Kubebuilder Markers

RBAC permissions are declared via `+kubebuilder:rbac` comments on the `Reconcile` method in `authpolicy_controller.go`. When adding new resource types to watch/manage, update both the RBAC markers and `SetupWithManager()`.

## Testing

### Unit/Integration Tests (envtest + Ginkgo)

- Framework: envtest + Ginkgo/Gomega (BDD-style).
- Suite setup in `internal/controller/suite_test.go`: bootstraps envtest with CRDs from `config/crd/bases/`, registers Istio + ztoperator schemes.
- Run: `mise run test`
- Tests use a real API server (envtest) but no real cluster.

### End-to-End Tests (Chainsaw + Hurl)

- Framework: Kyverno Chainsaw for test orchestration, Hurl for HTTP assertions.
- Config: `test/chainsaw/config.yaml` (parallel: 40, timeouts configured).
- Test location: `test/chainsaw/authpolicy/<test-name>/`
- Each test folder contains:
  - `chainsaw-test.yaml` — test steps (create resources, wait, run hurl)
  - `authpolicy.yaml` — the AuthPolicy under test
  - `tests.hurl` — HTTP request/response assertions
- Shared resources: `test/resources/` (Skiperator Application, ingress configs).
- Mock OAuth2 server provides tokens for test assertions. Its issuers and token claims are configured in `config/local/mock-oauth2/config.json`.
- Sidecar/ambient parity: every test with Hurl assertions has a second `ambient mode` step that runs `scripts/chainsaw-ambient.sh` to enable `ZTOPERATOR_FEATURE_ISTIO_AMBIENT` (redeploying ztoperator), switch the Application to ambient (relabel namespace, add Envoy as a native sidecar mounting `<authpolicy-name>-envoy-bootstrap` and, with autoLogin, `<authpolicy-name>-envoy-secret`) and rerun the same Hurl files. Its `cleanup` disables the flag again. Toggling the global flag relies on `mise run chainsaw:test-all` running the tests one at a time (`--parallel 1`). New Hurl-based tests should get the same step.
- Run all: `mise run chainsaw:test-all`
- Run single: `mise run chainsaw:test-single test/chainsaw/authpolicy/<test-name>`
- The tests reach the cluster through a port-forward of the Istio ingress gateway to `127.0.0.1:8443` (started by `mise run expose-ingress`, which the Chainsaw tasks depend on) and get tokens from mock-oauth2 with `scripts/get-mock-oauth2-token.sh`.

### Test Naming

Chainsaw test directories use descriptive snake_case names that describe the scenario being tested (e.g., `auto_login_spa`, `claim_conditions`, `auto_login_rule_matching`). Each test covers one area of behaviour: prefer extending the policy and `.hurl` file of an existing test over adding a new test, since every test deploys its own application and runs once per Istio mode.

## Technology Stack & Compatibility

### Istio

- **Compatible versions**: see `istio.io/client-go` in `go.mod`.
- Istio API types used: `RequestAuthentication`, `AuthorizationPolicy` (from `security.istio.io/v1`), `EnvoyFilter` (from `networking.istio.io/v1alpha3`).
- The Istio client-go version in `go.mod` determines the Istio version used locally (`istio.io/client-go`).

### Envoy Filters (Execution Order)

The operator generates **one** `EnvoyFilter` resource (`<authpolicy-name>-login`, only when `autoLogin.enabled: true`). It inserts config patches into Envoy's built-in filter chain in strict order:

1. **`login` (Lua + OAuth2)** ← _generated by ztoperator_: Handles auto-login. If login succeeds, injects `Authorization: Bearer <token>` header.
2. **`jwt-auth` (JWT Authentication)** ← _Istio built-in_: Validates JWT token.
3. **`rbac` (RBAC)** ← _Istio built-in_: Enforces authorization rules based on validated JWT claims.

The Lua script (`pkg/luascript/ztoperator.lua`) is embedded at compile time via `//go:embed` and handles:
- OAuth2 redirect detection and bypass
- Logout (RP-initiated logout with `end_session_endpoint`)
- Rejecting cross-site requests (403) to the logout path, to prevent logout CSRF (see `docs/adrs`)
- Deny-redirect behavior for API endpoints
- Cookie-based session management

### OAuth 2.0 / OIDC Standards

- **OIDC Discovery**: endpoint values returned by providers' discovery documents are configured in `ZTOPERATOR_ALLOWED_OAUTH_PROVIDERS`; the operator does not fetch `wellKnownURI` at runtime.
- **RFC 8707**: `acceptedResources` implements Resource Indicators for audience-restricted access tokens.
- **RP-Initiated Logout**: `autoLogin.logoutPath` triggers redirect to the IdP's `end_session_endpoint`.
- **Known Norwegian IdPs**: ID-porten, Ansattporten (hardcoded well-known URIs in CRD CEL validation to enforce `acceptedResources`).
- **Configured Discovery Documents**: every allowed provider supplies `issuer`, `tokenEndpoint`, and `jwksURI`; `authorizationEndpoint` is required when auto-login is enabled, `endSessionEndpoint` is optional (enables RP-initiated logout and is required when an `AuthPolicy` sets `autoLogin.postLogoutRedirectUri`) and `privateKeyJwtAssertionAudience` is required when an `AuthPolicy` sets `oAuthCredentials.privateJwkKey`. The AuthPolicy webhook enforces these requirements.

### Skiperator Integration

Ztoperator works alongside Skiperator (`skiperator.kartverket.no/v1alpha1`):
- Skiperator's `Application` CRD manages pod lifecycle (deployments, services, ingress).
- AuthPolicy targets Skiperator-managed pods via label selectors.
- The `examples/example.yaml` shows both an `Application` and an `AuthPolicy` working together.
- Skiperator is installed in the local dev environment via `mise run skiperator:deploy` from `config/local/skiperator` (webhooks disabled). It and the prometheus-operator and liberator CRDs it needs are fetched from upstream URLs in `config/local/skiperator/{,crd/}kustomization.yaml`; the versions in those URLs are the single source of truth, updated with `mise run skiperator:update [version] [--liberator <commit>] [--sync-pins]` (defaults to the latest Skiperator release and the latest commit on the main branch of `nais/liberator`; `--sync-pins` sets the cert-manager and Gateway API versions in `mise.toml` to Skiperator's).

### Mounting the Envoy Secret in the Istio Sidecar

When `autoLogin` is enabled, the generated envoy secret (`<authpolicy-name>-envoy-secret`) must be mounted at `/etc/istio/config` in the `istio-proxy` container.
The mutating pod webhook (`PodCustomDefaulter` in `internal/webhook/v1/pod_webhook.go`) does this: it adds a secret volume and a read-only mount to the `istio-proxy` container (in `containers` or, for native sidecars, `initContainers`). If Istio has not injected the sidecar yet it does nothing; `reinvocationPolicy: IfNeeded` makes the API server call the webhook again once Istio has mutated the pod.
It does nothing if the user has set `sidecar.istio.io/userVolume`/`userVolumeMount` annotations (legacy approach) or if the secret is already mounted in `istio-proxy`.
The validating webhook runs after all mutations and only checks the resulting pod spec (an `istio-proxy` container mounting the secret at `/etc/istio/config`), regardless of whether it came from Istio's annotations, our webhook or a hand-written spec. It also rejects pods with `sidecar.istio.io/inject: "false"` (label or annotation) when the AuthPolicy is enabled, since the policy would not be enforced.
Both webhooks only apply to Skiperator-managed pods with a `ztoperator.kartverket.no/` annotation in `skip.kartverket.no/skip-managed` namespaces. The mutating webhook acts on `ztoperator.kartverket.no/inject: "true"`, the validating webhook on `ztoperator.kartverket.no/verify-authpolicy: "true"` or `ztoperator.kartverket.no/inject: "true"`; either one makes the webhook look up the pod's AuthPolicy (rejecting the pod if there is none), see `docs/adrs`. Only the `inject` and `verify-authpolicy` annotations are supported under the prefix, and their values must be `"true"` or `"false"`; anything else is rejected by both webhooks.

## Local Development

### Environment Setup

- **mise**: Installs Go (from `go.mod`) and all tools, and runs the tasks (`mise.toml`, file tasks in `mise-tasks/`, sourcing `scripts/lib.sh`). Tool downloads are pinned in `mise.lock` (Linux + macOS); run `mise lock --platform linux-x64,linux-arm64,macos-x64,macos-arm64` after changing a version in `mise.toml` or bumping the go directive, `istio.io/client-go` (istioctl) or `sigs.k8s.io/controller-runtime` (setup-envtest) in `go.mod`. Always invoke tasks as `mise run <task>`: `generate`, `fmt`, `install` and `uninstall` clash with built-in mise commands. Never use `exec()` in mise templates to call mise-managed tools (it recurses through the shims); use `read_file()` like the `[vars]` in `mise.toml`.
- **Kind**: Local Kubernetes cluster (`kind-ztoperator` context). Tasks always pass `--context "$KUBECONTEXT"`; `KIND_CLUSTER_NAME` and `KUBECONTEXT` can be overridden in a gitignored `mise.local.toml`.
- Components installed locally: Istio, cert-manager, Gateway API CRDs, Skiperator, mock-oauth2-server. Their versions are `[vars]` in `mise.toml`, except Skiperator and its CRDs (URLs in `config/local/skiperator`); Istio follows `istio.io/client-go` in `go.mod`. The envtest CRDs in `hack/crd` follow the same Skiperator and Istio versions: `mise run generate` regenerates them with `hack/url2crd`, whose URL placeholders read `go.mod` and the Skiperator kustomization, and downloads only when a version changed. Local-only manifests live in `config/local/`.
- Component tasks are idempotent: kubectl-applied resources are always applied server-side, while kind, Istio and the gateway Helm release are skipped when they are at the desired version and ready. `mise run setup` runs them in parallel, ordered by `wait_for`; run on their own, they fail with a hint to run `mise run setup` if a prerequisite is missing.
- Local config: `config/manager/base/.env` holds `ZTOPERATOR_GIT_REF`; `config/manager/base/oauth-providers.json` holds `ZTOPERATOR_ALLOWED_OAUTH_PROVIDERS` (multiline JSON). It is the single source for `mise run deploy` (kustomize `configMapGenerator` `files:`), `mise run dev:run` and the IDE run config (both via `scripts/local-env.sh`), and the envtest suite in `internal/controller`. Other Go tests define their own hermetic providers.
- IDE run configs: `.run/Ztoperator.run.xml`, `.run/Setup.run.xml` (JetBrains GoLand/IntelliJ). Setup runs `scripts/install-mise.sh run dev:prepare`. mise's postinstall hook runs `scripts/setup-ide.sh`, which points the IDE at the mise-installed Go SDK.

### Key mise Tasks

| Task | What it does |
|---|---|
| `mise run setup` | Full local environment setup (cluster + all dependencies + ztoperator CRDs), idempotent |
| `mise run dev:run` | Run operator from host machine (after `dev:prepare`) |
| `mise run build` | Generate + fmt + vet + compile the manager binary |
| `mise run deploy` | Build image, deploy operator to kind cluster |
| `mise run undeploy` | Remove the deployed operator |
| `mise run generate` | Regenerate CRDs, RBAC, DeepCopy code and the envtest CRDs in `hack/crd` (skipped when sources and outputs are unchanged) |
| `mise run test` | Run envtest/Ginkgo unit+integration tests |
| `mise run lint` | Run golangci-lint |
| `mise run lint:fix` | Run golangci-lint and auto-fix issues |
| `mise run chainsaw:test-all` | Run all Chainsaw e2e tests |
| `mise run chainsaw:test-single <path>` | Run a single Chainsaw test directory |
| `mise run cluster:delete` | Delete kind cluster |

Run `mise tasks` for the full list (`mise tasks --hidden` includes the checks used by other tasks).

### Verification Workflow

After making code changes, run the following in order:

1. **If `api/v1alpha1/` types changed**: `mise run generate`
2. **Compile check**: `mise run build`
3. **Unit tests**: `mise run test`
4. **Lint**: `mise run lint` (use `mise run lint:fix` to auto-fix formatting issues)

## Git Conventions

See [CONTRIBUTING.md#git-conventions](CONTRIBUTING.md#git-conventions).

## Dependency Management

See [CONTRIBUTING.md#managing-dependencies-and-patching-vulnerabilities](CONTRIBUTING.md#managing-dependencies-and-patching-vulnerabilities).

## CI/CD

- **Build & Deploy**: `.github/workflows/build-and-deploy.yaml` — builds container image, pushes to `ghcr.io`.
- **Tests**: `.github/workflows/test-and-compare-code-coverage.yml`, `.github/workflows/test-chainsaw.yml`.
- **Lint**: `.github/workflows/golangci-lint.yml`.
- **Releases**: `.github/workflows/release-version.yaml` with GoReleaser (`.goreleaser.yaml`).
- **Dependency updates**: Dependabot for `gomod`, `github-actions` and `docker` (weekly on Monday 08:00 Europe/Oslo).

## Important Constraints

1. **Never manually edit** `config/crd/bases/` or `zz_generated.deepcopy.go` — these are generated by `mise run generate`.
2. **EnvoyFilter is alpha API** (`networking.istio.io/v1alpha3`) — it may change across Istio versions.
3. **DENY AuthorizationPolicies take precedence** over ALLOW — ordering matters in Istio's policy evaluation.
4. **The Lua script is embedded at compile time** — changes to `pkg/luascript/ztoperator.lua` require recompilation.
5. **Pod/Secret/ConfigMap watches trigger full namespace reconciliation** — every Pod, Secret, or ConfigMap change in a namespace re-reconciles all AuthPolicies in that namespace (see `internal/eventhandler/`).
6. **CEL validation rules** on the CRD enforce constraints at admission time (e.g., `acceptedResources` required for ID-porten/Ansattporten).

## Keeping Documentation Up-to-Date
- Update this document when making significant changes to architecture, code structure, conventions etc.
- Ensure that specific references to packages, patterns, versions etc. are updated as the code evolves.

## Decisions (ADRs)

Important decisions are recorded as Architecture Decision Records in `docs/adrs`. Examples are choosing a library or
framework, changing the API contract, and security-relevant choices. Read the relevant ADRs before changing what they
cover. When a change makes a decision like this, suggest an ADR, but don't write one unless asked.

There are two templates. Pick the one that fits how much is at stake, or ask for guidance if unsure:

- **Brief** (`template-brief.md`): the decision is easy to reverse, or the best option is fairly obvious. A few
  sentences each for the context, the decision and the consequences are enough.
- **Detailed** (`template-detailed.md`): the decision is costly to reverse, affects callers or other teams, or real
  alternatives were weighed. It needs the full problem statement, the options considered with their pros and cons,
  and why the chosen option won. Ask for guidance with regards to list of deciders (individuals or teams who contributed
  to the decision).

Name files `YYYY-MM-DD-title.md`, using the date of the decision and a lowercase, hyphenated title. Never change or
rewrite an accepted ADR, other than updating status if it is superseded. Write a new one that supersedes it, and update
the old one's status.
