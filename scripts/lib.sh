# shellcheck shell=bash
# Helpers sourced by the mise file tasks in mise-tasks/. Expects KUBECONTEXT to be set (see [env] in mise.toml).

# kubectl against the local cluster, never the current context of the kubeconfig
k() {
  kubectl --context "$KUBECONTEXT" "$@"
}

fail() {
  echo "❌  $*" >&2
  exit 1
}

# Fails with a hint to run `mise run setup` unless the given resource exists, e.g. `require crd/foo.example.com`.
require() {
  k get "$@" >/dev/null 2>&1 || fail "$* not found in $KUBECONTEXT. Run \`mise run setup\` first."
}

require_cluster() {
  k get --raw /readyz >/dev/null 2>&1 || fail "Cluster $KUBECONTEXT is not reachable. Run \`mise run setup\` first."
}

# Downloads a URL to stdout, failing on HTTP errors.
download() {
  curl -fsSL --retry 3 "$1"
}

# Applies manifests from stdin. They are passed in a variable by the caller, so a failure to render or download them
# fails the task instead of applying nothing.
apply() {
  k apply --server-side --force-conflicts -f -
}

# Applies a kustomization.
apply_kustomization() {
  local manifests
  manifests="$(kubectl kustomize "$1")"
  printf '%s\n' "$manifests" | apply
}

sha256() {
  if command -v sha256sum >/dev/null; then sha256sum; else shasum -a 256; fi | cut -d' ' -f1
}
