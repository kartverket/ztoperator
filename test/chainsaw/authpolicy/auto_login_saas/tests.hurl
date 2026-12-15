# --- Ignored paths are open, with or without (invalid) session cookies
GET https://127.0.0.1:8443/public
Host: foo.bar
HTTP 200

# --- Expecting 200
POST https://127.0.0.1:8443/public/123
Host: foo.bar
HTTP 200

# --- Expecting 200
GET https://127.0.0.1:8443/public
Host: foo.bar
[Cookies]
BearerToken: dummy-value
RefreshToken: dummy-value
HTTP 200

# --- Expecting 200
POST https://127.0.0.1:8443/public/123
Host: foo.bar
[Cookies]
BearerToken: dummy-value
RefreshToken: dummy-value
HTTP 200

# --- {**} matches any suffix
GET https://127.0.0.1:8443/static
Host: foo.bar
HTTP 200

# --- Expecting 200
POST https://127.0.0.1:8443/static/123/456
Host: foo.bar
HTTP 200

# --- Unauthenticated request starts the Authorization Code Flow. Envoy sets the two
# --- "flow" cookies (OauthNonce for CSRF/state, CodeVerifier for PKCE) that the
# --- callback handler will later validate. Both must be SameSite=Lax so they
# --- are included on the top-level cross-site GET back from the IdP, and HttpOnly
# --- to prevent JS access.
GET https://127.0.0.1:8443/secure
Host: foo.bar
HTTP 302
[Asserts]
header "Location" contains {{authorize_location}}
cookie "OauthNonce[SameSite]"   == "Lax"
cookie "CodeVerifier[SameSite]" == "Lax"
cookie "OauthNonce[HttpOnly]"   exists
cookie "CodeVerifier[HttpOnly]" exists

# --- Expecting 302
POST https://127.0.0.1:8443/secure
Host: foo.bar
HTTP 302
[Asserts]
header "Location" contains {{authorize_location}}

# --- A bearer token in the Authorization header is passed through without login
POST https://127.0.0.1:8443/secure
Host: foo.bar
Authorization: Bearer {{token}}
HTTP 200

# --- Expecting 401, token from another issuer
POST https://127.0.0.1:8443/secure
Host: foo.bar
Authorization: Bearer {{wrong_token}}
HTTP 401

# --- A request with only a RefreshToken cookie makes Envoy use the refresh_token
# --- grant. On success it sets new session cookies (BearerToken, IdToken, OauthHMAC,
# --- OauthExpires and a rotated RefreshToken), all of which must be SameSite=Lax.
GET https://127.0.0.1:8443/secure
Host: foo.bar
[Cookies]
RefreshToken: {{entraid_refresh_token}}
HTTP 200
[Asserts]
cookie "BearerToken[SameSite]"   == "Lax"
cookie "IdToken[SameSite]"       == "Lax"
cookie "OauthHMAC[SameSite]"     == "Lax"
cookie "OauthExpires[SameSite]"  == "Lax"
cookie "RefreshToken[SameSite]"  == "Lax"

# --- Expecting 200
POST https://127.0.0.1:8443/secure
Host: foo.bar
[Cookies]
RefreshToken: {{entraid_refresh_token}}
HTTP 200

# --- RP-initiated logout redirects to the IdP's end_session_endpoint, without
# --- post_logout_redirect_uri since postLogoutRedirectUri is not set
POST https://127.0.0.1:8443/logout
Host: foo.bar
[Cookies]
RefreshToken: {{entraid_refresh_token}}
HTTP 302
[Asserts]
header "Location" contains {{endsession_location}}
header "Location" not contains "post_logout_redirect_uri="

# --- Expecting 403, cross-site logout (logout CSRF) must not clear cookies or redirect to the IdP
GET https://127.0.0.1:8443/logout
Host: foo.bar
Sec-Fetch-Site: cross-site
[Cookies]
RefreshToken: {{entraid_refresh_token}}
HTTP 403
[Asserts]
header "Set-Cookie" not exists
header "Location" not exists

# --- Expecting 403, foreign Origin without fetch metadata
GET https://127.0.0.1:8443/logout
Host: foo.bar
Origin: https://evil.example.com
HTTP 403
[Asserts]
header "Set-Cookie" not exists
header "Location" not exists

# --- Expecting 302, same-origin logout is still allowed
GET https://127.0.0.1:8443/logout
Host: foo.bar
Sec-Fetch-Site: same-origin
[Cookies]
RefreshToken: {{entraid_refresh_token}}
HTTP 302
[Asserts]
header "Location" contains {{endsession_location}}
