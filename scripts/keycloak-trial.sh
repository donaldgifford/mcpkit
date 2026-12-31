#!/usr/bin/env bash
#
# Runs the live half of the Keycloak trial (IMPL-0001 Phase 2, INV-0004).
#
# Starts a disposable Keycloak on loopback with a throwaway certificate and
# admin password, creates a realm with two resources, a service client, an
# interactive client and a user, runs the tests tagged "keycloak" against
# it, and removes everything it created.
#
# Nothing here touches a real identity provider. Every secret is generated
# for the run and deleted with it.
#
# Needs: docker, curl, jq, openssl, go.

set -euo pipefail

readonly IMAGE="${KEYCLOAK_IMAGE:-quay.io/keycloak/keycloak:26.7.3}"
readonly PORT="${KEYCLOAK_PORT:-18443}"
readonly BASE="https://localhost:${PORT}"
readonly REALM="mcpkit-lab"
readonly CONTAINER="mcpkit-keycloak-trial-$$"

for tool in docker curl jq openssl go; do
  if ! command -v "${tool}" >/dev/null 2>&1; then
    echo "keycloak-trial: ${tool} is required" >&2
    exit 2
  fi
done

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
readonly repo_root
work="$(mktemp -d)"
readonly work

cleanup() {
  docker rm -f "${CONTAINER}" >/dev/null 2>&1 || true
  rm -rf "${work}"
}
trap cleanup EXIT

mkdir "${work}/tls"
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -days 2 \
  -subj "/CN=mcpkit keycloak trial" -addext "subjectAltName=DNS:localhost,IP:127.0.0.1" \
  -keyout "${work}/tls/key.pem" -out "${work}/tls/cert.pem" 2>/dev/null
# The container runs as another user and must read the certificate and
# key. The secrets below stay readable by this user only.
chmod 755 "${work}" "${work}/tls"
chmod 644 "${work}/tls/key.pem"

umask 077
openssl rand -hex 16 >"${work}/admin.pass"
openssl rand -hex 16 >"${work}/svc.secret"
openssl rand -hex 12 >"${work}/user.pass"

echo "keycloak-trial: starting ${IMAGE} on ${BASE}"
docker run -d --rm --name "${CONTAINER}" -p "127.0.0.1:${PORT}:8443" \
  -e KC_BOOTSTRAP_ADMIN_USERNAME=admin \
  -e KC_BOOTSTRAP_ADMIN_PASSWORD="$(cat "${work}/admin.pass")" \
  -v "${work}/tls:/tls:ro" "${IMAGE}" start-dev \
  --https-certificate-file=/tls/cert.pem --https-certificate-key-file=/tls/key.pem \
  --hostname="${BASE}" --http-enabled=false >/dev/null

request() {
  curl --silent --show-error --cacert "${work}/tls/cert.pem" "$@"
}

ready=""
for _ in $(seq 1 60); do
  if [[ "$(request -o /dev/null -w '%{http_code}' "${BASE}/realms/master" 2>/dev/null || true)" == "200" ]]; then
    ready="yes"
    break
  fi
  sleep 3
done
if [[ -z "${ready}" ]]; then
  echo "keycloak-trial: Keycloak did not become ready" >&2
  docker logs --tail 30 "${CONTAINER}" >&2 || true
  exit 1
fi

admin_token="$(request "${BASE}/realms/master/protocol/openid-connect/token" \
  -d grant_type=password -d client_id=admin-cli -d username=admin \
  --data-urlencode "password=$(cat "${work}/admin.pass")" | jq -r .access_token)"
readonly admin_token

# create POSTs a JSON document to the admin API and fails unless it is
# created.
create() {
  local path="$1" body="$2" status
  status="$(request -X POST -H "Authorization: Bearer ${admin_token}" -H 'Content-Type: application/json' \
    -o /dev/null -w '%{http_code}' "${BASE}/admin/realms${path}" -d "${body}")"
  if [[ "${status}" != "201" ]]; then
    echo "keycloak-trial: POST /admin/realms${path} answered ${status}" >&2
    exit 1
  fi
}

# resource_scope creates a client scope that adds one resource as audience.
resource_scope() {
  local name="$1" audience="$2"
  create "/${REALM}/client-scopes" "$(jq -n --arg name "${name}" --arg audience "${audience}" '{
    name: $name, protocol: "openid-connect", attributes: {"include.in.token.scope": "true"},
    protocolMappers: [{
      name: "audience", protocol: "openid-connect", protocolMapper: "oidc-audience-mapper",
      config: {"included.custom.audience": $audience, "access.token.claim": "true", "id.token.claim": "false"}
    }]
  }')"
}

create "" "$(jq -n --arg realm "${REALM}" '{realm: $realm, enabled: true, accessTokenLifespan: 300}')"
resource_scope "docs:read" "https://docs.example.test/mcp"
resource_scope "compliance:read" "https://guardian.example.test/mcp"
create "/${REALM}/clients" "$(jq -n --arg secret "$(cat "${work}/svc.secret")" '{
  clientId: "docs-reader", publicClient: false, serviceAccountsEnabled: true, standardFlowEnabled: false,
  directAccessGrantsEnabled: false, secret: $secret,
  defaultClientScopes: [], optionalClientScopes: ["docs:read", "compliance:read"]
}')"
create "/${REALM}/clients" '{
  "clientId": "agent-app", "publicClient": true, "standardFlowEnabled": true, "directAccessGrantsEnabled": false,
  "redirectUris": ["http://127.0.0.1:8976/callback"], "attributes": {"pkce.code.challenge.method": "S256"},
  "defaultClientScopes": ["basic", "profile"], "optionalClientScopes": ["docs:read", "compliance:read"]
}'
create "/${REALM}/users" "$(jq -n --arg password "$(cat "${work}/user.pass")" '{
  username: "alice", enabled: true, email: "alice@example.test", emailVerified: true,
  firstName: "Alice", lastName: "Example",
  credentials: [{type: "password", value: $password, temporary: false}]
}')"
echo "keycloak-trial: realm ${REALM} is ready"

cd "${repo_root}"
MCPKIT_KEYCLOAK_URL="${BASE}" MCPKIT_KEYCLOAK_DIR="${work}" \
  go test -tags keycloak -count=1 -run 'TestKeycloakTrial' -v ./oauth/resource/
