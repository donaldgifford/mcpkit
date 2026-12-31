---
id: ADR-0002
title: "OAuth engine for the optional issuer"
status: Proposed
author: Donald Gifford
created: 2026-12-30
---

<!-- markdownlint-disable-file MD025 MD041 -->

# ADR-0002: OAuth engine for the optional issuer

<!--toc:start-->
<!-- markdownlint-capture -->
<!-- markdownlint-disable MD013 -->
- [Summary](#summary)
- [Context](#context)
- [Decision](#decision)
  - [Supporting Data](#supporting-data)
- [Consequences](#consequences)
  - [Positive](#positive)
  - [Negative](#negative)
  - [Neutral](#neutral)
- [Alternatives Considered](#alternatives-considered)
- [References](#references)
<!-- markdownlint-restore -->
<!--toc:end-->

<!--docz:summary:start-->
## Summary

**Deferred by the owner on 2026-12-30.** No consumer needs an issuer of its own: Docz keeps the one it has, and the others can use an external identity provider with `oauth/resource`. No engine is chosen, none is added, and the Go floor does not move for this. The comparison below stands as the starting point if a consumer later needs its own login and consent. The status stays Proposed because nothing was accepted.

Proposed: back the optional issuer with `github.com/luikyv/go-oidc`, behind an adapter that exports no engine type, once the module's Go floor is 1.27. Until then, add no engine to the module. No candidate meets the issuer contract as released today, so this ADR needs the owner's decision before the adapter is built.

<!--docz:summary:end-->

<!--docz:context:start-->
## Context

[DESIGN-0002](../design/0002-oauth-oidc.md) Path B describes an optional authorization server for hosts that need browser login and consent. It asks for a maintained OAuth engine to be evaluated before any protocol code is written, and for this ADR before production use. [IMPL-0001](../impl/0001-delivery.md) Phase 3 asks for the comparison.

The contract an engine must serve, from DESIGN-0002 and from what Docz does today ([INV-0005](../investigation/0005-docz-issuer-inventory-clients-consent-tokens-refresh-and.md)):

- Authorization code with S256 PKCE required and `plain` refused, for public clients.
- The request bound to one resource (RFC 8707), and the access token's audience set from it.
- `iss` on the authorization response (RFC 9207).
- A signed JWT access token typed `at+jwt` (RFC 9068), which is what `oauth/resource` requires, signed through an interface so a host can keep the key in a KMS.
- Single-use codes redeemed atomically across replicas. A replay invalidates what the code produced.
- Revocation, and later rotating refresh tokens with reuse detection.
- Login and consent delegated to the host.
- Plain OAuth. A resource's issuer should not have to be an OpenID provider.
- Client ID metadata documents, if Docz's existing clients are to switch.

Two constraints come from this repository. The engine becomes a dependency of the one module every consumer imports ([ADR-0001](0001-repository-and-sdk.md)). And `go.mod` declares `go 1.26.0`, which is not to be raised without checking the consumers.

<!--docz:context:end-->

<!--docz:decision:start-->
## Decision

Proposed, not accepted. Deferred: see the summary. The points below are the recommendation as it stood.

1. Use `github.com/luikyv/go-oidc` as the engine of `oauth/issuer`.
2. Do not add it until the module's Go floor is 1.27. It declares `go 1.27` and cannot be built by the pinned 1.26 toolchain. Raising the floor is a separate decision that needs the consumers checked.
3. Export no engine type from `oauth/issuer`. The host sees MCPKit's own transaction, grant and signer interfaces, so the engine can be replaced.
4. Before any production issuance, prove atomic code redemption with two instances over the host's store. The engine reads a grant, marks the code consumed and saves it, with no compare-and-swap of its own, so atomicity has to come from the host's storage.
5. Until the floor moves, add no engine. `ory/fosite` is the only candidate that could serve the contract on Go 1.26 today, and it is rejected for the reasons below.

### Supporting Data

Read from each module's source as downloaded from the Go module proxy on 2026-12-30. Nothing was built or run.

| | ory/fosite | zitadel/oidc/v3 `pkg/op` | go-oauth2/oauth2/v4 | luikyv/go-oidc |
| --- | --- | --- | --- | --- |
| Latest release | v0.49.0, 2024-12-12 | v3.57.1, 2026-12-28 | v4.6.1, 2026-12-18 | v0.29.0, 2026-12-29 |
| License | Apache-2.0 | Apache-2.0 | MIT | MIT |
| `go` directive | 1.22 | 1.26.0 | 1.21 | 1.27 |
| Direct requirements | 25 | 17 | 7 | 3 |
| S256 required, `plain` off | yes | no switch for `plain` | yes, `plain` on by default | yes |
| RFC 8707 `resource` | no, a non-standard `audience` | yes, host sets `aud` | no, `aud` is the client ID | yes |
| RFC 9207 `iss` | no | yes | no | yes |
| `at+jwt` access tokens | by overriding the header | no, `typ: JWT` is fixed | no | yes |
| Pluggable signer | yes | no, a key only | by replacing the generator | yes, `crypto.Signer` |
| Atomic code redemption | optional storage transaction | none | optional consume method | none, read then save |
| Replayed code revokes | yes | not checked | not checked | yes, the grant |
| Refresh rotation and reuse revocation | yes and yes | left to storage, no | yes and no | opt-in and no |
| RFC 7009 revocation | yes | yes | no endpoint | yes |
| RFC 8414 metadata and JWKS | no | yes, RFC 8414 marked experimental | no | yes |
| Client registration | store interface | store interface | store interface | RFC 7591, metadata documents marked experimental |
| Plain OAuth | yes | no, ID token and userinfo always | yes | mostly, userinfo always mounted |
| Login and consent | host owns the handler | redirect and callback | callback | policy functions |

`ory/fosite` has no tag after v0.49.0. The proxy's newest commit for it is from 2025-07-03, and `ory/hydra` now carries a `fosite` directory of its own, untagged.

<!--docz:decision:end-->

<!--docz:consequences:start-->
## Consequences

<!-- What becomes easier or more difficult to do because of this change? -->

<!--docz:positive:start-->
### Positive

- The recommended engine serves the resource, issuer, token type and signer parts of the contract itself, so the adapter adds no protocol code for them.
- Three direct requirements, one of which is the `go-jose/v4` this module already uses. Consumers that never import `oauth/issuer` gain almost nothing in their module graph.
- No stale or heavy dependency enters the module while the decision is open.
- Go 1.26 is expected to leave support when Go 1.28 is released, so the floor is likely to move for other reasons.

<!--docz:positive:end-->

<!--docz:negative:start-->
### Negative

- The issuer adapter cannot be built now. IMPL-0001 Phase 3 tasks 2 and 3 wait on this ADR and on the Go floor.
- The recommended engine is pre-1.0 with one maintainer. Its API can change between minor versions.
- Atomic redemption depends on the host's storage and has to be proven per store.
- Reuse of a refresh token does not revoke the grant in the engine. Docz does this today, so the adapter or the store would have to add it before refresh is enabled.
- Its client ID metadata document support is marked experimental. Docz's existing clients depend on that flow.

<!--docz:negative:end-->

<!--docz:neutral:start-->
### Neutral

- Docz keeps its own issuer either way. DESIGN-0002 already says so.
- `oauth/resource` is unaffected. It verifies tokens from any issuer with a profile.
- Review this ADR if the recommended engine reaches 1.0, changes its Go floor or adds a consume primitive; if `ory/fosite` is tagged again; or if a security advisory lands on whichever engine is chosen.

<!--docz:neutral:end-->
<!--docz:consequences:end-->

<!--docz:alternatives:start-->
## Alternatives Considered

**`ory/fosite`, now.** It is a plain OAuth toolkit in which the host owns the authorize handler, it has transactional storage and it revokes on reuse. The missing pieces, `resource`, `iss`, metadata and the `at+jwt` header, are small enough to add in an adapter. Rejected because the standalone module has had no release in two years while development continues elsewhere, and because it would add 25 direct requirements, including a second major version of go-jose, to a module every consumer imports. This is the alternative to choose if the adapter must exist before the Go floor can move.

**`zitadel/oidc/v3`.** Actively released, and it supports resource indicators and `iss`. Rejected because it issues an ID token on every code exchange and requires userinfo storage, it has no switch to refuse `plain` PKCE, its access token type is fixed to `JWT`, which `oauth/resource` refuses under RFC 9068, and it has no signer interface.

**`go-oauth2/oauth2/v4`.** Small and current. Rejected because resource binding, `iss`, the revocation endpoint, metadata and the token format would all be MCPKit's own protocol code, which is what an engine is meant to avoid.

**No engine: write the protocol code.** Docz does this. Rejected by DESIGN-0002, which asks for established OAuth libraries.

**Raise the Go floor to 1.27 now and build on the recommended engine.** Not rejected. It is the fastest path to the adapter, and it is the owner's call because it changes what every consumer must build with.

<!--docz:alternatives:end-->

<!--docz:references:start-->
## References

- [DESIGN-0002](../design/0002-oauth-oidc.md): Path B and the verification contract
- [INV-0005](../investigation/0005-docz-issuer-inventory-clients-consent-tokens-refresh-and.md): what Docz's issuer does today
- [ADR-0001](0001-repository-and-sdk.md): one module, and Go baselines as a review trigger
- [ory/fosite](https://github.com/ory/fosite)
- [zitadel/oidc](https://github.com/zitadel/oidc)
- [go-oauth2/oauth2](https://github.com/go-oauth2/oauth2)
- [luikyv/go-oidc](https://github.com/luikyv/go-oidc)
- [RFC 8707](https://www.rfc-editor.org/rfc/rfc8707), [RFC 9068](https://www.rfc-editor.org/rfc/rfc9068), [RFC 9207](https://www.rfc-editor.org/rfc/rfc9207)

<!--docz:references:end-->
