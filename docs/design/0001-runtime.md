---
id: DESIGN-0001
title: "Embedded runtime and application boundaries"
status: Implemented
author: Donald Gifford
created: 2026-12-30
---

<!-- markdownlint-disable-file MD025 MD041 -->

# DESIGN-0001: Embedded runtime and application boundaries

<!--toc:start-->
<!-- markdownlint-capture -->
<!-- markdownlint-disable MD013 -->
- [Overview](#overview)
- [Goals and Non-Goals](#goals-and-non-goals)
  - [Goals](#goals)
  - [Non-Goals](#non-goals)
- [Background](#background)
- [Detailed Design](#detailed-design)
  - [Request path](#request-path)
  - [Failure contract](#failure-contract)
- [API / Interface Changes](#api--interface-changes)
  - [Proposed Go API](#proposed-go-api)
  - [As built in Phase 1](#as-built-in-phase-1)
  - [As built in Phase 2](#as-built-in-phase-2)
- [Data Model](#data-model)
- [Testing Strategy](#testing-strategy)
- [Migration / Rollout Plan](#migration--rollout-plan)
  - [Docz parity](#docz-parity)
- [Open Questions](#open-questions)
- [References](#references)
<!-- markdownlint-restore -->
<!--toc:end-->

<!--docz:overview:start-->
## Overview

The application creates an immutable registry at startup. Each request carries its own verified principal. The SDK handles protocol framing, JSON Schema and transport. MCPKit adds the same access checks, limits and instrumentation to generated tools, handwritten tools and resource reads.

```mermaid
flowchart TD
    A[Host HTTP router] --> B{Public metadata?}
    B -->|Yes| C[Discovery documents]
    B -->|No| D[Verify token and origin]
    D --> E[Principal budget]
    E --> F[SDK handler]
    F --> G[Registry and policy]
    G --> H[Typed adapter]
    H --> I[Scoped service]
    G --> J[Audit sink]
    I --> J
```

<!--docz:overview:end-->

## Goals and Non-Goals

<!--docz:goals:start-->
### Goals

- Apply the same access checks, limits and instrumentation to generated tools, handwritten tools and resource reads.
- Build an immutable registry at startup and carry a verified principal on each request.
- Leave protocol framing, JSON Schema and transport to the SDK, and keep SDK types at the adapter boundary.
- Mount on the host's existing router rather than running another server.

<!--docz:goals:end-->

<!--docz:non-goals:start-->
### Non-Goals

- No write effect is enabled in the first release.
- No dynamic catalogs until filtered pagination and cache behavior are tested.
- No stdio transport in the first release.

Deferred transport: Add stdio only for an identified local consumer. Define the local trust boundary separately and keep diagnostics on stderr. The HTTP bearer policy must never silently become anonymous access when transport changes.

<!--docz:non-goals:end-->

<!--docz:background:start-->
## Background

Docz's existing MCP server is the first compatibility target. [RFC-0001](../rfc/0001-mcpkit.md) gives the motivation and [ADR-0001](../adr/0001-repository-and-sdk.md) fixes the package boundaries this design works within.

<!--docz:background:end-->

<!--docz:detailed-design:start-->
## Detailed Design

### Request path

1. Check the configured external URL, allowed origins, request size and trusted proxy boundary. Keep public metadata reachable without authentication. Use a coarse pre-authentication limit and a separate post-authentication budget.
2. Verify the access token or invoke a host-supplied verifier. Bind the verified principal to the request context. Never use caller-supplied subject headers. Reuse the host's existing per-principal budget with REST when requested.
3. Use stateless Streamable HTTP. Start with Docz's single protocol revision. Let the SDK validate protocol headers and body agreement. Route by the decoded registered method and name. Preserve HTTP context through SDK dispatch.
4. Filter discovery by the principal's available operations. For a finite person/service split, build separate immutable SDK servers selected per request. For more complex policies, test filtered pagination and cache behavior before introducing dynamic catalogs. Avoid mutating a global SDK server.
5. Authorize each invocation independently. Resolve tenant and repository visibility inside the host service. Pass context cancellation through to storage. Validate the output schema, enforce response limits and emit a terminal audit event even on failure.

### Failure contract

| Case | Expected result |
| --- | --- |
| Route disabled | Host 404 |
| Missing or invalid credential | Challenge before parsing the MCP payload |
| Unsupported authenticated GET or DELETE in Docz profile | 405, no MCP session |
| Exhausted budget | 429 with retry guidance |
| Unknown tool or malformed arguments | SDK protocol error, zero backend calls |
| Hidden object | Same application result as missing object |
| Domain failure | Safe tool error with correlation ID |
| Policy unavailable | Deny and record outage, no service invocation |

Handle scope failures at the HTTP authorization boundary as described in [DESIGN-0002](0002-oauth-oidc.md). Keep protocol errors distinct from application errors.

<!--docz:detailed-design:end-->

<!--docz:api-changes:start-->
## API / Interface Changes

### Proposed Go API

This matches what `examples/readers` compiles against after IMPL-0001 Phase 1. It stays provisional until a second consumer uses it.

```go
type Tool struct {
    Name, Description, Permission string
    Effect Effect
}

type ToolHandler[I, O any] func(context.Context, I) (O, error)

func NewRegistry(opts *RegistryOptions) (*Registry, error)
func AddTool[I, O any](r *Registry, t *Tool, fn ToolHandler[I, O]) error
func (r *Registry) AddResourceTemplate(t *ResourceTemplate, fn ResourceHandler) error
func NewHTTP(r *Registry, cfg *HTTPConfig) (*Endpoints, error)
```


Use a free function for generic registration. Keep SDK types at the adapter boundary. Endpoints provides the protected MCP handler and public metadata handlers separately. Mount them on the host mux. A constructor must reject missing verification, ambiguous audiences, duplicate names, unknown permissions, nil handlers and unsupported effects. The zero value of Effect is invalid. Freeze before serving and reject late registration. No write effect is enabled in the first release.

### As built in Phase 1

The first implementation differs from the failure contract in three places. Each is the SDK's behavior at the pinned version, recorded in [INV-0001](../investigation/0001-phase-0-baseline-toolchain-sdk-and-reference-revisions.md), and each still makes zero backend calls.

- Malformed arguments for a known tool come back as a tool error result, not a protocol error. An unknown tool is a protocol error. Policy runs before the SDK validates arguments, so a caller with no grant sees a denial and learns nothing about the input schema.
- A resource read has no tool-error channel. A denied, hidden, missing or failed read all return the SDK's resource-not-found error. Only the audit event tells them apart.
- Only protocol revision 2026-07-28 is served. A request that names no revision is refused with 400.

`HTTPConfig.AllowedHosts` is required. The host check covers the MCP endpoint and the metadata handlers, so two resources can share a listener. A request with an `Origin` header is refused unless the origin is listed.

The verified principal can be bound to a request only by code inside this module. A host supplies an `identity.Authorizer` and reads the principal with `identity.FromContext`.

### As built in Phase 2

- Budgets are injected. `HTTPConfig.PreAuthLimiter` runs before the credential check and `HTTPConfig.PrincipalLimiter` after it, with the verified principal in the request context. A refused request is answered 429, with `Retry-After` when the limiter gives a wait, and reaches neither the SDK nor a handler. MCPKit ships no limiter of its own.
- A handler reports failure with `NotFound`, `Invalid` or `Unavailable`. Anything else is an opaque failure with the audit event ID.
- An operation limited to caller kinds is registered on a separate SDK server per kind, so no listing is filtered per request. Listings are then private and immediately stale. A catalog with no such operation carries `RegistryOptions.CatalogTTL` and may be cached by anyone. Resource contents are always private and immediately stale.
- One `Observer` hook receives each stage of a request. `telemetry/prom` and `telemetry/oteltrace` implement it. The root package links neither library.
- A tool has a title, read-only and idempotent hints set from its effect, and an optional closed-world hint. An output may supply its own text block with `ResultTexter`.
- `resource.Config.Verifier` puts a host's own token verification behind the challenge, the metadata and the scope gate.

Response size limits are not built.

<!--docz:api-changes:end-->

<!--docz:data-model:start-->
## Data Model

The runtime has no persistent state. The registry is built in memory at startup and frozen before serving. Tenant and repository data stay in the host service.

<!--docz:data-model:end-->

<!--docz:testing:start-->
## Testing Strategy

The failure contract above is the test surface for this design: each row needs a test that also asserts the backend call count. [DESIGN-0005](0005-verification.md) defines the fixtures, the access matrix and the concurrency runs.

<!--docz:testing:end-->

<!--docz:rollout:start-->
## Migration / Rollout Plan

### Docz parity

Preserve list_repos, list_docs, get_doc, search_docs, get_impl_progress and get_page. Compare text and structured output against the existing DTOs. Exercise docz:// resource reads for each built-in type and the generic template. Preserve search-unavailable behavior. The existing one-hour discovery hint is appropriate only for a fixed catalog. Use zero freshness for caller-dependent listings and document reads until cache isolation is proven.

Retain the host switch MCP_ENABLED. Compare route behavior with it off, with the old handler and with the new handler. Use a startup choice between implementations and a single route. Roll back by selecting the old handler while retaining the same issuer, audience, keys and state.

`examples/doczshape` does this against a reconstruction of Docz written from its source. [INV-0003](../investigation/0003-docz-shaped-fixture-sdk-direct-and-mcpkit-handlers-compared.md) lists what matched, the intended differences and what was not compared. A comparison with a running Docz is still to do.

<!--docz:rollout:end-->

<!--docz:open-questions:start-->
## Open Questions

- The Go API above is a sketch. Which public types survive compiling the first example against the selected SDK?
- Does any consumer need a policy more complex than a finite person/service split, and so a dynamic catalog?

<!--docz:open-questions:end-->

<!--docz:references:start-->
## References

- [DESIGN-0002](0002-oauth-oidc.md): token verification and scope failures at the HTTP boundary
- [DESIGN-0003](0003-policy-and-workloads.md): principal and authorizer contracts
- [DESIGN-0005](0005-verification.md): fixtures, instrumentation and rollout
- [ADR-0001](../adr/0001-repository-and-sdk.md): package boundaries

<!--docz:references:end-->
