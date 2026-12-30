#!/usr/bin/env bash
#
# Checks the package dependency rules from ADR-0001:
#
#   - The root package has no OAuth, JOSE, HCL or CLI dependency, so a host
#     that only mounts the runtime does not link them.
#   - No runtime package depends on the CLI or the generator.

set -euo pipefail

readonly MODULE="github.com/donaldgifford/mcpkit"

# The runtime packages that exist so far. Add telemetry when it is created.
readonly RUNTIME_PACKAGES=(. ./identity/... ./oauth/... ./mcptest/...)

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
  grep -E "go-jose|hashicorp/hcl|^${MODULE}/(oauth|cmd|internal/gen)(/|$)" <<<"${root_deps}" || true
)"

runtime_deps="$(go list -deps "${RUNTIME_PACKAGES[@]}")"
report "runtime packages must not depend on:" "$(
  grep -E "^${MODULE}/(cmd|internal/gen)(/|$)" <<<"${runtime_deps}" || true
)"

if [[ "${status}" -eq 0 ]]; then
  echo "dependency rules hold"
fi

exit "${status}"
