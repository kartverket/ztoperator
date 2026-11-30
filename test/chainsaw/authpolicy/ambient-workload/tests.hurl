# --- Expecting 302
GET https://127.0.0.1:8443/something
Host: foo.bar
HTTP 302
[Asserts]
header "Location" contains {{location_header}}

# --- Expecting 401
POST https://127.0.0.1:8443/something
Host: foo.bar
Authorization: Bearer dummy-value
HTTP 401

# --- Expecting 200
POST https://127.0.0.1:8443/something
Host: foo.bar
Authorization: Bearer {{entraid_access_token}}
HTTP 200

# --- ignoreAuthRules /public* GET

# --- Expecting 200 because GET /public* is in ignoreAuthRules
GET https://127.0.0.1:8443/public123
Host: foo.bar
HTTP 200

# --- Expecting 302 because POST /public* is not in ignoreAuthRules
POST https://127.0.0.1:8443/public
Host: foo.bar
HTTP 302
[Asserts]
header "Location" contains {{location_header}}

# --- baselineAuth role=entraid_role

# --- Expecting 403 because entraid_token_other_client doesn't have role entraid_role required by baselineAuth
GET https://127.0.0.1:8443/something
Host: foo.bar
Authorization: Bearer {{entraid_token_other_client}}
HTTP 403

# --- Expecting 200 because entraid_token_user has role entraid_role required by baselineAuth
GET https://127.0.0.1:8443/something
Host: foo.bar
Authorization: Bearer {{entraid_token_user}}
HTTP 200

# --- Expecting 200 because the authRule for /api* only applies to POST
GET https://127.0.0.1:8443/api
Host: foo.bar
Authorization: Bearer {{entraid_access_token}}
HTTP 200

# --- authRules role=entra_user_role for POST /api*

# --- Expecting 403 because entraid_token_other_client doesn't have role entraid_role required by baselineAuth
POST https://127.0.0.1:8443/api
Host: foo.bar
Authorization: Bearer {{entraid_token_other_client}}
HTTP 403

# --- Expecting 403 because entraid_access_token doesn't have role entra_user_role required by the authRule
POST https://127.0.0.1:8443/api/items
Host: foo.bar
Authorization: Bearer {{entraid_access_token}}
HTTP 403

# --- Expecting 200 because entraid_token_user has both roles entraid_role and entra_user_role
POST https://127.0.0.1:8443/api/items
Host: foo.bar
Authorization: Bearer {{entraid_token_user}}
HTTP 200
