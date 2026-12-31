---
id: DESIGN-0002
title: "OAuth resource protection and OIDC integration"
status: Approved
author: Donald Gifford
created: 2026-12-30
---

<!-- markdownlint-disable-file MD025 MD041 -->

# DESIGN-0002: OAuth resource protection and OIDC integration

<!--toc:start-->
<!-- markdownlint-capture -->
<!-- markdownlint-disable MD013 -->
- [Overview](#overview)
- [Goals and Non-Goals](#goals-and-non-goals)
  - [Goals](#goals)
  - [Non-Goals](#non-goals)
- [Background](#background)
- [Detailed Design](#detailed-design)
  - [Path A — external authorization server](#path-a--external-authorization-server)
  - [Verification contract](#verification-contract)
  - [Path B — optional application issuer](#path-b--optional-application-issuer)
- [API / Interface Changes](#api--interface-changes)
  - [Resource configuration](#resource-configuration)
- [Data Model](#data-model)
- [Testing Strategy](#testing-strategy)
- [Migration / Rollout Plan](#migration--rollout-plan)
  - [Cutover and recovery](#cutover-and-recovery)
- [Open Questions](#open-questions)
- [References](#references)
<!-- markdownlint-restore -->
<!--toc:end-->

<!--docz:overview:start-->
## Overview

Ship reusable resource protection in the first working increment. Provide an optional authorization server path for applications that need to turn an existing OIDC sign-in into a scoped MCP grant. The two roles have distinct configuration, secrets and operational responsibilities.

| Role | Example | Responsibility |
| --- | --- | --- |
| MCP client | Agent application | Obtain and present a resource-specific access token |
| Resource server | Docz or Repo Guardian | Validate access token and enforce local policy |
| Authorization server | Keycloak or the host's optional issuer | Issue access tokens for the selected resource |
| OIDC provider | Existing login provider | Authenticate a person to the host |

<!--docz:overview:end-->

## Goals and Non-Goals

<!--docz:goals:start-->
### Goals

- Ship reusable resource protection in the first working increment.
- Provide an optional authorization server path for applications that turn an existing OIDC sign-in into a scoped MCP grant.
- Keep the resource server and issuer roles separate in configuration, secrets and operations.

<!--docz:goals:end-->

<!--docz:non-goals:start-->
### Non-Goals

- Token formats other than signed JWT access tokens in the initial release.
- Refresh tokens in the initial fixture.
- Client registration beyond preregistered clients with exact redirect matching at the start of Path B.
- Forwarding the presented token to GitHub, Jira or another MCP resource.

<!--docz:non-goals:end-->

<!--docz:background:start-->
## Background

OIDC login authenticates a user. An ID token for that login is never an MCP API credential. An issuer supporting OIDC discovery still needs a compatible OAuth access-token profile and client onboarding flow. Do not assume client credentials imply interactive MCP client compatibility.

<!--docz:background:end-->

<!--docz:detailed-design:start-->
## Detailed Design

### Path A — external authorization server

```mermaid
sequenceDiagram
    participant C as Agent
    participant R as MCP resource
    participant A as Authorization server
    C->>R: Request without token
    R-->>C: 401 and metadata location
    C->>R: Read protected resource metadata
    R-->>C: Resource URL and issuer
    C->>A: Request grant for this resource
    A-->>C: Scoped access token
    C->>R: Call tool with bearer token
    R->>R: Verify audience and authorize call
    R-->>C: Scoped response
```

Start with Keycloak in a disposable realm. Register separate resources for `https://docs.example.test/mcp` and `https://guardian.example.test/mcp`. Configure separate audiences and scope mappings. Exercise client credentials with a service client first, then a registered interactive client using authorization code and S256 PKCE. Verify whether the provider honors resource indicators, supplies the required audience and supports the selected client's discovery and registration behavior. Record each independently. Use Path B if the provider only supports upstream login.

### Verification contract

- Exact-match the configured issuer before any outbound discovery. Check the metadata issuer and restrict JWKS destinations to configured HTTPS policy. Bound response size, refresh rate, timeouts and redirects. Use established OAuth and JOSE libraries.
- Verify signature, allowed algorithm, expiry, applicable time bounds and exact resource membership in aud. Require the issuer profile's access-token discriminator and reject ID tokens even if the audience overlaps. Reject profiles without a reliable token distinction. Initially support signed JWT access tokens only.
- Map subject, client and scopes using per-issuer rules. A client ID alone proves neither a human identity nor a service grant. Reject ambiguous caller kinds. Treat issuer plus subject as the identity namespace.
- Cache verified issuer keys with bounded lifetime and coalesced refresh. On unknown key IDs trigger a bounded refresh. Reject unverifiable tokens. Never extend trust indefinitely during an outage.
- Return HTTP 401 with a Bearer challenge for missing or invalid tokens. For authenticated callers missing required OAuth scope return 403 with insufficient_scope and the required scope where appropriate. Keep object-level visibility decisions inside the service.
- Never forward the presented token to GitHub, Jira or another MCP resource. Obtain independent downstream credentials through a host adapter.

### Path B — optional application issuer

Use Docz as the first compatibility target. Keep its existing issuer during the initial runtime migration. Build a reusable issuer integration behind a separate package after the external flow works. Evaluate a maintained OAuth engine against the contract before extracting protocol code. Document support gaps, library maintenance and state migration in an ADR before production use.

1. Publish authorization server metadata and signing keys. Begin with preregistered clients and exact redirect matching. Inventory Docz client metadata support before switching existing clients. Preserve required flows or leave Docz on its current issuer.
2. Bind the authorization request to client, redirect URI, resource, scopes, state and S256 challenge. Validate issuer selection and return issuer identification where supported. Use the host's existing login with its own OIDC state and nonce checks.
3. Render consent through the host, with CSRF protection and authenticated session binding. Display client, target resource and requested permissions. Intersect requested permissions with the user's entitlement and consent.
4. Atomically redeem a short-lived single-use code. Check all bindings and PKCE. Persist grant identity and revocation state across replicas. Detect replay and invalidate derived grants according to the issuer contract.
5. Issue a short-lived resource-bound access token. Keep refresh disabled for the initial fixture. Before migrating any refresh-enabled deployment, test rotation, reuse detection and revocation across replicas. Publish overlapping verification keys during rotation.

| MCPKit supplies | Host supplies |
| --- | --- |
| Metadata and challenge handlers | Canonical URLs and deployment trust |
| Issuer engine adapter and protocol validation | Login session, consent UI and account linkage |
| Transaction, grant and signer interfaces | Durable atomic storage, key custody and rotation |
| Compatibility fixtures | Group mapping, revocation policy and operational alerts |

<!--docz:detailed-design:end-->

<!--docz:api-changes:start-->
## API / Interface Changes

### Resource configuration

Illustrative host configuration for one deployment. The host owns configuration loading. No signing secrets belong here.

```yaml
resource: https://docs.example.test/mcp
metadata_path: /.well-known/oauth-protected-resource/mcp
issuers:
  - issuer: https://id.example.test/realms/lab
    profile: keycloak-access
    algorithms: [RS256]
    scopes:
      "docs:read": ["documents.read"]
    service_clients: ["docs-reader"]
```

Publish RFC 9728 metadata with the canonical resource, configured authorization servers and supported scopes. Include the metadata URL in the Bearer challenge. Preserve Docz's root metadata URL as an alias for its single resource. Multiple resources on one host need distinct metadata URLs. Derive public URLs from deployment configuration. Never construct an issuer from an untrusted Host header.

<!--docz:api-changes:end-->

<!--docz:data-model:start-->
## Data Model

The resource server keeps no durable state, only a bounded cache of verified issuer keys. Path B needs durable atomic storage for authorization transactions, grants and revocation state, plus key custody. The host supplies all of it, as the table under Path B shows.

<!--docz:data-model:end-->

<!--docz:testing:start-->
## Testing Strategy

[DESIGN-0005](0005-verification.md) defines the test issuer and the identity matrix, covering audience rejection, ID token rejection, missing scope, unknown key IDs and key rollover. The Keycloak trial under Path A and the issuer tests in [IMPL-0001](../impl/0001-delivery.md) Phase 3 are recorded separately from the synthetic issuer results.

<!--docz:testing:end-->

<!--docz:rollout:start-->
## Migration / Rollout Plan

### Cutover and recovery

Keep resource-server and issuer upgrades independently reversible. Verify old tokens under both verifiers using synthetic fixtures. Keep the existing authorization endpoints live while replacing the MCP route. For an issuer migration, drain or share pending transactions, preserve revocations, and verify old public keys through the outstanding token lifetime. Never restart with fresh in-memory grant state in a multi-replica deployment. Roll back issuance only if the prior implementation understands current grant state. Otherwise disable issuance and preserve validation for known-good tokens.

<!--docz:rollout:end-->

<!--docz:open-questions:start-->
## Open Questions

- Which issuer is the first production issuer?
- Which maintained OAuth engine backs the optional issuer? This needs an ADR before production use. [ADR-0002](../adr/0002-oauth-engine-for-the-optional-issuer.md) compares four and is Proposed.
- ~~Does Keycloak honor resource indicators, supply the required audience, and support the selected client's discovery and registration behavior?~~ Answered for Keycloak 26.7.3 by [INV-0004](../investigation/0004-keycloak-trial-service-credentials-interactive-authorization.md): the audience comes from a scope's audience mapper, the `resource` parameter is ignored, registration without credentials is refused and client ID metadata documents are not supported. Whether any of that is acceptable for the first production issuer is still open.
- Which Docz client metadata flows must be preserved before existing clients can switch issuers? [INV-0005](../investigation/0005-docz-issuer-inventory-clients-consent-tokens-refresh-and.md) lists five behaviors from source: client ID metadata documents, the required `resource`, `iss` on the response, public clients with S256, and rotating refresh with reuse detection. Which clients depend on them is still unknown.

<!--docz:open-questions:end-->

<!--docz:references:start-->
## References

- [MCP authorization](https://modelcontextprotocol.io/specification/2026-07-28/basic/authorization)
- [Protected resource metadata](https://www.rfc-editor.org/rfc/rfc9728) and [resource indicators](https://www.rfc-editor.org/rfc/rfc8707)
- [Docz operating procedure](https://github.com/donaldgifford/docz/blob/HEAD/docs/runbook/0004-enable-mcp-on-docz-api.md) and [issuer implementation](https://github.com/donaldgifford/docz/blob/HEAD/internal/oauth/server.go)

<!--docz:references:end-->
