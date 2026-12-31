---
id: DESIGN-0003
title: "Principal, policy and workload identity"
status: Approved
author: Donald Gifford
created: 2026-12-30
---

<!-- markdownlint-disable-file MD025 MD041 -->

# DESIGN-0003: Principal, policy and workload identity

<!--toc:start-->
<!-- markdownlint-capture -->
<!-- markdownlint-disable MD013 -->
- [Overview](#overview)
- [Goals and Non-Goals](#goals-and-non-goals)
  - [Goals](#goals)
  - [Non-Goals](#non-goals)
- [Background](#background)
- [Detailed Design](#detailed-design)
  - [Lore example](#lore-example)
  - [Proxy termination](#proxy-termination)
  - [As built in Phase 5](#as-built-in-phase-5)
  - [As built in Phase 6](#as-built-in-phase-6)
- [API / Interface Changes](#api--interface-changes)
  - [Contracts](#contracts)
- [Data Model](#data-model)
- [Testing Strategy](#testing-strategy)
  - [Exit tests](#exit-tests)
- [Migration / Rollout Plan](#migration--rollout-plan)
  - [Workload roadmap](#workload-roadmap)
- [Open Questions](#open-questions)
- [References](#references)
<!-- markdownlint-restore -->
<!--toc:end-->

<!--docz:overview:start-->
## Overview

A person delegating work, an OAuth client and the workload running that client may have different identities. Preserve all three. An authorization decision must say which actor is allowed to perform which verb on which resource under which grant.

<!--docz:overview:end-->

## Goals and Non-Goals

<!--docz:goals:start-->
### Goals

- Preserve the delegating person, the OAuth client and the workload as separate identities.
- Make every decision name the actor, verb, resource and grant.
- Deny by default, and let the registry rather than a tool argument declare the effect.
- Let workload attestation later constrain an existing grant without changing the tool function.

<!--docz:goals:end-->

<!--docz:non-goals:start-->
### Non-Goals

- Workload evidence in the first increment. OAuth comes first.
- Importing authzd, SpiceDB, OpenBao or a broker into the registry.
- Treating a JWT-SVID as an MCP OAuth token.
- Mutations without a durable intent record.

<!--docz:non-goals:end-->

<!--docz:background:start-->
## Background

Lore's gateway design is the source of the person-agent and service-agent split used below. See [Lore DESIGN-0003](https://github.com/donaldgifford/lore/blob/HEAD/docs/design/0003-mcp-gateway-agent-identity-policy-and-tools.md) and [SPIFFE concepts](https://spiffe.io/docs/latest/spiffe-about/spiffe-concepts/).

<!--docz:background:end-->

<!--docz:detailed-design:start-->
## Detailed Design

Construct the principal only inside trusted verification middleware. Copy mutable claims before sharing. Use a private context key. VerifiedWorkload records the attested SPIFFE ID, trust domain, proof type and validity bound. Never store a raw token, private key or SVID in an audit record. A workload with no delegation has no human subject.

Decision is deny by default, with a bounded reason code and optional policy revision. The registry declares the effect. A tool argument cannot change it. The host resolves a canonical target and enforces visibility again at the data boundary. A list operation uses a scoped query before pagination and aggregation. Do not retrieve everything and filter the returned page.

### Lore example

| Operation | Person's agent | Service agent | Execution authority |
| --- | --- | --- | --- |
| Search pull requests | Within personal visibility | Within installation grant | Lore scoped reader |
| Propose approval | Allowed with proposal scope | Only if explicitly permitted | Proposal store |
| Confirm proposal | Human UI only | Denied | Host login and confirmation |
| Execute approval | Denied directly | Only with current policy and grant | Dedicated GitHub App |

A proposal is a separate operation. Persist actor, target repository, pull request, exact head SHA, decision inputs, expiry and idempotency key. Re-fetch the current head and re-evaluate policy before executing. Invalidate stale proposals. A denied execute request must never silently create a proposal. Require a durable intent record before a mutation and reconcile ambiguous outcomes before retrying.

### Proxy termination

For proxy termination, accept identity evidence only through an authenticated, explicitly trusted hop that strips external identity headers and binds evidence to the request. Otherwise disable workload-required operations. Never treat a SPIFFE URI in a request argument as evidence. A JWT-SVID requires a separate verifier and audience contract. It does not automatically qualify as an MCP OAuth token.

### As built in Phase 5

`examples/lore` is this section's Lore example as a fixture, without workload evidence. It found four things the runtime does not do yet. They are described in [INV-0006](../investigation/0006-consumer-compatibility-repo-guardian-boop-lore-spt-and-bros.md).

- Only a read can be registered, so proposing is not a tool. The fixture answers the table above through a read that performs nothing.
- A tool call reaches the authorizer without its target or tenant, so the handler applies the repository scope.
- The verifier does not set a grant on the principal, and the audit event has no field for one.
- A catalog is per kind of caller, not per agent.

### As built in Phase 6

Step 2 of the workload roadmap and the binding of step 3 are built and proven locally. [INV-0007](../investigation/0007-spiffe-workload-evidence-and-where-tls-terminates.md) has the results.

- `workload/spiffe` verifies the X.509-SVID a peer presented, with go-spiffe, against the bundles the host accepts. `oauth/resource` asks it on every request, after the token verifies, and puts the result on the principal. It is given the TLS connection state and nothing else.
- A certificate that does not verify is refused with 403. A caller with none has no workload, and requiring one is the host's policy.
- The proxy rule above is implemented as its strict half. The host sees whoever terminated TLS with it. Evidence through a trusted hop is not implemented, so behind a terminating proxy a host leaves the verifier unset and denies what needs a workload.
- `examples/lore` binds a service agent's grant to one SPIFFE ID, matched exactly. The same token from another workload fails. Expiry, revocation, rotation and rebinding are tested.
- A replaced SVID stays good until it expires. Rotation is not revocation.
- The pilot was a disposable SPIRE in local Docker with workloads told apart by user ID. The isolated Talos workload, the Kubernetes attestor and a real mesh or ingress hop are not verified.
- A grant service is not built. The grant in `examples/lore` is a fixture in memory. It binds client, workload, a ceiling of tools and an expiry, and not a resource or a delegating person.

Step 4 was evaluated and not built. [INV-0008](../investigation/0008-broker-and-authzd-integration-after-the-workload-proof.md) has the reasons.

<!--docz:detailed-design:end-->

<!--docz:api-changes:start-->
## API / Interface Changes

### Contracts

```go
type Principal struct {
    Issuer, Subject, ClientID string
    Kind Kind
    Scopes []string
    Workload *VerifiedWorkload
    GrantID string
}

type Request struct {
    Principal Principal
    Tool, Permission, Resource, Tenant string
    Effect Effect
}

type Authorizer interface {
    Decide(context.Context, Request) (Decision, error)
}
```

<!--docz:api-changes:end-->

<!--docz:data-model:start-->
## Data Model

MCPKit stores nothing for policy. Hosts persist proposals and grants. The proposal fields are listed under the Lore example, and the grant binding fields are listed in step 3 of the workload roadmap.

<!--docz:data-model:end-->

<!--docz:testing:start-->
## Testing Strategy

### Exit tests

Run the same tool under two tenants, two issuers with identical subject strings and two workload IDs. Verify discovery, direct calls, resource reads and aggregate counts. Deny on missing policy, stale grant, wrong workload, revoked grant or identity mismatch. Verify a denied request leaves the backend call counter at zero.

<!--docz:testing:end-->

<!--docz:rollout:start-->
## Migration / Rollout Plan

### Workload roadmap

```mermaid
flowchart TD
    A[OAuth access token] --> C[Verified caller]
    B[SPIRE Workload API] --> D[Verified mTLS peer]
    C --> E[Grant binding]
    D --> E
    E --> F[Application policy]
    F --> G[Scoped operation]
    G --> H[Downstream credential broker]
```

1. **OAuth first.** Build a production-quality access-token boundary for human and service principals. Leave workload evidence absent. Require explicit deployment policy for either kind.
2. **Attestation pilot.** On an isolated Talos workload, use SPIRE-issued X.509-SVIDs and a maintained SPIFFE library to verify the TLS peer and trust bundle. Test two service identities, rotation, invalid trust domains and missing evidence. Validate which identity survives a mesh or ingress hop. A terminating proxy may identify only itself.
3. **Delegated execution.** A host grant service binds resource, client, actor, workload, allowed operations and expiry. Require an exact match and take the intersection of OAuth scope, grant and live policy. An agent with the right token on the wrong workload fails. Validate revocation before sensitive actions.
4. **External integrations.** An optional authzd/SpiceDB adapter can answer relationship checks. OpenBao or an egress broker can supply narrowly scoped downstream credentials. Keep these dependencies out of the registry. A workflow resuming after a grant expires must reauthorize.

<!--docz:rollout:end-->

<!--docz:open-questions:start-->
## Open Questions

- Which identity survives a mesh or ingress hop in the pilot environment, and where does TLS terminate? Answered for the general case in [INV-0007](../investigation/0007-spiffe-workload-evidence-and-where-tls-terminates.md): the identity of whoever terminates TLS with the host, so the client's survives TCP passthrough and nothing else. Still open for the pilot environment itself, which was not used.
- Are the broker and authzd integrations worth adding once the workload proof exists? Not yet, by [INV-0008](../investigation/0008-broker-and-authzd-integration-after-the-workload-proof.md). The owner decides.

<!--docz:open-questions:end-->

<!--docz:references:start-->
## References

- [Lore DESIGN-0003](https://github.com/donaldgifford/lore/blob/HEAD/docs/design/0003-mcp-gateway-agent-identity-policy-and-tools.md)
- [SPIFFE concepts](https://spiffe.io/docs/latest/spiffe-about/spiffe-concepts/)
- [DESIGN-0001](0001-runtime.md): where the authorizer sits in the request path
- [DESIGN-0002](0002-oauth-oidc.md): how the principal is verified

<!--docz:references:end-->
