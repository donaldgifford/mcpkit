---
id: INV-0002
title: "Docz reference behavior: protocol, OAuth routes, tools and resources"
status: Concluded
author: Donald Gifford
created: 2026-12-30
---

<!-- markdownlint-disable-file MD025 MD041 -->

# INV-0002: Docz reference behavior: protocol, OAuth routes, tools and resources

<!--toc:start-->
<!-- markdownlint-capture -->
<!-- markdownlint-disable MD013 -->
- [Question](#question)
- [Hypothesis](#hypothesis)
- [Context](#context)
- [Approach](#approach)
- [Environment](#environment)
- [Findings](#findings)
  - [Protocol and transport](#protocol-and-transport)
  - [Tools](#tools)
  - [Resources](#resources)
  - [Visibility](#visibility)
  - [OAuth routes](#oauth-routes)
  - [Challenge](#challenge)
  - [Token verification](#token-verification)
  - [Differences from the MCPKit designs](#differences-from-the-mcpkit-designs)
  - [Unverified](#unverified)
- [Conclusion](#conclusion)
- [Recommendation](#recommendation)
- [References](#references)
<!-- markdownlint-restore -->
<!--toc:end-->

<!--docz:question:start-->
## Question

What does Docz's existing MCP endpoint expose, and how is it protected, at the reference commit that MCPKit must stay compatible with?

<!--docz:question:end-->

<!--docz:hypothesis:start-->
## Hypothesis

Docz serves six read-only tools and a family of `docz://` resource templates on a stateless 2026-07-28 endpoint, behind a bearer gate that challenges before the SDK runs, as [DESIGN-0001](../design/0001-runtime.md) and [DESIGN-0002](../design/0002-oauth-oidc.md) assume.

<!--docz:hypothesis:end-->

<!--docz:context:start-->
## Context

[IMPL-0001](../impl/0001-delivery.md) Phase 0 asks for Docz's protocol, OAuth routes, six tool schemas and resource templates to be recorded before the runtime is written, with unverified behavior marked.

**Triggered by:** IMPL-0001 Phase 0

<!--docz:context:end-->

<!--docz:approach:start-->
## Approach

1. Read `internal/mcp`, `cmd/docz-api/mcp.go` and `internal/oauth` in donaldgifford/docz at the reference commit.
2. Read `internal/mcp/http_test.go` for the HTTP behavior Docz's own tests assert.
3. Record what the source states. Nothing here was captured from a running Docz.

<!--docz:approach:end-->

<!--docz:environment:start-->
## Environment

| Component | Version / Value |
| --------- | --------------- |
| donaldgifford/docz | `cb2642d8c97f3683d7ecba569021e4e1eec15a5b` (2026-12-29) |
| MCP Go SDK in Docz | v1.8.0 |
| go-jose in Docz | v4.1.6 |
| Evidence | Source reading only |

<!--docz:environment:end-->

<!--docz:findings:start-->
## Findings

### Protocol and transport

- One protocol revision: `SupportedProtocolVersions` is narrowed to `2026-07-28`.
- Stateless Streamable HTTP at `/mcp`. Every POST is a whole request and no `Mcp-Session-Id` is read or set.
- Authenticated `GET` and `DELETE` on `/mcp` return 405.
- Server implementation name is `docz-api`.
- `server/discover` and every list result carry a one-hour `ttlMs` cache hint. `resources/read` keeps the SDK default.
- The route exists only when `MCP_ENABLED` is set. Otherwise `/mcp` is the router's 404.
- The handler chain is the bearer gate, then a per-principal rate limiter, then the SDK handler. The same limiter is shared with `/api/v1` for token callers. A refused request is 429 with `Retry-After`.

### Tools

All six carry the same annotations: read-only, idempotent, closed world.

| Tool | Input fields | Required |
| ---- | ------------ | -------- |
| `list_repos` | none | none |
| `list_docs` | `repo`, `type`, `status` | `repo` |
| `get_doc` | `repo`, `id` | `repo`, `id` |
| `search_docs` | `query`, `repo`, `type`, `status`, `author`, `source`, `limit` (integer) | `query` |
| `get_impl_progress` | `repo`, `id` | `repo`, `id` |
| `get_page` | `repo`, `path` | `repo`, `path` |

All input fields are strings except `limit`. Schemas are inferred by the SDK from Go structs, with descriptions from `jsonschema` tags.

Output shapes at the top level:

- `list_repos`: `repos[]` of `repo`, `default_branch`, `docs_dir`, `last_synced_sha`, `types[]`.
- `list_docs`: `docs[]` of the REST document DTO.
- `get_doc`: `repo`, `doc_id`, `type`, `title`, `status`, `author`, `created`, `path`, `git_sha`, `content_hash`, `updated_at`, `confluence_url`, `markdown`, `fields`.
- `get_page`: `repo`, `path`, `title`, `markdown`, `git_sha`.
- `search_docs`: the search package's result type. With no searcher configured the tool answers "search unavailable".
- `get_impl_progress`: phase and task counts with open questions.

Structured output reuses the REST DTO builders, so the two surfaces return the same JSON.

### Resources

Seven templates, all `text/markdown`:

| Name | URI template |
| ---- | ------------ |
| `docz-rfc` | `docz://{owner}/{name}/rfc/{id}` |
| `docz-adr` | `docz://{owner}/{name}/adr/{id}` |
| `docz-design` | `docz://{owner}/{name}/design/{id}` |
| `docz-impl` | `docz://{owner}/{name}/impl/{id}` |
| `docz-investigation` | `docz://{owner}/{name}/investigation/{id}` |
| `docz-runbook` | `docz://{owner}/{name}/runbook/{id}` |
| `docz-document` | `docz://{owner}/{name}/{type}/{id}` |

`resources/read` returns two contents for one URI: the markdown as `text/markdown` and the typed fields as `application/json`. A repository outside the caller's allowed set, a type the repository lacks and a missing document all return the same resource-not-found error. No concrete resources are listed, because the visible set depends on the caller.

### Visibility

Each tool reads the caller's allowed repository set from the request context and applies it to every repository lookup. `list_repos` filters in the handler after listing all repositories.

### OAuth routes

| Path | Purpose |
| ---- | ------- |
| `/.well-known/oauth-protected-resource` | RFC 9728 metadata for the single resource |
| `/.well-known/oauth-authorization-server` | RFC 8414 metadata for Docz's own issuer |
| `/.well-known/jwks.json` | Public signing keys |
| `/oauth/authorize` | Authorization endpoint |
| `/oauth/token` | Token endpoint |
| `/oauth/revoke` | Revocation endpoint |
| `/oauth/consent` | Consent page on the site URL |
| `/auth/callback` | Upstream login callback |

The three metadata documents are public and served with `Cache-Control: no-store`.

- Protected resource metadata: `resource` is the audience, `authorization_servers` is the one issuer, `bearer_methods_supported` is `["header"]`, `resource_name` is `docz-api`, and `scopes_supported` starts with `public:read`.
- Authorization server metadata: response type `code`, grants `authorization_code` and `refresh_token`, `S256` only, token and revocation auth method `none`, `authorization_response_iss_parameter_supported` true, and `client_id_metadata_document_supported` true.

### Challenge

An unauthenticated or badly authenticated POST to `/mcp` returns 401 before the SDK sees the body, with:

```text
WWW-Authenticate: Bearer resource_metadata="<metadata URL>", scope="public:read"
```

### Token verification

- Accepts JWTs signed with ES256, RS256, ES384 or PS256, from Docz's own key or a configured trusted issuer.
- The issuer is matched exactly against the configured set, after trimming a trailing slash, before any key lookup.
- `aud` must contain the configured audience, which is `<issuer>/mcp`.
- `exp` is required. `exp` and `nbf` allow 30 seconds of clock skew.
- Scopes come from `scope` (space separated) or `scp` (array).
- Trusted issuer keys are discovered through `/.well-known/openid-configuration`, cached for one hour, and refreshed at most once a minute on an unknown key ID. Documents are capped at 1 MiB and fetches at 10 seconds.
- A token Docz mints has a subject of the form `user:<provider>:<subject>`.

### Differences from the MCPKit designs

- Docz's verifier has no access-token discriminator. It does not check a `typ` header or any claim that separates an access token from an ID token. DESIGN-0002 requires MCPKit to reject ID tokens, so MCPKit will be stricter than Docz here.
- `list_repos` lists every repository and filters the result. DESIGN-0003 asks for a scoped query before pagination. For Docz this stays inside the host service.
- The one-hour list hint is right for Docz's fixed catalog only, as DESIGN-0001 already notes.

### Unverified

- Nothing was captured from a running Docz. Every statement above is from source at the reference commit.
- The nested shapes of the document DTO, the type DTO, the search result and the progress output were not expanded.
- Behavior for an authenticated caller that lacks a required scope, including whether a 403 with `insufficient_scope` is returned, was not traced.
- Refresh, revocation, consent and client metadata behavior were not read. That inventory belongs to Phase 3.
- Docz runs SDK v1.8.0. Differences introduced by v1.9.x are not measured here.

<!--docz:findings:end-->

<!--docz:conclusion:start-->
## Conclusion

The hypothesis holds from source: six read-only tools, seven resource templates, a stateless 2026-07-28 endpoint, and a 401 challenge issued before the SDK runs. The verifier is looser than DESIGN-0002 in one respect, the missing ID token check.

**Answer:** Yes

<!--docz:conclusion:end-->

<!--docz:recommendation:start-->
## Recommendation

Use the tables above as the contract for the Docz-shaped fixture in Phase 2. Capture synthetic HTTP fixtures from a Docz build at the reference commit before comparing old and new handlers, and resolve the unverified items then.

<!--docz:recommendation:end-->

<!--docz:references:start-->
## References

- [INV-0001](0001-phase-0-baseline-toolchain-sdk-and-reference-revisions.md): baseline and reference commits
- [Docz MCP server](https://github.com/donaldgifford/docz/blob/cb2642d8c97f3683d7ecba569021e4e1eec15a5b/internal/mcp/server.go)
- [Docz mounting](https://github.com/donaldgifford/docz/blob/cb2642d8c97f3683d7ecba569021e4e1eec15a5b/cmd/docz-api/mcp.go)
- [Docz verification](https://github.com/donaldgifford/docz/blob/cb2642d8c97f3683d7ecba569021e4e1eec15a5b/internal/oauth/verify.go)
- [Docz HTTP tests](https://github.com/donaldgifford/docz/blob/cb2642d8c97f3683d7ecba569021e4e1eec15a5b/internal/mcp/http_test.go)

<!--docz:references:end-->
