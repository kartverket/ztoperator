# --- No token is denied
GET https://127.0.0.1:8443/multiple-values
Host: foo.bar
HTTP 403

# --- role entraid_role matches one of the values
GET https://127.0.0.1:8443/multiple-values
Host: foo.bar
Authorization: Bearer {{entraid_token_client}}
HTTP 200

# --- role [entraid_role, entra_user_role] matches one of the values
GET https://127.0.0.1:8443/multiple-values
Host: foo.bar
Authorization: Bearer {{entraid_token_user}}
HTTP 200

# --- role entraid_other_role matches none of the values
GET https://127.0.0.1:8443/multiple-values
Host: foo.bar
Authorization: Bearer {{entraid_token_other_client}}
HTTP 403

# --- role entraid_role and sub entraid_client both match
GET https://127.0.0.1:8443/different-keys
Host: foo.bar
Authorization: Bearer {{entraid_token_client}}
HTTP 200

# --- sub entraid_user does not match
GET https://127.0.0.1:8443/different-keys
Host: foo.bar
Authorization: Bearer {{entraid_token_user}}
HTTP 403

# --- role entraid_other_role does not match
GET https://127.0.0.1:8443/different-keys
Host: foo.bar
Authorization: Bearer {{entraid_token_other_client}}
HTTP 403

# --- role [entraid_role, entra_user_role] matches both conditions
GET https://127.0.0.1:8443/same-key
Host: foo.bar
Authorization: Bearer {{entraid_token_user}}
HTTP 200

# --- role entraid_role does not match entra_user_role
GET https://127.0.0.1:8443/same-key
Host: foo.bar
Authorization: Bearer {{entraid_token_client}}
HTTP 403

# --- role entraid_other_role matches neither condition
GET https://127.0.0.1:8443/same-key
Host: foo.bar
Authorization: Bearer {{entraid_token_other_client}}
HTTP 403

# --- sub entraid_user matches and entraid_role is in the role array
GET https://127.0.0.1:8443/array-claim
Host: foo.bar
Authorization: Bearer {{entraid_token_user}}
HTTP 200

# --- sub entraid_client does not match
GET https://127.0.0.1:8443/array-claim
Host: foo.bar
Authorization: Bearer {{entraid_token_client}}
HTTP 403
