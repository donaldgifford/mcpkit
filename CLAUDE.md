# CLAUDE.md

Per-repo orientation for `donaldgifford/mcpkit`.

## What this is

`mcpkit` is a Go **library plus CLI** shipped from one module at one version. It
is not a deployed service: there is no container image and no Helm chart.

- The library is an embeddable MCP runtime that a host service mounts on its own
  router, plus reusable OAuth resource protection.
- The CLI (`cmd/mcpkit`) generates typed tool bindings from an OpenAPI contract.
- It builds on the official `github.com/modelcontextprotocol/go-sdk`.

IMPL-0001 Phases 1, 2, 4, 5 and 6 are built. The runtime and resource protection
serve read-only tools and resources with limiters, typed errors and optional
telemetry; `examples/readers` and `examples/doczshape` exercise them. The
generator reads format 1 binding files and writes typed bindings for selected
GET operations; `examples/guardian`, `examples/boop` and `internal/gen/shapes`
exercise it. `examples/lore` is handwritten tools under a host policy, and
[INV-0006](docs/investigation/0006-consumer-compatibility-repo-guardian-boop-lore-spt-and-bros.md)
reports what each consumer still needs. In Phase 3 the owner deferred the issuer
adapter because no consumer needs one
([ADR-0002](docs/adr/0002-oauth-engine-for-the-optional-issuer.md)), so
`oauth/issuer` does not exist. In Phase 6 `workload/spiffe` verifies the
X.509-SVID on a caller's TLS connection and `examples/lore` binds a grant to one
workload, proven with a synthetic authority and a disposable local SPIRE and not
on a cluster; the owner deferred the cluster trial until a consumer needs it
([INV-0007](docs/investigation/0007-spiffe-workload-evidence-and-where-tls-terminates.md)).
Writes are still off
([INV-0008](docs/investigation/0008-broker-and-authzd-integration-after-the-workload-proof.md)).
Start with [MCPKIT-HANDOFF.md](MCPKIT-HANDOFF.md), then
[RFC-0001](docs/rfc/0001-mcpkit.md),
[ADR-0001](docs/adr/0001-repository-and-sdk.md) and
[IMPL-0001](docs/impl/0001-delivery.md). IMPL-0001 is the ordered checklist and
links the five designs.

## Layout

Target layout from ADR-0001. Create packages as IMPL-0001 phases need them; not
all of these exist yet.

```text
*.go              # root package mcpkit: registry, policy dispatch, HTTP construction
identity/         # verified caller and authorization contracts
oauth/resource/   # metadata, challenge, token verification
oauth/issuer/     # optional authorization server integration
telemetry/prom/   # optional Prometheus observer
telemetry/oteltrace/  # optional OpenTelemetry observer
workload/spiffe/  # optional verifier of a TLS peer's X.509-SVID; the only user of go-spiffe
mcptest/          # test clients and fixtures
cmd/mcpkit/       # CLI main package: keep thin
internal/gen/     # binding file, normalization, emission, owned-output checks
internal/gen/diag/     # located findings; no dependencies
internal/gen/openapi/  # the OpenAPI 3.1 subset reader; keeps line and column
internal/gen/shapes/   # synthetic contract with every supported shape, generated and called
internal/authctx/ # the one place a verified principal is bound to a context
internal/sdkbaseline/  # SDK-only tests: rerun after an SDK upgrade
internal/bounded/ # bounded label values shared by the telemetry packages
internal/telemetrytest/  # one request scenario both observers are tested with
examples/         # small compilable consumers of the public API
examples/readers/ # two resources, one issuer: the access-matrix test lives here
examples/doczshape/  # one host mounted with the SDK and with mcpkit, compared
examples/guardian/   # generated bindings for a copy of the Repo Guardian contract, behind a fake
examples/boop/       # the same for Boop, keeping an excerpt of its own oapi-codegen models
examples/lore/       # handwritten tools in a person's and a service agent's catalog, under a host policy that can bind a grant to a workload
docs/             # docz documents: rfc, adr, design, impl, investigation
```

Dependency rules (ADR-0001):

- The runtime packages never import `cmd/mcpkit`, `internal/gen`, `examples/` or
  a consumer's module. Verify with `go list -deps`.
- The root package has no CLI, HCL, storage or vendor IdP imports.
- No global registration on import.
- Only a verifier in this module, today `oauth/resource`, binds a principal with
  `internal/authctx`. Do not export a way to bind one.
