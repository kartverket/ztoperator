# --- Expecting 302 to authorize with resource indicators (acceptedResources) and loginParams as query parameters
GET https://127.0.0.1:8443/
Host: foo.bar
HTTP 302
[Asserts]
header "Location" matches /^https?:\/\/mock-oauth2\.auth:8080\/entraid\/authorize\?/
header "Location" matches /(?:[?&])client_id=entraid_server(?:&|$)/
header "Location" matches /(?:[?&])resource=https%3A%2F%2Fexample.com%2Fapi-1(?:&|$)/
header "Location" matches /(?:[?&])resource=https%3A%2F%2Fexample.com%2Fapi-2(?:&|$)/
header "Location" matches /(?:[?&])acr_values=entraid(?:&|$)/
header "Location" matches /(?:[?&])authorization_details=%5B%0A(?:\+|%20)*%7B%0A(?:\+|%20)*%22type%22%3A(?:\+|%20)*%22ansattporten%3Aaltinn%3Aservice%22%2C%0A(?:\+|%20)*%22resource%22%3A(?:\+|%20)*%22urn%3Aaltinn%3Aresource%3A2480%3A40%22%0A(?:\+|%20)*%7D%2C%0A(?:\+|%20)*%7B%0A(?:\+|%20)*%22type%22%3A(?:\+|%20)*%22ansattporten%3Aaltinn%3Aservice%22%2C%0A(?:\+|%20)*%22resource%22%3A(?:\+|%20)*%22urn%3Aaltinn%3Aresource%3A5900%3A1%22%2C%0A(?:\+|%20)*%22allow_multiple_organizations%22%3A(?:\+|%20)*true%0A(?:\+|%20)*%7D%0A(?:\+|%20)*%5D%0A(?:&|$)/

# --- Expecting 302 to the end_session_endpoint with postLogoutRedirectUri as query parameter
POST https://127.0.0.1:8443/logout
Host: foo.bar
HTTP 302
[Asserts]
header "Location" contains "post_logout_redirect_uri=https%3A%2F%2Fsome-random-uri.com"
