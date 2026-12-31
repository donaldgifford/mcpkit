---
id: INV-0003
title: "Docz-shaped fixture: SDK-direct and mcpkit handlers compared"
status: Concluded
author: Donald Gifford
created: 2026-12-30
---

<!-- markdownlint-disable-file MD025 MD041 -->

# INV-0003: Docz-shaped fixture: SDK-direct and mcpkit handlers compared

<!--toc:start-->
<!-- markdownlint-capture -->
<!-- markdownlint-disable MD013 -->
- [Question](#question)
- [Hypothesis](#hypothesis)
- [Context](#context)
- [Approach](#approach)
- [Environment](#environment)
- [Findings](#findings)
  - [Identical](#identical)
  - [Intended differences](#intended-differences)
  - [Found while building](#found-while-building)
  - [Not compared](#not-compared)
- [Conclusion](#conclusion)
- [Recommendation](#recommendation)
- [References](#references)
<!-- markdownlint-restore -->
<!--toc:end-->

<!--docz:question:start-->
## Question

Can mcpkit serve the HTTP and MCP contract that Docz's SDK-direct handler serves, with Docz's existing token verification kept, and which differences would a client see?

<!--docz:question:end-->

<!--docz:hypothesis:start-->
## Hypothesis

The catalog, tool results and resource contents can be made identical. The differences will be in how refusals are reported, because mcpkit follows RFC 6750 and RFC 9728 more closely than Docz does and hides more in error text.

<!--docz:hypothesis:end-->

<!--docz:context:start-->
## Context

[IMPL-0001](../impl/0001-delivery.md) Phase 2 asks for a Docz-shaped fixture, a comparison of old and new HTTP behavior, and the existing issuer kept behind a host verifier adapter. [INV-0002](0002-docz-reference-behavior-protocol-oauth-routes-tools-and.md) recorded the contract from Docz's source.

**Triggered by:** IMPL-0001 Phase 2

<!--docz:context:end-->

<!--docz:approach:start-->
## Approach

1. Add `resource.Config.Verifier`, which puts a host's own token verification behind mcpkit's challenge, metadata and scope gate.
2. Build `examples/doczshape`: one host with `/mcp` served, by a startup choice, by an SDK-direct handler or by mcpkit. The SDK-direct handler is a reconstruction of Docz at `cb2642d` written from its source. Both share the store, the code that builds each tool's output, the token verifier and the request budget.
3. Send 39 identical raw HTTP requests to both. Compare the status, the contract headers, the decoded body and the number of store reads. Sort catalog listings by name and mask the random audit reference. Compare everything else as it is.
4. List every intended difference by case and JSON pointer. Fail on a difference that is not listed and on a listed one that does not occur.
5. Hold the reconstruction to INV-0002 with direct assertions, so two handlers agreeing on a wrong answer still fails.

This compares mcpkit with a reconstruction, not with Docz. Nothing here was sent to a running Docz.

<!--docz:approach:end-->

<!--docz:environment:start-->
## Environment

| Component | Version / Value |
| --------- | --------------- |
| mcpkit | branch `feat/impl-0001-delivery` |
| MCP Go SDK, both handlers | v1.9.1 |
| MCP Go SDK in Docz | v1.8.0 |
| Docz reference | `cb2642d8c97f3683d7ecba569021e4e1eec15a5b`, source reading only |
| Issuer | `mcptest.Issuer`, ephemeral ES256 keys, in process |
| Evidence | Synthetic fixture tests: `go test -race ./examples/doczshape/` |

<!--docz:environment:end-->

<!--docz:findings:start-->
## Findings

### Identical

No difference at all in 21 of the 39 cases. What matched across the comparison:

- `server/discover`: server name, instructions, capabilities, supported versions and the one-hour `ttlMs`.
- `tools/list`: six tools with their descriptions, input and output schemas, annotations and cache hint. See the one additive field below.
- `resources/templates/list` and `resources/list`: seven templates, no concrete resources.
- Every successful tool call: the text block and `structuredContent` of all six tools, for two callers.
- `resources/read`: both contents, in order. See the cache scope below.
- A resource the caller may not read, a missing one and a URI no template matches: the same resource-not-found error.
- Schema-invalid arguments and an unknown tool: the same SDK answers.
- `GET` and `DELETE` on `/mcp`: 405.
- The metadata document at Docz's path, `/.well-known/oauth-protected-resource`.
- The number of store reads, in every case but the scope gate.
- A spent budget: 429 with the same `Retry-After`, no store read, and one budget shared with the host's REST route under either handler.

### Intended differences

| Where | SDK-direct | mcpkit | Why |
| ----- | ---------- | ------ | --- |
| 401 body | JSON `{"error":"authentication required"}` | plain text `Unauthorized` | mcpkit does not use the host's REST envelope. A client acts on the status and the challenge. |
| Challenge `resource_metadata` | `/.well-known/oauth-protected-resource` | `/.well-known/oauth-protected-resource/mcp` | RFC 9728 path for a resource with a path. Docz's path is still served as an alias. |
| Challenge for a refused token | no `error` | `error="invalid_token"` | RFC 6750 section 3.1. |
| Token without `public:read` | served | 403 `insufficient_scope`, no store read | Docz's gate checks no scope. mcpkit requires the scope the challenge advertises. |
| Browser `Origin` not allowlisted | served | 403 | mcpkit checks the origin. The SDK-direct handler does not. |
| `tools/list` entries | `annotations.title` | `annotations.title` and top-level `title` | Additive. Both send the older field. |
| Missing repository, type, document or index | `repo not found`, `type not found`, `document not found`, `index not found` | `not found` | mcpkit gives one answer for every missing thing. Both are tool errors. |
| Search backend off | `search unavailable` | `search unavailable (reference <id>)` | mcpkit adds the audit event ID. |
| Store failure | `internal error` | `the request could not be completed (reference <id>)` | Same. Neither leaks the cause. |
| `resources/read` `cacheScope` | `public` | `private` | Contents depend on the caller. Both are immediately stale. |
| RFC 9728 metadata path | 404 | 200 | Only mcpkit serves it. |
| 429 body | JSON `{"error":"rate limited"}` | plain text | As for 401. |

Each handler answers a hidden repository and another caller's repository exactly as it answers a missing one.

### Found while building

- Docz's bearer gate has no scope check. INV-0002 left the scope path untraced. From `internal/session/authn.go`, a token the verifier accepts is served whatever its scopes.
- An ID token with the right audience is accepted by both handlers. The host verifier does not tell token types apart, and with `Config.Verifier` mcpkit's own ID token rejection does not run. A migration that keeps the verifier keeps this weakness.
- The fixture needed three additions to the runtime: `Tool.Title` and `Tool.ClosedWorld` with read-only and idempotent hints set from the effect, `RegistryOptions.Instructions`, and `ResultTexter` for an output that supplies its own text block.

### Not compared

- A running Docz. The SDK-direct handler is a reconstruction from source.
- SDK v1.8.0 against v1.9.1. Both handlers run v1.9.1, so SDK drift is invisible here.
- Tool logic. Both handlers call the same code for each tool's output, as a migration would, so equal results show the envelope is preserved and say nothing about the logic.
- Docz's nested output shapes, alias resolution of types, `updated_at`, `content_hash` and `confluence_url`. The fixture's shapes are simplified.
- The SDK's DNS rebinding check, which Docz leaves on. The fixture turns it off for its loopback listener. mcpkit's `Host` allowlist is tested in the root package.
- Docz's rate limiter. A fixed-window stand-in replaces it, and its `X-RateLimit-*` headers are not reproduced.
- Request body limits: 4 MiB by SDK default against 1 MiB in mcpkit.
- CORS headers on the metadata document, key discovery through OpenID configuration, cookie sessions and the anonymous mode.
- Issuer and resource on one origin. The fixture's issuer has its own host.

<!--docz:findings:end-->

<!--docz:conclusion:start-->
## Conclusion

The hypothesis holds against the reconstruction. mcpkit serves the same catalog, results and resource contents, with the host's verifier, store and budget unchanged. Every observed difference is a refusal or an error text, is listed above, and is enforced by `TestReconstructedParity`. Two of them are stricter behavior a client could notice: the scope gate and the origin check.

This is local parity against a source-derived reconstruction, with synthetic data. It is not evidence about a running Docz.

**Answer:** Yes

<!--docz:conclusion:end-->

<!--docz:recommendation:start-->
## Recommendation

- Before a Docz migration is reviewed, capture responses from a Docz build at the reference commit for the same requests and replay them through the comparison in place of the reconstruction.
- Decide with the Docz owner whether tokens without `public:read` exist in practice. If they do, the scope gate needs a rollout plan.
- Decide whether Docz clients read the distinct not-found texts. If they do, the difference needs a note in the migration guide.
- Treat the ID token weakness as a Phase 3 input: it goes away when Docz's issuer and verifier are replaced, not when the handler is.
- Roll out by startup mode. Rolling back is starting with the previous mode; `TestModeIsAStartupChoice` runs legacy, mcpkit, legacy and off over one store.

<!--docz:recommendation:end-->

<!--docz:references:start-->
## References

- [INV-0002](0002-docz-reference-behavior-protocol-oauth-routes-tools-and.md): the recorded contract
- [DESIGN-0001](../design/0001-runtime.md) and [DESIGN-0002](../design/0002-oauth-oidc.md)
- [examples/doczshape](../../examples/doczshape/doc.go): the fixture and `TestReconstructedParity`
- [Docz gate](https://github.com/donaldgifford/docz/blob/cb2642d8c97f3683d7ecba569021e4e1eec15a5b/internal/session/authn.go)
- [Docz limiter](https://github.com/donaldgifford/docz/blob/cb2642d8c97f3683d7ecba569021e4e1eec15a5b/internal/mcp/limit.go)

<!--docz:references:end-->
