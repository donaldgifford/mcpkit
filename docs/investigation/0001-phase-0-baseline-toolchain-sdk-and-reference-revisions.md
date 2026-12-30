---
id: INV-0001
title: "Phase 0 baseline: toolchain, SDK and reference revisions"
status: Concluded
author: Donald Gifford
created: 2026-12-30
---

<!-- markdownlint-disable-file MD025 MD041 -->

# INV-0001: Phase 0 baseline: toolchain, SDK and reference revisions

<!--toc:start-->
<!-- markdownlint-capture -->
<!-- markdownlint-disable MD013 -->
- [Question](#question)
- [Hypothesis](#hypothesis)
- [Context](#context)
- [Approach](#approach)
- [Environment](#environment)
- [Findings](#findings)
  - [Go version](#go-version)
  - [SDK release](#sdk-release)
  - [Protocol revision](#protocol-revision)
  - [Reference revisions](#reference-revisions)
  - [SDK-only baseline](#sdk-only-baseline)
  - [Repository and CI](#repository-and-ci)
- [Conclusion](#conclusion)
- [Recommendation](#recommendation)
- [References](#references)
<!-- markdownlint-restore -->
<!--toc:end-->

<!--docz:question:start-->
## Question

Which Go version, MCP Go SDK release and protocol revision does MCPKit start from, and which commits of the reference repositories does it compare against?

<!--docz:question:end-->

<!--docz:hypothesis:start-->
## Hypothesis

The review baseline in [ADR-0001](../adr/0001-repository-and-sdk.md), Go SDK v1.9.1 with protocol 2026-07-28, still holds, and a 1.26 Go baseline satisfies every first consumer.

<!--docz:hypothesis:end-->

<!--docz:context:start-->
## Context

[IMPL-0001](../impl/0001-delivery.md) Phase 0 asks for a chosen Go version, exact source revisions and the stable SDK release notes before any runtime code is written.

**Triggered by:** IMPL-0001 Phase 0

<!--docz:context:end-->

<!--docz:approach:start-->
## Approach

1. Read each consumer's `go.mod` at its default-branch head for the `go` directive and any SDK requirement.
2. List the SDK's releases, read the v1.9.0 and v1.9.1 notes, and read its `go.mod`.
3. Follow the specification's `latest` link to see which revision it resolves to.
4. Record the head commit of each reference repository on the day of the check.

<!--docz:approach:end-->

<!--docz:environment:start-->
## Environment

Checked on 2026-12-30.

| Component | Version / Value |
| --------- | --------------- |
| Go directive in `go.mod` | 1.26.0 |
| Go toolchain (`go.mod` toolchain line, `mise.toml`, CI) | 1.26.12 |
| MCP Go SDK | v1.9.1, commit `028bb33f610e482a2effb03dc6e7cc5584638fc1` |
| MCP protocol revision | 2026-07-28 |
| golangci-lint | 2.12.2 |

<!--docz:environment:end-->

<!--docz:findings:start-->
## Findings

### Go version

| Repository | `go` directive | SDK requirement |
| ---------- | -------------- | --------------- |
| Docz | 1.26.12 | go-sdk v1.8.0 |
| Repo Guardian | 1.26.11 | none |
| Boop | 1.27.5 | none |
| Lore | 1.26.12 | none |
| mcp-go-gen | 1.26.1 | not checked |
| MCP Go SDK v1.9.1 | 1.26.0 | n/a |

The SDK sets the floor at 1.26.0. Repo Guardian is the lowest consumer at 1.26.11, so any directive above that would force it to upgrade. MCPKit declares `go 1.26.0` and develops on the 1.26.12 toolchain.

### SDK release

v1.9.1 was published on 2026-12-07 and is the newest stable release. The releases before it are v1.9.0 (2026-11-30) and v1.8.0 (2026-09-14).

- v1.9.1 fixes a v1.9.0 regression: integer tool arguments written as `3.0` or `1e2` failed to unmarshal into Go integer fields.
- v1.9.0 adds no protocol revision. Its notes state that 2026-07-28 remains the newest version the SDK negotiates.
- v1.9.0 changes handler errors that carry no code to JSON-RPC `-32603`, decodes numbers in structured content as `json.Number`, and returns `-32602` for a missing required prompt argument. Each has an `MCPGODEBUG` flag that reverts it until v1.11.0.
- v1.9.0 stops HTTP clients following cross-origin or method-changing redirects, which covers the streamable client transport and OAuth requests.

Docz is on v1.8.0, so its captured behavior predates the v1.9.0 changes above. Compare the Docz fixture against the SDK upgrade separately from the runtime migration, as [DESIGN-0005](../design/0005-verification.md) requires.

### Protocol revision

`https://modelcontextprotocol.io/specification/latest` redirects to `/specification/2026-07-28`. That matches the SDK.

### Reference revisions

| Repository | Commit | Commit date |
| ---------- | ------ | ----------- |
| donaldgifford/docz | `cb2642d8c97f3683d7ecba569021e4e1eec15a5b` | 2026-12-29 |
| donaldgifford/repo-guardian | `3324562040cc9e6628e4755fe6396910de7745f2` | 2026-12-05 |
| donaldgifford/boop | `0bee40ea778b052554d0a2c532ad307e4779451b` | 2026-12-30 |
| donaldgifford/lore | `217d5f2fde8f0abf6eaf50ab84777cda9bcf8164` | 2026-12-20 |
| donaldgifford/mcp-go-gen | `cef525ee6d9b3a59eabe18331b150e1fb14e5b75` | 2026-04-26 |

### SDK-only baseline

`internal/sdkbaseline` runs a stateless Streamable HTTP server with one typed tool and a disposable SDK client, with no MCPKit code in the path. Observed with v1.9.1:

| Case | Result | Handler calls |
| ---- | ------ | ------------- |
| Valid `echo` call | Structured content `{"echo": "hello"}` | 1 |
| Missing required argument | Tool result with `isError` set, no JSON-RPC error | 0 |
| Wrong argument type | Tool result with `isError` set, no JSON-RPC error | 0 |
| Unknown tool name | JSON-RPC error `-32602`, HTTP 400 | 0 |

This differs from the failure contract in [DESIGN-0001](../design/0001-runtime.md), which expects malformed arguments to be an SDK protocol error. The SDK rejects them before the handler runs, so the zero-backend-call requirement holds, but the client sees a tool error. Only an unknown tool name is a protocol error.

### Repository and CI

The module, CI and release workflows already exist. CI runs `go vet`, golangci-lint, `go test -race`, govulncheck, a build and `docz validate`. Nothing in CI needs credentials except the optional coverage upload.

<!--docz:findings:end-->

<!--docz:conclusion:start-->
## Conclusion

The review baseline holds without change: Go SDK v1.9.1 and protocol 2026-07-28. `go 1.26.0` satisfies every consumer checked.

**Answer:** Yes

<!--docz:conclusion:end-->

<!--docz:recommendation:start-->
## Recommendation

Pin `github.com/modelcontextprotocol/go-sdk v1.9.1`. Use the commits above as the reference revisions for Phase 0 fixtures, and record a new revision whenever a fixture is refreshed.

<!--docz:recommendation:end-->

<!--docz:references:start-->
## References

- [IMPL-0001](../impl/0001-delivery.md) and [ADR-0001](../adr/0001-repository-and-sdk.md)
- [MCP Go SDK releases](https://github.com/modelcontextprotocol/go-sdk/releases)
- [MCP specification 2026-07-28](https://modelcontextprotocol.io/specification/2026-07-28)

<!--docz:references:end-->
