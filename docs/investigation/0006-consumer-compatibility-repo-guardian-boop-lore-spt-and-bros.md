---
id: INV-0006
title: "Consumer compatibility: Repo Guardian, Boop, Lore, SPT and Bros"
status: Concluded
author: Donald Gifford
created: 2026-12-30
---

<!-- markdownlint-disable-file MD025 MD041 -->

# INV-0006: Consumer compatibility: Repo Guardian, Boop, Lore, SPT and Bros

<!--toc:start-->
<!-- markdownlint-capture -->
<!-- markdownlint-disable MD013 -->
- [Question](#question)
- [Hypothesis](#hypothesis)
- [Context](#context)
- [Approach](#approach)
- [Environment](#environment)
- [Findings](#findings)
  - [Summary](#summary)
  - [Repo Guardian](#repo-guardian)
  - [Boop](#boop)
  - [Lore](#lore)
  - [SPT](#spt)
  - [Bros](#bros)
  - [Clients](#clients)
- [Conclusion](#conclusion)
- [Recommendation](#recommendation)
- [References](#references)
<!-- markdownlint-restore -->
<!--toc:end-->

<!--docz:question:start-->
## Question

After Phase 5 of [IMPL-0001](../impl/0001-delivery.md), can every intended consumer use the runtime and the generator as they are? For each that cannot, what does it still need?

<!--docz:question:end-->

<!--docz:hypothesis:start-->
## Hypothesis

Repo Guardian and Boop can generate read tools from their contracts. Lore needs handwritten tools and a host policy. SPT and Bros are not far enough along to scope.

<!--docz:hypothesis:end-->

<!--docz:context:start-->
## Context

[RFC-0001](../rfc/0001-mcpkit.md) names six consumers. Phase 5 asks for a compatibility report before a release candidate is tagged, and for SPT's readiness and the Bros repository to be recorded before either integration is scoped.

Runtime results come from local fixtures. The Bros follow-up on 2026-12-31 was a private source review only. No live consumer was called. The Docz comparison is in [INV-0003](0003-docz-shaped-fixture-sdk-direct-and-mcpkit-handlers-compared.md) and is not repeated.

**Triggered by:** IMPL-0001 Phase 5

<!--docz:context:end-->

<!--docz:approach:start-->
## Approach

1. Generate bindings from an unmodified copy of each consumer's OpenAPI contract and serve them from an in-memory fake to the official client.
2. Where the consumer already generates models from the same contract, compare those models with the generated ones.
3. Where the consumer has no contract, write its tools by hand under the policy in [DESIGN-0003](../design/0003-policy-and-workloads.md).
4. For a consumer with nothing to run, read its repository at a recorded commit and say what exists.

<!--docz:approach:end-->

<!--docz:environment:start-->
## Environment

| Component | Version / Value |
| --------- | --------------- |
| mcpkit | branch `feat/impl-0001-delivery`, Phases 0 to 2, 4 and 5 |
| MCP Go SDK | v1.9.1, protocol 2026-07-28 |
| Client | the SDK's own client, in tests. No other client was run |
| donaldgifford/repo-guardian | `3324562040cc9e6628e4755fe6396910de7745f2` (contract copy) |
| donaldgifford/boop | `0bee40ea778b052554d0a2c532ad307e4779451b` (contract and model excerpt) |
| donaldgifford/lore | `217d5f2fde8f0abf6eaf50ab84777cda9bcf8164` (design reading only) |
| donaldgifford/spt | `43f8bcb5ced6a853b5687dc1cbabd9956f24b437` (repository reading only) |
| Bros | Private source review, 2026-12-31. No fixture or contract published. |
| Evidence | Local tests with synthetic data, and source reading |

<!--docz:environment:end-->

<!--docz:findings:start-->
## Findings

### Summary

| Consumer | Fixture | Works today | Still needed |
| --- | --- | --- | --- |
| Docz | `examples/doczshape` | Handwritten tools and resources, with its own token verification kept | See INV-0003 |
| Repo Guardian | `examples/guardian` | `getSummary` and `listRepositoryControls` generated and served | A run inside Repo Guardian itself |
| Boop | `examples/boop` | `listFindings` and `getRepositorySecurity` generated and served, with no generator change | A run inside Boop itself |
| Lore | `examples/lore` | Read tools in a catalog per kind of caller, under a host policy | An effect for proposing, a grant in the audit, workload evidence |
| SPT | none | Nothing to integrate yet | A contract and a running API |
| Bros | none | Source located and reviewed privately | Test client interoperability separately from optional binding generation |

### Repo Guardian

The contract has 19 operations and the binding file selects two. Both go past the first subset in [DESIGN-0004](../design/0004-generator.md), which is why the generator gives nullable values, a choice between objects and untyped values a Go form. The rest is recorded under Phase 4 of IMPL-0001.

The adapter builds the generated types directly from the fake's own records. Whether Repo Guardian's real storage types map as easily was not tested.

### Boop

The contract has 40 operations and the binding file selects two. The generator accepted both unchanged. Boop's enums are documented as open and declared as plain strings, so they generate as `string`.

Boop already generates models from this contract with oapi-codegen v2.8.0. An excerpt of them, at the same commit, is in the fixture, and the fake store takes and returns them.

- **Same JSON.** The two sets of models have the same properties, each holding the same kind of value, nullable and optional in the same places. This was compared property by property for both responses and for the 14 filters of `listFindings`.
- **Different Go types.** oapi-codegen writes `Id` and `RepoId` where mcpkit writes `ID` and `RepoID`, and `int` where mcpkit writes `int64` for an integer with no format. A host cannot pass its own types through. It maps them field by field, and the fixture's tests check that the mapping keeps the JSON for absent, null and zero values.
- **One difference in values.** Boop's model encodes a required list that was left nil as `null`. The contract does not allow that, so the adapter sends an empty list.
- **Model reuse inside the generated package.** The two tools return one generated `Finding`, not two.

A mapping from generated types to a host's existing ones is still the open question in DESIGN-0004. This fixture shows the cost of not having it: about 110 lines of mapping for two operations.

### Lore

Lore's gateway is a design and has no contract, so the tools are handwritten. The fixture has four read tools. `lore_search` and `lore_get_policy` are for both kinds of caller, `lore_list_inbox` is for a person's agent and `lore_list_queue` is for a service agent. The runtime's `Kinds` gives each kind its own listing.

The host's authorizer and the tests cover the exit tests of DESIGN-0003 that need no workload: two tenants, two issuers with the same subject string, counts taken after the scope, and denial on missing policy, a revoked grant, an expired grant and a mismatched identity, with no read of the store.

What Lore needs that the runtime does not have:

- **An effect other than a read.** Lore's `lore_propose_sweep` stores a draft for a person to confirm. It cannot be registered: the runtime rejects every effect but a read, and registering it as a read would tell clients it changes nothing. The fixture keeps proposals as stored data and answers what policy would allow through `lore_get_policy`, which performs nothing. Lore's write tools are out for the same reason.
- **The target of a tool call in the policy request.** `identity.Request` carries no resource or tenant for a tool call, so the authorizer decides per tool and each handler applies the repository scope. That works, and it means a host can forget to.
- **The grant in the audit.** `Principal.GrantID` is never set by the verifier, and the audit event has no grant field. The audit names the actor and the policy revision, and not the grant a service agent ran under.
- **A catalog per agent.** A catalog is per kind. An agent whose ceiling leaves out a tool is still shown it, and is denied when it calls.

### SPT

Not ready. At the commit above the repository is a scaffold and a set of designs:

- The only Go source is `cmd/spt/main.go`. `internal/` holds a placeholder.
- There is no OpenAPI document. The decision to have one, SPT's ADR-0006, is Proposed, and the API design, its DESIGN-0006, is a Draft.
- Its five implementation plans are Drafts with none of their 276 tasks checked.
- The API design plans `GET /runs`, `GET /runs/{workflow_id}` and `GET /runs/{workflow_id}/journal`, each with an `operationId`. Those are the workflow status reads RFC-0001 has in mind. Nothing in SPT's documents mentions MCP.
- Its `go.mod` says `go 1.27.3`. That is above this module's floor and is no obstacle to SPT importing it.

The planned reads look like the shape the generator supports: GET, query parameters and a JSON object. That cannot be checked until the contract exists.

### Bros

The owner identified the private project on 2026-12-31. A source review confirmed an existing API contract. Its location, schemas and operational details stay private. The discovery question is closed. Compatibility remains untested.

There are two independent questions.

- **As a client**, can Bros use a read tool served by mcpkit? Try one synthetic resource with an allowed request and a denied request. Record client and protocol versions and check that the denied call never reaches the handler. Generating bindings from the Bros API would tell us nothing about this direction.
- **As a server**, if there is demand for one, can a selected read operation use the generator? Run that check in the private project and compare the result with its host types. Keep writes out of this check.

Neither trial ran in this investigation. No new runtime or generator requirement follows from locating the project.

### Clients

Only the SDK's own client was run. No other client, by name or version, has been tried against any fixture, so none is reported as supported or unsupported.

<!--docz:findings:end-->

<!--docz:conclusion:start-->
## Conclusion

**Answer:** No, not every one. Repo Guardian and Boop can generate and serve read tools from their contracts as they are today, and a host that already has models keeps them behind a small adapter. Lore's read catalogs work under a host policy, and its proposals and writes wait on the runtime. SPT has nothing to integrate yet. The owner identified Bros privately. The inventory is complete for this phase. Bros has no tested client or server result.

<!--docz:conclusion:end-->

<!--docz:recommendation:start-->
## Recommendation

- Start with a private client trial for Bros when the first use case is selected. Report only synthetic, shareable evidence here.
- Revisit SPT when its repository has an OpenAPI document and the `runs` operations are implemented. Its own Phase 3 plan covers the API.
- Decide whether a proposing effect belongs in the runtime before Lore is scoped. DESIGN-0003 ties any mutation to a durable intent record, and Phase 6 keeps writes off.
- Consider carrying the grant into the audit event when the verifier can supply one.
- Leave the mapping to host types open until a second host asks for it. One adapter of this size does not justify it.
- Run each fixture's two tools inside the real consumer, on a branch of that consumer, when a consumer change is requested. Nothing here replaces that.

<!--docz:recommendation:end-->

<!--docz:references:start-->
## References

- [IMPL-0001](../impl/0001-delivery.md): Phase 5
- [RFC-0001](../rfc/0001-mcpkit.md): the consumers
- [DESIGN-0003](../design/0003-policy-and-workloads.md) and [DESIGN-0004](../design/0004-generator.md)
- [INV-0003](0003-docz-shaped-fixture-sdk-direct-and-mcpkit-handlers-compared.md): the Docz comparison
- [examples/guardian](../../examples/guardian), [examples/boop](../../examples/boop) and [examples/lore](../../examples/lore): the fixtures, each with a `SOURCE.md`
- [Lore DESIGN-0003](https://github.com/donaldgifford/lore/blob/217d5f2fde8f0abf6eaf50ab84777cda9bcf8164/docs/design/0003-mcp-gateway-agent-identity-policy-and-tools.md)
- [SPT DESIGN-0006](https://github.com/donaldgifford/spt/blob/43f8bcb5ced6a853b5687dc1cbabd9956f24b437/docs/design/0006-api-the-openapi-contract-authentication-and-clients.md)

<!--docz:references:end-->
