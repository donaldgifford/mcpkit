#!/usr/bin/env bash
#
# Runs the live half of the workload trial (IMPL-0001 Phase 6, INV-0007).
#
# Starts a disposable SPIRE server and agent in local Docker with a trust
# domain of their own, registers a host and two workloads that the agent
# tells apart by the user a process runs as, builds the tests tagged
# "spire" for the agent's platform, runs them inside the agent's
# container, and removes everything it created.
#
# The tests run inside the container because SPIRE attests a workload
# from the kernel's account of the calling process. Nothing leaves the
# container's network, and no port is published.
#
# Nothing here touches a real SPIRE deployment or a cluster. The trust
# domain's keys are made for the run and deleted with it.
#
# Needs: docker, go.

set -euo pipefail

readonly SERVER_IMAGE="${SPIRE_SERVER_IMAGE:-ghcr.io/spiffe/spire-server:1.17.0}"
readonly AGENT_IMAGE="${SPIRE_AGENT_IMAGE:-ghcr.io/spiffe/spire-agent:1.17.0}"
readonly TRUST_DOMAIN="mcpkit.test"
readonly SOCKET="/run/spire/sockets/agent.sock"
# A short lifetime, so that the trial sees SPIRE replace a workload's
# certificate.
readonly SVID_TTL="${SPIRE_SVID_TTL:-60}"
readonly NAME="mcpkit-spire-trial-$$"
readonly SERVER="${NAME}-server"
readonly AGENT="${NAME}-agent"
readonly NETWORK="${NAME}-net"

for tool in docker go; do
  if ! command -v "${tool}" >/dev/null 2>&1; then
    echo "spire-trial: ${tool} is required" >&2
    exit 2
  fi
done

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
readonly repo_root
work="$(mktemp -d)"
readonly work

cleanup() {
  docker rm -f "${AGENT}" "${SERVER}" >/dev/null 2>&1 || true
  docker network rm "${NETWORK}" >/dev/null 2>&1 || true
  rm -rf "${work}"
}
trap cleanup EXIT

server() {
  docker exec "${SERVER}" /opt/spire/bin/spire-server "$@"
}

agent() {
  docker exec "$@"
}

# wait_for runs a command until it succeeds, for about a minute.
wait_for() {
  local what="$1"
  shift
  for _ in $(seq 1 30); do
    if "$@" >/dev/null 2>&1; then
      return 0
    fi
    sleep 2
  done
  echo "spire-trial: ${what} did not become ready" >&2
  docker logs --tail 20 "${SERVER}" >&2 || true
  docker logs --tail 20 "${AGENT}" >&2 || true
  exit 1
}

mkdir -p "${work}/conf" "${work}/trial"
cat >"${work}/conf/server.conf" <<EOF
server {
  bind_address          = "0.0.0.0"
  bind_port             = "8081"
  trust_domain          = "${TRUST_DOMAIN}"
  data_dir              = "/run/spire/data"
  log_level             = "INFO"
  ca_ttl                = "2h"
  default_x509_svid_ttl = "10m"
}

plugins {
  DataStore "sql" {
    plugin_data {
      database_type     = "sqlite3"
      connection_string = "/run/spire/data/datastore.sqlite3"
    }
  }
  NodeAttestor "join_token" {
    plugin_data {}
  }
  KeyManager "memory" {
    plugin_data {}
  }
}
EOF

echo "spire-trial: starting ${SERVER_IMAGE}"
docker network create "${NETWORK}" >/dev/null
# The images have no shell, so configuration is copied in before start.
docker create --name "${SERVER}" --network "${NETWORK}" --tmpfs /run/spire/data:uid=1000,gid=1000 \
  "${SERVER_IMAGE}" -config /conf/server.conf >/dev/null
docker cp "${work}/conf" "${SERVER}:/" >/dev/null
docker start "${SERVER}" >/dev/null
wait_for "the SPIRE server" server healthcheck

token="$(server token generate -spiffeID "spiffe://${TRUST_DOMAIN}/node" | awk '/Token:/ {print $2}')"
readonly token
if [[ -z "${token}" ]]; then
  echo "spire-trial: the server gave no join token" >&2
  exit 1
fi
server bundle show >"${work}/conf/bundle.pem"
cat >"${work}/conf/agent.conf" <<EOF
agent {
  data_dir          = "/run/spire/agent-data"
  log_level         = "INFO"
  server_address    = "${SERVER}"
  server_port       = "8081"
  socket_path       = "${SOCKET}"
  trust_domain      = "${TRUST_DOMAIN}"
  trust_bundle_path = "/conf/bundle.pem"
}

plugins {
  NodeAttestor "join_token" {
    plugin_data {}
  }
  KeyManager "memory" {
    plugin_data {}
  }
  WorkloadAttestor "unix" {
    plugin_data {}
  }
}
EOF

# The tests are built for the container, not for this machine.
arch="$(docker version --format '{{.Server.Arch}}')"
readonly arch
cd "${repo_root}"
CGO_ENABLED=0 GOOS=linux GOARCH="${arch}" go test -c -tags spire -o "${work}/trial/spiffe.test" ./workload/spiffe/
chmod 755 "${work}/trial" "${work}/trial/spiffe.test"

echo "spire-trial: starting ${AGENT_IMAGE}"
docker create --name "${AGENT}" --network "${NETWORK}" --tmpfs /run/spire/agent-data --tmpfs /run/spire/sockets \
  "${AGENT_IMAGE}" -config /conf/agent.conf -joinToken "${token}" >/dev/null
docker cp "${work}/conf" "${AGENT}:/" >/dev/null
docker cp "${work}/trial" "${AGENT}:/" >/dev/null
docker start "${AGENT}" >/dev/null
wait_for "the SPIRE agent" agent "${AGENT}" /opt/spire/bin/spire-agent healthcheck -socketPath "${SOCKET}"

# register gives the processes of one user in the agent's container an
# identity.
register() {
  local name="$1" uid="$2"
  server entry create -parentID "spiffe://${TRUST_DOMAIN}/node" -spiffeID "spiffe://${TRUST_DOMAIN}/${name}" \
    -selector "unix:uid:${uid}" -x509SVIDTTL "${SVID_TTL}" >/dev/null
}

register host 0
register agent-a 1001
register agent-b 1002
# The agent learns of new entries a few seconds after they are made.
for uid in 0 1001 1002; do
  wait_for "the identity of user ${uid}" agent --user "${uid}:${uid}" "${AGENT}" \
    /opt/spire/bin/spire-agent api fetch x509 -socketPath "${SOCKET}"
done
echo "spire-trial: trust domain ${TRUST_DOMAIN} is ready"

docker exec -e "MCPKIT_SPIRE_SOCKET=unix://${SOCKET}" "${AGENT}" \
  /trial/spiffe.test -test.run '^(TestSpireTrial|TestSpireTrialGrant)$' -test.count=1 -test.v
