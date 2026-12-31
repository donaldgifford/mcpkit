#!/usr/bin/env bash
#
# Checks the package dependency rules from ADR-0001:
#
#   - The root package has no OAuth, JOSE, HCL, CLI or telemetry vendor
#     dependency, so a host that only mounts the runtime does not link them.
#   - Only the telemetry packages depend on a telemetry vendor.
#   - No runtime package depends on the CLI, the generator or the HCL
#     parser the generator reads binding files with.
#   - No runtime package depends on an example or on a consumer's module.
#   - Only the workload packages depend on a workload identity vendor, and
#     none of them links gRPC: a host that verifies certificates does not
#     need the client of the system that issues them.
#   - Only the packages that verify a caller import the package that binds
#     a principal to a context.

set -euo pipefail

readonly MODULE="github.com/donaldgifford/mcpkit"

# Every package a host can import.
readonly RUNTIME_PACKAGES=(. ./identity/... ./oauth/... ./mcptest/... ./telemetry/... ./workload/...)

# The services this module is built for. None may be linked by a host that
# imports the runtime.
readonly CONSUMERS='github.com/donaldgifford/(docz|repo-guardian|boop|lore|spt)(/|$)'

# Vendor telemetry libraries. Only ./telemetry/... may link them.
readonly TELEMETRY_VENDORS='github.com/prometheus/|go\.opentelemetry\.io/'

# Vendor workload identity libraries. Only ./workload/... may link them.
readonly WORKLOAD_VENDORS='github.com/spiffe/'

# The packages that may bind a verified principal to a context: the one
# that defines the principal and the one that verifies tokens.
readonly BINDERS="^${MODULE}/(identity|oauth/resource)$"

status=0

# report prints the offending dependencies under a heading and records the
# failure.
report() {
  local heading="$1" offenders="$2"

  if [[ -n "${offenders}" ]]; then
    echo "${heading}" >&2
    echo "  ${offenders//$'\n'/$'\n'  }" >&2
    status=1
  fi
}

root_deps="$(go list -deps .)"
report "the root package must not depend on:" "$(
  grep -E "go-jose|hashicorp/hcl|${TELEMETRY_VENDORS}|^${MODULE}/(oauth|telemetry|cmd|internal/gen)(/|$)" <<<"${root_deps}" || true
)"

plain_deps="$(go list -deps ./identity/... ./oauth/... ./mcptest/...)"
report "only the telemetry packages may depend on:" "$(
  grep -E "${TELEMETRY_VENDORS}" <<<"${plain_deps}" || true
)"

unworkloaded_deps="$(go list -deps . ./identity/... ./oauth/... ./mcptest/... ./telemetry/...)"
report "only the workload packages may depend on:" "$(
  grep -E "${WORKLOAD_VENDORS}" <<<"${unworkloaded_deps}" || true
)"

workload_deps="$(go list -deps ./workload/...)"
report "the workload packages must not depend on:" "$(
  grep -E "^google\.golang\.org/grpc(/|$)|${TELEMETRY_VENDORS}" <<<"${workload_deps}" || true
)"

# Direct imports only: every runtime package depends on the binding
# package through the ones allowed to use it.
binders="$(go list -f '{{.ImportPath}} {{join .Imports " "}}' ./... | grep -E " ${MODULE}/internal/authctx( |$)" | cut -d' ' -f1)"
report "only identity and oauth/resource may import internal/authctx, not:" "$(
  grep -vE "${BINDERS}" <<<"${binders}" || true
)"

runtime_deps="$(go list -deps "${RUNTIME_PACKAGES[@]}")"
report "runtime packages must not depend on:" "$(
  grep -E "hashicorp/hcl|^${MODULE}/(cmd|internal/gen|examples)(/|$)|^${CONSUMERS}" <<<"${runtime_deps}" || true
)"

if [[ "${status}" -eq 0 ]]; then
  echo "dependency rules hold"
fi

exit "${status}"