- Only `workload/...` links go-spiffe, and it does not link gRPC. A token never
  supplies a workload: `oauth/resource` takes it from the TLS peer or leaves it
  empty.
- `examples/` uses public APIs only.
- Keep application types out of shared packages.

## Workflows

- `just check` runs vet, lint, the dependency rules, test (with `-race`) and
  `git diff --check`. It is the pre-commit gate.
- `just deps-check` runs `scripts/deps-check.sh`, which enforces the dependency
  rules above. Add a new runtime package to its list.
- `go run ./examples/readers/cmd/readers` prints the example's transcript. A
  test compares it with `examples/readers/testdata/transcript.txt`.
- `just keycloak-trial` runs the tests tagged `keycloak` against a disposable
  local Keycloak container and removes it. It needs Docker and is not part of
  `just check`.
- `just spire-trial` builds the tests tagged `spire` for Linux and runs them
  inside a disposable local SPIRE agent's container, then removes it and its
  server. It needs Docker and is not part of `just check`.
- `just build` compiles every package and builds `build/bin/mcpkit`.
- `just generate` rewrites the committed bindings from their contracts.
  `just generate-check` fails when they are out of date or edited, and is part
  of `just check` and CI. Add a new binding file to `binding_files` in the
  `justfile` and to the CI step. Never edit or reformat a `*.gen.go` file: each
  carries a checksum, and `check` reports a changed one as edited by hand.
- `go test ./internal/gen -update` rewrites the golden findings under
  `internal/gen/testdata/negative`. Review the diff before committing it.
- `just docs-validate` runs `docz validate`.
- `just lint-md`, `just lint-yaml` and `just lint-actions` cover the non-Go
  linters.
- `just --list` shows the rest.

## Go version

`go.mod` declares `go 1.26.0` because Docz, Repo Guardian and Lore are on the
1.26 line and must be able to import the module. `mise.toml` and the `toolchain`
directive pin a 1.26 patch release for development and CI. Do not raise the `go`
directive without checking the consumers; ADR-0001 lists incompatible Go
baselines as a review trigger.

## Working constraints

These come from the handoff and the designs.

- Use the official SDK. No custom cryptographic primitives and no shared fleet
  signing keys.
- Keep every application integration local to fixtures until a consumer change
  is requested. Do not edit or depend on `mcp-go-gen`; it is prior art only.
- No production credentials, live writes or implicit deployment steps. Tests use
  ephemeral keys, local TLS and deterministic time.
- Write the access-matrix test before the middleware it exercises. Rejected
  calls must never reach storage.
- Public API sketches in the designs are provisional until an example compiles
  against them.
- Tick an IMPL-0001 checkbox only for a verified result. Distinguish synthetic
  fixture tests from real provider verification.
- If an external integration blocks, record the missing capability and continue
  independent local work.
- End each change with the phase, modified files, tests and results, unresolved
  risks, the next unchecked task and a reproducible command.

## Docs

Documents are managed with `docz` (config in `.docz.yaml`).

- [docs/concepts.md](docs/concepts.md) defines the vocabulary and says which
  ideas are MCP's and which are mcpkit's. It is a plain page, not a docz
  document: update it when a term is added or changes meaning.
- Create with `docz create <type> "<title>"`. Do not hand-number files.
- Keep the `<!--docz:...-->` region markers and the TOC markers intact.
- After editing, run `docz update` and then `docz validate`.
- IMPL phases must stay in the form `### Phase N: Title` with `#### Tasks` and
  `#### Success Criteria`, or docz cannot track progress.

## Releases

Releases happen on merge to `main`, not on manual tags.

- The merged PR's semver label (`major`, `minor`, `patch`, or `dont-release` to
  skip) drives `bump-version`, which creates and pushes the tag.
- The tag is the Go module version consumers pin. goreleaser publishes the
  GitHub Release with the CLI archives, checksums and SBOMs from the same
  commit.
- A breaking change to the public Go API requires a major version, which for a
  Go module at v2 or later also means a new module path. Do not apply the
  `major` label casually.

Do NOT push tags by hand. The release train owns them.

## Conventions

- Conventional Commits; changelogs are git-cliff-generated (`cliff.toml`).
- Lint gates: `golangci-lint` (config in `.golangci.yml`), `yamllint`,
  `markdownlint-cli2`, `actionlint`.
