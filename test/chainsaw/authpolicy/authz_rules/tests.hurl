# --- No token on a path without rules is denied
GET https://127.0.0.1:8443
Host: foo.bar
HTTP 403

# --- No token on a path without rules is denied
GET https://127.0.0.1:8443/random/path
Host: foo.bar
HTTP 403

# --- No token on a path without rules is denied
POST https://127.0.0.1:8443/random/path
Host: foo.bar
HTTP 403

# --- Any valid token is accepted on a path without rules
GET https://127.0.0.1:8443/random/path
Host: foo.bar
Authorization: Bearer {{entraid_token_client}}
HTTP 200

# --- Any valid token is accepted on a path without rules
POST https://127.0.0.1:8443/random/path
Host: foo.bar
Authorization: Bearer {{entraid_token_user}}
HTTP 200

# --- Token from another issuer is rejected
GET https://127.0.0.1:8443/random/path
Host: foo.bar
Authorization: Bearer {{idporten_token}}
HTTP 401

# --- Token from another issuer is rejected
POST https://127.0.0.1:8443/random/path
Host: foo.bar
Authorization: Bearer {{idporten_token}}
HTTP 401

# --- Ignored for all methods
GET https://127.0.0.1:8443/public
Host: foo.bar
HTTP 200

# --- Ignored for all methods
POST https://127.0.0.1:8443/public/123
Host: foo.bar
HTTP 200

# --- Ignored for all methods, second path in the same rule
GET https://127.0.0.1:8443/anotherPublic
Host: foo.bar
HTTP 200

# --- Ignored for all methods, second path in the same rule
POST https://127.0.0.1:8443/anotherPublic/123
Host: foo.bar
HTTP 200

# --- Ignored path also accepts a token
GET https://127.0.0.1:8443/public
Host: foo.bar
Authorization: Bearer {{entraid_token_client}}
HTTP 200

# --- Ignored for GET only
GET https://127.0.0.1:8443/api-docs
Host: foo.bar
HTTP 200

# --- Ignored for GET only
GET https://127.0.0.1:8443/api-docs/123
Host: foo.bar
HTTP 200

# --- POST is not ignored
POST https://127.0.0.1:8443/api-docs/123
Host: foo.bar
HTTP 403

# --- POST is not ignored, any valid token is accepted
POST https://127.0.0.1:8443/api-docs/123
Host: foo.bar
Authorization: Bearer {{entraid_token_client}}
HTTP 200

# --- GET /api/* requires role entra_user_role
GET https://127.0.0.1:8443/api/random/path
Host: foo.bar
HTTP 403

# --- GET /api/* requires role entra_user_role
GET https://127.0.0.1:8443/api/random/path
Host: foo.bar
Authorization: Bearer {{entraid_token_client}}
HTTP 403

# --- GET /api/* requires role entra_user_role
GET https://127.0.0.1:8443/api/random/path
Host: foo.bar
Authorization: Bearer {{entraid_token_user}}
HTTP 200

# --- GET /api/* from another issuer is rejected
GET https://127.0.0.1:8443/api/random/path
Host: foo.bar
Authorization: Bearer {{idporten_token}}
HTTP 401

# --- POST /api/* has no rule, any valid token is accepted
POST https://127.0.0.1:8443/api/random/path
Host: foo.bar
HTTP 403

# --- POST /api/* has no rule, any valid token is accepted
POST https://127.0.0.1:8443/api/random/path
Host: foo.bar
Authorization: Bearer {{entraid_token_client}}
HTTP 200

# --- POST /api/* has no rule, any valid token is accepted
POST https://127.0.0.1:8443/api/random/path
Host: foo.bar
Authorization: Bearer {{entraid_token_user}}
HTTP 200

# --- POST /api/update* requires role entra_user_role
POST https://127.0.0.1:8443/api/update
Host: foo.bar
Authorization: Bearer {{entraid_token_client}}
HTTP 403

# --- POST /api/update* requires role entra_user_role
POST https://127.0.0.1:8443/api/update
Host: foo.bar
Authorization: Bearer {{entraid_token_user}}
HTTP 200

# --- POST /api/update* requires role entra_user_role
POST https://127.0.0.1:8443/api/update/123
Host: foo.bar
Authorization: Bearer {{entraid_token_client}}
HTTP 403

# --- POST /api/update* from another issuer is rejected
POST https://127.0.0.1:8443/api/update
Host: foo.bar
Authorization: Bearer {{idporten_token}}
HTTP 401

# --- GET /api/update matches GET /api/*
GET https://127.0.0.1:8443/api/update
Host: foo.bar
Authorization: Bearer {{entraid_token_client}}
HTTP 403

# --- GET /api/update matches GET /api/*
GET https://127.0.0.1:8443/api/update/123
Host: foo.bar
Authorization: Bearer {{entraid_token_client}}
HTTP 403

# --- Ignore rule is overridden by authRule on an overlapping path
GET https://127.0.0.1:8443/v2/public
Host: foo.bar
HTTP 403

# --- Ignore rule is overridden by authRule on an overlapping path
GET https://127.0.0.1:8443/v2/public/123
Host: foo.bar
HTTP 403

# --- Ignore rule is overridden by authRule on an overlapping path
GET https://127.0.0.1:8443/v2/public/123
Host: foo.bar
Authorization: Bearer {{entraid_token_client}}
HTTP 403

# --- Ignore rule is overridden by authRule on an overlapping path
GET https://127.0.0.1:8443/v2/public
Host: foo.bar
Authorization: Bearer {{entraid_token_user}}
HTTP 200

# --- GET /v2/* requires role entra_user_role
GET https://127.0.0.1:8443/v2/secure
Host: foo.bar
HTTP 403

# --- GET /v2/* requires role entra_user_role
GET https://127.0.0.1:8443/v2/secure
Host: foo.bar
Authorization: Bearer {{entraid_token_client}}
HTTP 403

# --- GET /v2/* requires role entra_user_role
GET https://127.0.0.1:8443/v2/secure
Host: foo.bar
Authorization: Bearer {{entraid_token_user}}
HTTP 200

# --- GET is not in the templated rule, only GET /v2/* applies
GET https://127.0.0.1:8443/v2/something/secure/123
Host: foo.bar
Authorization: Bearer {{entraid_token_client}}
HTTP 403

# --- POST must satisfy both /v2/{*}/secure/{**} (entraid_role) and /v2/* (entra_user_role)
POST https://127.0.0.1:8443/v2/something/secure/123
Host: foo.bar
Authorization: Bearer {{entraid_token_client}}
HTTP 403

# --- POST must satisfy both /v2/{*}/secure/{**} (entraid_role) and /v2/* (entra_user_role)
POST https://127.0.0.1:8443/v2/something/secure/123
Host: foo.bar
Authorization: Bearer {{entraid_token_user}}
HTTP 200
