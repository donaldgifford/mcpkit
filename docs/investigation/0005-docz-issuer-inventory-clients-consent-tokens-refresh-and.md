---
id: INV-0005
title: "Docz issuer inventory: clients, consent, tokens, refresh and revocation"
status: Concluded
author: Donald Gifford
created: 2026-12-30
---

<!-- markdownlint-disable-file MD025 MD041 -->

# INV-0005: Docz issuer inventory: clients, consent, tokens, refresh and revocation

<!--toc:start-->
<!-- markdownlint-capture -->
<!-- markdownlint-disable MD013 -->
- [Question](#question)
- [Hypothesis](#hypothesis)
- [Context](#context)
- [Approach](#approach)
- [Environment](#environment)
- [Findings](#findings)
  - [Clients](#clients)
  - [Authorization endpoint](#authorization-endpoint)
  - [Login and consent](#login-and-consent)
  - [Authorization code](#authorization-code)
  - [Tokens](#tokens)
  - [Refresh](#refresh)
  - [Revocation](#revocation)
  - [Metadata](#metadata)
  - [State](#state)
  - [Worth a second look in Docz](#worth-a-second-look-in-docz)
  - [Unverified](#unverified)
- [Conclusion](#conclusion)
- [Recommendation](#recommendation)
- [References](#references)
<!-- markdownlint-restore -->
<!--toc:end-->

<!--docz:question:start-->
## Question

What does Docz's built-in authorization server do for client metadata, consent, tokens, refresh and revocation, so that a reusable issuer can be judged against it?

<!--docz:question:end-->

<!--docz:hypothesis:start-->
## Hypothesis

Docz implements a narrow OAuth profile by hand: one public-client flow, authorization code with S256 PKCE, bound to one resource. A reusable issuer must preserve the flows its existing clients use, or Docz stays on its own issuer.

<!--docz:hypothesis:end-->

<!--docz:context:start-->
## Context

[IMPL-0001](../impl/0001-delivery.md) Phase 3 asks for this inventory before engines are compared in [ADR-0002](../adr/0002-oauth-engine-for-the-optional-issuer.md). [DESIGN-0002](../design/0002-oauth-oidc.md) asks which Docz client metadata flows must be preserved before existing clients can switch issuers.

**Triggered by:** IMPL-0001 Phase 3

<!--docz:context:end-->

<!--docz:approach:start-->
## Approach

1. Read `internal/oauth`, its routes under `cmd/docz-api`, the OAuth migration and queries, and the consent page, at the reference commit.
2. Record what the source states, with the file each statement comes from.
3. Check a sample of the statements against the source a second time: single-use redemption, the required `resource`, S256, refresh rotation, the metadata flags and the unused consent lookup.

Nothing was run. No request was sent to a Docz instance.

<!--docz:approach:end-->

<!--docz:environment:start-->
## Environment

| Component | Version / Value |
| --------- | --------------- |
| donaldgifford/docz | `cb2642d8c97f3683d7ecba569021e4e1eec15a5b` |
| Evidence | Source reading only |

<!--docz:environment:end-->

<!--docz:findings:start-->
## Findings

Paths are under `internal/oauth` unless they say otherwise.

### Clients

- A client is identified only by a client ID metadata document. `client_id` must be an https URL, the document's `client_id` must equal it, and `redirect_uris` must be non-empty (`client.go`). Only `client_id`, `client_name`, `client_uri` and `redirect_uris` are read.
- There is no dynamic registration and no preregistered client.
- The document fetch has a 5 second timeout and a 64 KiB cap, refuses redirects, uses no proxy, and refuses loopback, link-local, private, unspecified and multicast addresses after resolving the host. It is cached only when the response sets `max-age`, for at most an hour. There is no negative cache and no fetch rate limit.
- A redirect URI must be https, or http on a loopback host. Matching is exact, except that a loopback http entry matches any port (`redirect.go`).

### Authorization endpoint

- Required: `response_type=code`, `client_id`, a matching `redirect_uri`, `code_challenge` with `code_challenge_method=S256`, `state`, and `resource` equal to `<issuer>/mcp` (`authorize.go`). `plain` is refused.
- `scope` defaults to `public:read`. Each requested scope must be advertised. The admin scope is never granted.
- A failure before the client and redirect are validated is an HTML page. A later one is a redirect carrying `error`, `state` and `iss`.
- Every authorization redirect carries `iss` (RFC 9207).

### Login and consent

- The authorization request is stored for ten minutes and the browser is sent to the site's consent page. The upstream login is not tied to the request. The page keeps its own return path across login.
- The pending request binds to the first session that reads it. Granted scopes are the requested ones the user holds.
- The page shows the client name, its URL, the client ID and the scopes.
- The decision is a JSON `POST` on a cookie session. No CSRF token or `Origin` check was found. The cookie is `SameSite=Lax`.
- Consent is written to Postgres and never read back, so the prompt is always shown.

### Authorization code

- 32 random bytes, stored by hash for 60 seconds, bound to client, redirect URI, challenge, scopes and user.
- Redeemed with Redis `GETDEL`, so one redemption wins across replicas. The code is taken before the checks, so a failed check also spends it.
- A replayed code revokes the refresh token family for ten minutes after redemption.

### Tokens

- Grants: `authorization_code` and `refresh_token`. Clients are public; the only authentication method is `none`.
- The access token is an ES256 JWT with header `typ: JWT`. Claims: `iss`, `sub` as `user:<provider>:<subject>`, `aud` as `[<issuer>/mcp]`, `exp`, `iat`, `nbf`, `jti`, `client_id`, `email`, `login` and `scope`. Default lifetime 15 minutes.
- One P-256 signing key from configuration. The JWKS publishes that key. No rotation path was found.

### Refresh

- Always issued. Opaque, 32 random bytes, stored by hash in Postgres.
- Rotated on every use in one SQL statement. Reuse, a lost race or expiry revokes the family.
- Lifetime 720 hours by default, measured from the last rotation. No absolute cap on a family was found.
- `client_id` is checked only when sent. `resource` is not read on refresh.

### Revocation

- `POST /oauth/revoke` takes a token with no client authentication. A refresh token revokes its family. Anything else is ignored. The answer is always 200.
- Access tokens cannot be revoked. A resource server learns of revocation only when the token expires.

### Metadata

- RFC 8414 metadata: `code` only, `authorization_code` and `refresh_token`, `S256` only, method `none`, `authorization_response_iss_parameter_supported` and `client_id_metadata_document_supported` true.
- RFC 9728 metadata at the root path only.

### State

| State | Where | Lifetime |
| ----- | ----- | -------- |
| Pending authorization | Redis | 10 minutes |
| Authorization code | Redis | 60 seconds |
| Redeemed-code marker | Redis | 10 minutes |
| Client document cache | Redis | up to 1 hour |
| Refresh tokens, consents, users | Postgres | until revoked or expired |
| Signing key | process configuration | until redeployed |

An in-memory cache is used when Redis is absent. Its take is not atomic.

### Worth a second look in Docz

Seen while reading. None was tested, and the first is an inference from the code that needs confirming.

- The consent endpoints sit behind the gate that also accepts bearer tokens. If a token caller can reach them, a token could decide a pending request whose ID it knows.
- No CSRF token on the consent decision.
- No access-token marker: the header is `typ: JWT` and the verifier does not check it.
- No rate limiting on the OAuth endpoints or on client document fetches.
- A comment in `token.go` and a comment in `oauth.sql` disagree on whether a refresh reflects the user's current groups.

### Unverified

- Everything above is from source. No flow was exercised.
- Which clients use Docz today, and which of these behaviors they depend on, is not in the source.

<!--docz:findings:end-->

<!--docz:conclusion:start-->
## Conclusion

The hypothesis holds. Docz serves one flow: a public client named by a metadata document, authorization code with S256, one required resource, rotating refresh tokens and family revocation.

A replacement issuer must keep five things for an existing Docz client to switch without change: client ID metadata documents, the required `resource`, `iss` on the response, public clients with S256, and rotating refresh with reuse detection. Dropping any one of them breaks a client that works today.

**Answer:** Yes

<!--docz:conclusion:end-->

<!--docz:recommendation:start-->
## Recommendation

- Judge engines in ADR-0002 against the five behaviors above, and against atomic code redemption across replicas.
- Keep Docz on its own issuer until a replacement preserves all five, as DESIGN-0002 already says.
- Raise the items under "Worth a second look" with the Docz owner. They are outside MCPKit's scope.

<!--docz:recommendation:end-->

<!--docz:references:start-->
## References

- [INV-0002](0002-docz-reference-behavior-protocol-oauth-routes-tools-and.md): the resource side of the same commit
- [Docz authorization endpoint](https://github.com/donaldgifford/docz/blob/cb2642d8c97f3683d7ecba569021e4e1eec15a5b/internal/oauth/authorize.go)
- [Docz token endpoint](https://github.com/donaldgifford/docz/blob/cb2642d8c97f3683d7ecba569021e4e1eec15a5b/internal/oauth/token.go)
- [Docz client documents](https://github.com/donaldgifford/docz/blob/cb2642d8c97f3683d7ecba569021e4e1eec15a5b/internal/oauth/client.go)
- [Docz consent](https://github.com/donaldgifford/docz/blob/cb2642d8c97f3683d7ecba569021e4e1eec15a5b/internal/oauth/consent.go)
- [Docz refresh queries](https://github.com/donaldgifford/docz/blob/cb2642d8c97f3683d7ecba569021e4e1eec15a5b/internal/store/queries/oauth.sql)

<!--docz:references:end-->
