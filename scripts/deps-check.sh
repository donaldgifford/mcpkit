#!/usr/bin/env bash
#
# Checks the package dependency rules from ADR-0001:
#
#   - The root package has no OAuth, JOSE, HCL, CLI or telemetry vendor
#     dependency, so a host that only mounts the runtime does not link them.
#   - Only the telemetry packages depend on a telemetry vendor.
#   - No runtime package depends on the CLI, the generator or the HCL
#     parser the generator reads binding files with.

set -euo pipefail

readonly MODULE="github.com/donaldgifford/mcpkit"

# Every package a host can import.
readonly RUNTIME_PACKAGES=(. ./identity/... ./oauth/... ./mcptest/... ./telemetry/...)

# Vendor telemetry libraries. Only ./telemetry/... may link them.
readonly TELEMETRY_VENDORS='github.com/prometheus/|go\.opentelemetry\.io/'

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

runtime_deps="$(go list -deps "${RUNTIME_PACKAGES[@]}")"
report "runtime packages must not depend on:" "$(
  grep -E "hashicorp/hcl|^${MODULE}/(cmd|internal/gen)(/|$)" <<<"${runtime_deps}" || true
)"

if [[ "${status}" -eq 0 ]]; then
  echo "dependency rules hold"
fi

exit "${status}"
