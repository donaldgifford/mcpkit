---
id: INV-0004
title: "Keycloak trial: service credentials, interactive authorization and registration"
status: Concluded
author: Donald Gifford
created: 2026-12-30
---

<!-- markdownlint-disable-file MD025 MD041 -->

# INV-0004: Keycloak trial: service credentials, interactive authorization and registration

<!--toc:start-->
<!-- markdownlint-capture -->
<!-- markdownlint-disable MD013 -->
- [Question](#question)
- [Hypothesis](#hypothesis)
- [Context](#context)
- [Approach](#approach)
- [Environment](#environment)
- [Findings](#findings)
  - [How Keycloak marks tokens](#how-keycloak-marks-tokens)
  - [Service credentials](#service-credentials)
  - [Interactive authorization](#interactive-authorization)
  - [Resource indicators](#resource-indicators)
  - [Client registration](#client-registration)
  - [Not verified](#not-verified)
- [Conclusion](#conclusion)
- [Recommendation](#recommendation)
- [References](#references)
<!-- markdownlint-restore -->
<!--toc:end-->

<!--docz:question:start-->
## Question

Can mcpkit's resource protection verify access tokens from a stock Keycloak realm for a service client and for a signed-in user, with each token good for one resource only? Does Keycloak honor resource indicators, and how can a client be registered?

<!--docz:question:end-->

<!--docz:hypothesis:start-->
## Hypothesis

Keycloak issues signed JWT access tokens that mcpkit can verify once it knows how Keycloak marks them. Audience will have to come from realm configuration, not from the `resource` parameter. Open client registration will be off by default.

<!--docz:hypothesis:end-->

<!--docz:context:start-->
## Context

[IMPL-0001](../impl/0001-delivery.md) Phase 2 asks for a disposable Keycloak trial of service credentials and interactive authorization, run separately, with resource indicator and client registration results recorded. [DESIGN-0002](../design/0002-oauth-oidc.md) lists the same questions as open.

**Triggered by:** IMPL-0001 Phase 2

<!--docz:context:end-->

<!--docz:approach:start-->
## Approach

1. Start Keycloak in a container on loopback with a throwaway certificate and admin password.
2. Create a realm with two client scopes, `docs:read` and `compliance:read`. Each has an audience mapper for one resource: `https://docs.example.test/mcp` and `https://guardian.example.test/mcp`.
3. Create a confidential client `docs-reader` with a service account, a public client `agent-app` with the authorization code flow and S256 PKCE required, and a user.
4. Service credentials: request tokens with the client credentials grant and present them to mcpkit's `resource.Protection` for each resource.
5. Interactive authorization: drive the authorization code flow over HTTP as the user, with PKCE, and present the access token and the ID token.
6. Repeat both with the RFC 8707 `resource` parameter.
7. Try client registration without credentials, with an initial access token, and with a URL as the client ID.

Steps 1 to 6 and the unauthenticated parts of 7 are scripted: `just keycloak-trial` runs `scripts/keycloak-trial.sh`, which runs the tests tagged `keycloak` in `oauth/resource` and removes the container. Registration with an initial access token was run by hand once.

The interactive flow is driven by a test, not by a browser or an MCP client.

<!--docz:approach:end-->

<!--docz:environment:start-->
## Environment

| Component | Version / Value |
| --------- | --------------- |
| Keycloak | `quay.io/keycloak/keycloak:26.7.3`, `start-dev`, TLS on loopback |
| Realm | `mcpkit-lab`, created for the run and deleted with the container |
| Signing | RS256, realm default key |
| mcpkit | branch `feat/impl-0001-delivery`, `resource.ProfileKeycloak` |
| Host | macOS, Docker Desktop 29.10.2 |
| Evidence | Live, against a local disposable provider. No production provider. |

<!--docz:environment:end-->

<!--docz:findings:start-->
## Findings

### How Keycloak marks tokens

| Token | JOSE `typ` header | `typ` claim | `aud` | `sub` | `azp` | `client_id` claim |
| ----- | ----------------- | ----------- | ----- | ----- | ----- | ----------------- |
| Access, client credentials | `JWT` | `Bearer` | from scope | service account ID | client | client |
| Access, user | `JWT` | `Bearer` | from scope | user ID | client | absent |
| ID | `JWT` | `ID` | client | user ID | client | absent |

- The header never says `at+jwt`, so the RFC 9068 profile refuses every Keycloak token. The marker is the `typ` claim.
- `client_id` appears only on a token a client obtained for itself. A user who signs in through a client that also has a service account gets a token without it. That, and not the client's name, separates a service from a user.
- The subject of a service token is the ID of the client's service account, not the client ID.
- A user's access token has `sub` only when the client keeps Keycloak's `basic` client scope. Without it the token has no subject and mcpkit refuses it.

mcpkit gained `resource.ProfileKeycloak` (`keycloak-access`) for these rules. It refuses an ID token even when the audience overlaps, a token whose `client_id` and `azp` differ, a user's token from a client listed as a service, and an unlisted client acting for itself.

### Service credentials

- A token requested with `scope=docs:read` is accepted for the docs resource as a service principal with client `docs-reader` and scope `docs:read`. The guardian resource answers 401.
- Discovery works unchanged: Keycloak serves RFC 8414 metadata at `/.well-known/oauth-authorization-server/realms/<realm>`, and the JWKS is on the issuer's host.
- Requesting both scopes yields one token whose `aud` names both resources. Both accept it. Keeping one token to one resource depends on the client asking for one scope at a time.

### Interactive authorization

- The authorization code flow with S256 PKCE yields an access token accepted for the docs resource as a user principal through `agent-app`. The guardian resource answers 401, and so does the ID token from the same response.
- A request without a code challenge is refused with `invalid_request` when the client requires S256. A dynamically registered client does not require PKCE by default.
- The authorization response carries `iss` (RFC 9207). A code redeemed twice is refused.
- The public client is issued a refresh token by default.

### Resource indicators

Not honored in this configuration, in either flow.

- `resource` with no resource scope: the token has no matching audience. mcpkit answers 401.
- `resource` naming the guardian with `scope=docs:read`: the audience is the docs resource. The parameter is ignored without an error.
- The metadata advertises nothing about resource indicators.

Audience comes only from the scope's audience mapper. A client that follows the MCP authorization flow and sends `resource` without the matching scope gets a token no resource accepts.

### Client registration

- The metadata advertises a `registration_endpoint`.
- Registration without credentials is refused with 403 by the default Trusted Hosts policy.
- Registration with an initial access token from the admin API succeeds. The client is public, gets a UUID as its ID, does not require PKCE, and is not assigned the resource scopes, so it cannot ask for `docs:read` until an administrator assigns them or makes them realm defaults.
- Client ID metadata documents are not advertised, and a URL as `client_id` is answered 400.

### Not verified

- A real MCP client or a browser. The interactive flow was driven by a test.
- Token refresh, revocation, logout and key rotation against Keycloak.
- A production realm, realm roles, groups, or user federation.
- Whether a Keycloak feature flag or a later release honors `resource`. Only the stock 26.7.3 configuration was tried.
- Keycloak releases other than 26.7.3.

<!--docz:findings:end-->

<!--docz:conclusion:start-->
## Conclusion

mcpkit verifies Keycloak access tokens for a service client and for a signed-in user, and each is refused by the other resource, provided the realm maps one scope to one audience and clients request one resource's scope at a time. Keycloak 26.7.3 as configured ignores resource indicators. Open registration is off by default and client ID metadata documents are not supported.

**Answer:** Yes for verification with preregistered clients. No for resource indicators and for registration without an administrator.

<!--docz:conclusion:end-->

<!--docz:recommendation:start-->
## Recommendation

- Use `ProfileKeycloak` for a Keycloak issuer, list service clients explicitly, and keep the `basic` client scope on every client.
- Give each resource its own scope with one audience mapper. Do not put two resources' audience mappers behind one scope.
- Treat a token naming several resources as a deployment risk to review: mcpkit checks that `aud` contains its resource and does not refuse additional audiences.
- Start with preregistered clients. Do not plan on MCP clients registering themselves against Keycloak until registration policy and scope assignment are designed.
- Before a production decision, repeat the trial with a real MCP client and with refresh and revocation, and check whether resource indicator support can be enabled.

<!--docz:recommendation:end-->

<!--docz:references:start-->
## References

- [DESIGN-0002](../design/0002-oauth-oidc.md): the verification contract and the open questions this answers
- [scripts/keycloak-trial.sh](../../scripts/keycloak-trial.sh): the reproducible trial
- [oauth/resource/keycloak_trial_test.go](../../oauth/resource/keycloak_trial_test.go): the live assertions
- [RFC 8707](https://www.rfc-editor.org/rfc/rfc8707): resource indicators
- [RFC 9068](https://www.rfc-editor.org/rfc/rfc9068): the JWT access token profile

<!--docz:references:end-->
