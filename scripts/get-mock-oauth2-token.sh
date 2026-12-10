#!/usr/bin/env bash
# Prints a token issued by mock-oauth2 for an authorization code, through the ingress gateway exposed on
# 127.0.0.1:8443 (see `mise run expose-ingress`). The codes and the claims of their tokens are configured in
# config/local/mock-oauth2/config.json.
#
# Usage: get-mock-oauth2-token.sh --issuer <issuer> --code <code> --token_name <access_token|id_token|...>
set -euo pipefail

usage() {
  echo "Usage: $0 --issuer <issuer> --code <code> --token_name <name>" >&2
  exit 1
}

issuer="" code="" token_name=""
while [ $# -gt 0 ]; do
  case "$1" in
    --issuer) issuer="${2:-}" ;;
    --code) code="${2:-}" ;;
    --token_name) token_name="${2:-}" ;;
    *) usage ;;
  esac
  shift 2 || usage
done
[ -n "$issuer" ] && [ -n "$code" ] && [ -n "$token_name" ] || usage

curl -fsS --insecure --connect-to fake.auth:443:127.0.0.1:8443 "https://fake.auth/$issuer/token" \
  --data-urlencode grant_type=authorization_code \
  --data-urlencode "code=$code" \
  --data-urlencode client_id=my-client \
  --data-urlencode client_secret=my-secret |
  jq -er --arg name "$token_name" '.[$name]'
