---
id: ADR-0001
title: "Keep the runtime and generator in one Go module"
status: Proposed
author: Donald Gifford
created: 2026-12-30
---

<!-- markdownlint-disable-file MD025 MD041 -->

# ADR-0001: Keep the runtime and generator in one Go module

<!--toc:start-->
<!-- markdownlint-capture -->
<!-- markdownlint-disable MD013 -->
- [Summary](#summary)
- [Context](#context)
- [Decision](#decision)
  - [Dependency direction](#dependency-direction)
- [Consequences](#consequences)
  - [Positive](#positive)
  - [Negative](#negative)
  - [Neutral](#neutral)
- [Alternatives Considered](#alternatives-considered)
- [Review triggers](#review-triggers)
- [References](#references)
<!-- markdownlint-restore -->
<!--toc:end-->

<!--docz:summary:start-->
## Summary

One repository, one root go.mod, one semantic version and one release tag hold both the runtime and the generator CLI. The runtime uses the official MCP Go SDK directly. mcp-go-gen stays as design history only.

<!--docz:summary:end-->

<!--docz:context:start-->
## Context

Runtime changes and generated registrations must evolve together. The host application already owns the router, identity sources, authorization model and release pipeline. Supporting two SDKs would double the compatibility surface.

<!--docz:context:end-->

<!--docz:decision:start-->
## Decision

Use a single repository, one root go.mod, one semantic version and one release tag. Build cmd/mcpkit from the same commit as the runtime. Use github.com/modelcontextprotocol/go-sdk directly. The starting review baseline is v1.9.1 with protocol 2026-07-28. Verify current stable releases and migration notes before pinning. Treat protocol revisions and module versions independently.

Keep mcp-go-gen as design history. No runtime import, fork synchronization, CLI compatibility promise or dependency on that project's release cycle. Document migration diagnostics for old HCL. Leave the old repository unchanged.

### Dependency direction

| Path | Responsibility | Constraint |
| --- | --- | --- |
| Root mcpkit | Registry, policy dispatch, HTTP construction | No CLI, HCL, storage or vendor IdP imports |
| identity | Verified caller and authorization contracts | Standard library types where practical |
| oauth/resource | Metadata, challenge, token verification | No login UI or issuer database |
| oauth/issuer | Optional authorization server integration | Host-supplied persistence and consent |
| telemetry and mcptest | Optional observers and test clients | No global registration on import |
| workload/spiffe | Optional verification of a TLS peer's X.509-SVID | The only package that links go-spiffe, and it does not link gRPC |
| cmd/mcpkit and internal/gen | CLI, HCL, operation selection, emission | Never imported by the runtime |
| examples | Small compilable consumers | Exercise public APIs only |

Generated Go imports public packages. Host code supplies implementations. Keep application types out of shared packages. Verify with go list -deps that an embedded reader does not compile generator dependencies.

<!--docz:decision:end-->

<!--docz:consequences:start-->
## Consequences

<!--docz:positive:start-->
### Positive

- Runtime changes and generated registrations ship from one commit, so no compatibility matrix between a runtime version and a generator version is needed.
- CI compiles the generated example against the tagged runtime and checks for a clean second generation.
- Patch releases preserve existing bindings.

<!--docz:positive:end-->

<!--docz:negative:start-->
### Negative

- Upgrade the CLI and library together in generated consumers.
- A single module still shares dependency version selection and Go version constraints. Adding go-spiffe for `workload/spiffe` in Phase 6 showed it: every consumer's minimum versions of several `golang.org/x` modules and of protobuf rose, and gRPC entered the module graph, although only a host that imports the Workload API client links it. [INV-0007](../investigation/0007-spiffe-workload-evidence-and-where-tls-terminates.md) lists the changes.
- Breaking the public Go API requires a major version.
- A new input format requires explicit migration instructions.

<!--docz:negative:end-->

<!--docz:neutral:start-->
### Neutral

- Pin the generator as a Go tool where the host supports it.
- Generated headers record generator version, format version and input digest.
- Revisit nested modules only if measured conflicts justify additional release coordination.

<!--docz:neutral:end-->
<!--docz:consequences:end-->

<!--docz:alternatives:start-->
## Alternatives Considered

- Separate repositories allow independent releases but require a compatibility matrix and cross-repo changes for every new binding.
- A generated runtime makes downstream customization easy but requires regenerating security-sensitive code to deliver fixes.
- Multiple SDK backends would preserve older templates but complicate typed registration, metadata and testing.

<!--docz:alternatives:end-->

## Review triggers

Revisit when two consumers require incompatible Go baselines, a second SDK supplies a required missing capability, or dependency measurements show a material cost. Record each reversal in a superseding ADR.

<!--docz:references:start-->
## References

- [RFC-0001](../rfc/0001-mcpkit.md): problem, first demonstration and scope
- [IMPL-0001](../impl/0001-delivery.md): ordered delivery checklist
- [MCP Go SDK](https://github.com/modelcontextprotocol/go-sdk)
- [mcp-go-gen](https://github.com/donaldgifford/mcp-go-gen): prior art, not a dependency

<!--docz:references:end-->
