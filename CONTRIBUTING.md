# Contributing guides
## Getting started

Ztoperator uses [mise](https://mise.jdx.dev/) to install Go (at the version in `go.mod`) and the other tools, and to run
the development tasks. Install mise by following the [getting started guide](https://mise.jdx.dev/getting-started.html),
or run `./scripts/install-mise.sh`, which offers to install it for you. Then trust the project's `mise.toml` and set up
the local Kubernetes cluster (with [kind](https://kind.sigs.k8s.io/)):
```bash
mise trust
mise run setup
```
mise installs the tools the first time a task runs. List the tasks with `mise tasks`, and always run them with
`mise run <task>`: `generate`, `fmt`, `install` and `uninstall` are also built-in mise commands. If you
[activate mise](https://mise.jdx.dev/getting-started.html#activate-mise) in your shell, the tools are also available
directly, including useful extras like `kubectx`, `k9s`, `cloud-provider-kind` and `kubefwd`.

The local Kubernetes cluster will have the following components installed and configured:
- Istio as service mesh
- Cert-manager to manage TLS certificates for webhook communication
- Skiperator to manage the lifecycle of the workloads deployed in the cluster
- Mock-OAuth2-Server to mock an external identity provider for testing purposes.

If you use GoLand or IntelliJ, `mise install` (and any task that installs tools) also points the IDE at the
mise-installed Go SDK, see [scripts/setup-ide.sh](scripts/setup-ide.sh).

## Run ztoperator locally

### Run on your host machine

To run ztoperator with the local cluster, you can press `Run` on the run configuration called `Ztoperator` (if you have
the project open in a JetBrains IDE), or run the following command in the terminal:
```bash
mise run dev:run
```
Both prepare the cluster for it with `mise run dev:prepare`, which requires the `kind-ztoperator` context to be your
current context.

### Run in the local cluster

To run ztoperator in the local cluster, build and deploy a local image of ztoperator to the cluster with:
```bash
mise run deploy
```
Remove it again with `mise run undeploy`.

You can then verify that everything is working correctly by applying the example `AuthPolicy` + Skiperator
`Application` from the [examples](examples) folder.

```bash
kubectl apply -f examples/example.yaml
```

> [!TIP]
> If you wish to test the features of Ztoperator manually, you may want to ensure that requests are routed to the pod through Istio service mesh. 
> One way to achieve this is to use [cloud-provider-kind](https://github.com/kubernetes-sigs/cloud-provider-kind) which sets up an external IP-address 
> that routes requests to Istio's configured load balancer.

## Running tests

We use [envtest](https://book.kubebuilder.io/reference/envtest) and [Ginko](https://onsi.github.io/ginkgo/) for our unit and integration tests, as well as [chainsaw](https://kyverno.github.io/chainsaw/0.2.3/) for end-to-end testing.

To run the Ginko tests locally, run the following command in the terminal:
```bash
mise run test
```

The end-to-end tests run against ztoperator either on your host or deployed to the local cluster. They reach the
cluster through a port-forward of the Istio ingress gateway to `127.0.0.1:8443`, which the tasks start in the
background if it is not running. Run all end-to-end tests, one at a time, with
```bash
mise run chainsaw:test-all
```
or run a single test with
```bash
mise run chainsaw:test-single test/chainsaw/authpolicy/<TEST FOLDER>
```

## Git Conventions

### Commit Strategy
- Separate features or bug fixes should be implemented in separate commits.
- Each commit should represent one logical change that compiles and passes tests on its own.
- Refactoring and/or improving code quality should be done in separate commits from feature changes.
- Do not mix refactoring or unrelated changes with feature changes in the same commit.
- Changes and corresponding tests for those changes should be in the same commit.

### Commit Messages

- Limit the subject line to 50 characters
- Capitalize the subject line
- Use the imperative mood in the subject line
- Do not end the subject line with a period
- Separate the subject from the body with a blank line
- Wrap the body at 72 characters
- Use the body to explain "what" and "why", not the "how" (unless the "how" is especially noteworthy or non-obvious). The code should show the "how".

Example:
```
Add validation for overlapping auth rules

Previously, overlapping paths between authRules and ignoreAuthRules
were silently accepted and produced undefined Istio behavior. This
change detects overlaps in the validating webhook and rejects the
AuthPolicy with a descriptive error message.
```

## Managing dependencies and patching vulnerabilities

### Managing Istio version
Since we depend on the istio.io/api and istio.io/client-go packages, the Istio version installed 
on the cluster — for both local development and CI/CD integration tests — is driven by the versions 
pinned in go.mod. The version of Istio should match the version running in your production Kubernetes cluster.  

### Managing the versions of the local cluster
The versions of Kubernetes, cert-manager and Gateway API are defined in `[vars]` in `mise.toml`, and are used when
running locally and when testing in CI/CD. Versions should match the versions running in your production Kubernetes
cluster. cert-manager and Gateway API must match the versions in Skiperator's `go.mod`.

Skiperator and the prometheus-operator and liberator CRDs it needs are installed from their upstream URLs, listed in
[config/local/skiperator](config/local/skiperator). The versions in those URLs are the single source of truth. Update
them with
```bash
mise run skiperator:update [version] [--liberator <commit>] [--sync-pins]
```
Without arguments it updates to the latest Skiperator release and to the latest commit on the main branch of
[nais/liberator](https://github.com/nais/liberator). Pass a version (without the `v` prefix) and/or `--liberator` to
choose them yourself. The task also takes the prometheus-operator version from Skiperator's `go.mod`. It fails if the
cert-manager or Gateway API version in `mise.toml` differs from Skiperator's, unless `--sync-pins` is given, which
updates them in `mise.toml`. Set `GITHUB_TOKEN` to avoid GitHub API rate limits.

The CRDs in [hack/crd](hack/crd/schemagen.go) that the envtest tests use follow the Skiperator version in
[config/local/skiperator](config/local/skiperator) and `istio.io/client-go` in `go.mod`, like the local cluster.
`mise run generate` (also run by `mise run build` and `mise run test`) regenerates them, downloading only when a version
changed. CI fails if they are not committed, so run it after bumping Istio, e.g. in Dependabot PRs.

### Managing helper tools
Versions for helper tools like Chainsaw, kubectl, kind and golangci-lint are defined in `[tools]` in `mise.toml`. Go,
istioctl and setup-envtest follow `go.mod`. Versions should be updated either regularly, or as is required when updating
other dependencies.

`mise.lock` pins the downloads of the tools for Linux and macOS. CI fails if it is not up to date, so update it after
changing a version in `mise.toml`, or bumping the go directive, `istio.io/client-go` or
`sigs.k8s.io/controller-runtime` in `go.mod`:
```bash
mise lock --platform linux-x64,linux-arm64,macos-x64,macos-arm64
```

The version of mise itself is pinned as `min_version` in `mise.toml` and `version` of `jdx/mise-action` in the
workflows. Update them together.

### Updating Go version
#### Updating Go version
1. Find a desired stable Go version [on the go.dev website](https://go.dev/dl/#stable)
2. Investigate changes between current and desired version, for instance through [the go release history page](https://go.dev/doc/devel/release),
   or by googling "Go <old_version> to <new_version> migration guide"
3. Update Go version in `go.mod`
4. Perform dependency updates for direct dependencies with `go get -u ./...`
5. Run `go mod tidy`
6. Update `mise.lock` (see [Managing helper tools](#managing-helper-tools))

#### Updating Golang base image version
1. Find a Golang docker image [on Docker Hub](https://hub.docker.com/_/golang/tags) corresponding to the Go version you
   updated to previously. As of August 2026, this is called "1.26.6-alpine3.24".
2. Copy the "index digest" (top left), and paste into all relevant Dockerfiles:
    1. [Dockerfile](Dockerfile)
    2. [Dockerfile.goreleaser](Dockerfile.goreleaser)

#### Verify linting and tests
1. Run `mise run lint`. This ensures both that the linting is correct, and that the version of `golangci-lint` supports
   the new Go version. If the version of `golangci-lint` does not support the new version of Go, update `golangci-lint`
   in `mise.toml`. If there are linting errors after updating the linter version, solve these either by running
   `mise run lint:fix` or resolving manually
2. Follow guides above to run tests (with `mise run test`) and e2e-tests (with `mise run chainsaw:test-all`), and
   ensure all tests pass
