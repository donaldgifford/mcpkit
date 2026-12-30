# MCPKit agent handoff

## Starting prompt

> Work in the mcpkit repository. Read the local agent instructions, RFC-0001,
> ADR-0001 and IMPL-0001. Inspect the checkout before editing. Start at the
> first unchecked phase whose prerequisites are satisfied. On a fresh checkout,
> implement Phase 0 and the Phase 1 authenticated reader together. Run the tests
> and report the exact evidence. Keep all application integrations local to
> fixtures until a consumer change is requested. Update the implementation
> checklist only for verified results.

## Document map

- [RFC-0001](docs/rfc/0001-mcpkit.md) defines the problem, first demonstration
  and scope.
- [ADR-0001](docs/adr/0001-repository-and-sdk.md) defines repository, module and
  SDK boundaries.
- [IMPL-0001](docs/impl/0001-delivery.md) is the ordered checklist and links all
  five designs.

## First change

1. Inspect git status, Go toolchain and repository conventions. Preserve
   existing work. If the checkout already contains numbered Docz documents,
   reconcile IDs and links before copying these drafts.
2. Verify the
   [official SDK releases](https://github.com/modelcontextprotocol/go-sdk/releases),
   [protocol](https://modelcontextprotocol.io/specification/latest) and
   [authorization requirements](https://modelcontextprotocol.io/specification/2026-07-28/basic/authorization).
   Record exact pins. The review baseline was Go SDK v1.9.1 and MCP 2026-07-28.
   Document any change to that baseline.
3. Review
   [Docz server](https://github.com/donaldgifford/docz/blob/HEAD/internal/mcp/server.go),
   [mounting](https://github.com/donaldgifford/docz/blob/HEAD/cmd/docz-api/mcp.go),
   [verification](https://github.com/donaldgifford/docz/blob/HEAD/internal/oauth/verify.go)
   and
   [HTTP tests](https://github.com/donaldgifford/docz/blob/HEAD/internal/mcp/http_test.go).
   Record the actual reference commit. Treat upstream internal packages as
   examples only.
4. Write the two-audience test before implementing the middleware. Use ephemeral
   keys, local TLS, a scoped in-memory service and deterministic time. Verify a
   valid token can call one reader, fails at the other resource and cannot
   reveal a hidden repository.
5. Add only the public interfaces required by the example. Keep generator
   packages out of the runtime. Do not wait on Keycloak, SPIRE, Kubernetes or
   access to another repo to finish the local test.

## Verification commands

Run once the module exists. Use repository equivalents where present.

```sh
go version
go list -m all
go test ./...
go test -race ./...
go vet ./...
git diff --check
git status --short
```

Run the race detector on a supported runner. Record any unavailable checks. At
Phase 4 add generated fixture compilation and a second generation with a
byte-for-byte comparison. A successful build alone cannot detect a no-op
handler.

## Constraints and reporting

- Work in one repository. Reference
  [mcp-go-gen](https://github.com/donaldgifford/mcp-go-gen) for prior art. Do
  not add it as a dependency or edit it.
- Keep the CLI and runtime on the same release. Use the official SDK. No custom
  cryptographic primitives or shared fleet signing keys.
- Keep public API examples provisional until compiled. No production
  credentials, live writes, or implicit deployment steps.
- If blocked on an external integration, record the precise missing capability
  and continue independent local work.
- End each change with the phase, modified files, tests and results, unresolved
  risks, next unchecked task and a reproducible command. Distinguish synthetic
  tests from real provider verification.

All documents are proposals dated 2026-12-30. No implementation or live
migration is implied.
