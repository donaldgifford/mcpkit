---
id: IMPL-0001
title: "MCPKit implementation order"
status: Paused
author: Donald Gifford
created: 2026-12-30
---

<!-- markdownlint-disable-file MD024 MD025 MD041 -->

# IMPL-0001: MCPKit implementation order

<!--toc:start-->
<!-- markdownlint-capture -->
<!-- markdownlint-disable MD013 -->
- [Objective](#objective)
- [Scope](#scope)
  - [In Scope](#in-scope)
  - [Out of Scope](#out-of-scope)
- [Implementation Phases](#implementation-phases)
  - [Phase 0: Establish the baseline](#phase-0-establish-the-baseline)
    - [Tasks](#tasks)
    - [Success Criteria](#success-criteria)
  - [Phase 1: Protect the first reader](#phase-1-protect-the-first-reader)
    - [Tasks](#tasks-1)
    - [Success Criteria](#success-criteria-1)
  - [Phase 2: Docz compatibility and external OIDC](#phase-2-docz-compatibility-and-external-oidc)
    - [Tasks](#tasks-2)
    - [Success Criteria](#success-criteria-2)
  - [Phase 3: Reusable authorization server](#phase-3-reusable-authorization-server)
    - [Tasks](#tasks-3)
    - [Success Criteria](#success-criteria-3)
  - [Phase 4: Generator and Repo Guardian](#phase-4-generator-and-repo-guardian)
    - [Tasks](#tasks-4)
    - [Success Criteria](#success-criteria-4)
  - [Phase 5: Second consumers](#phase-5-second-consumers)
    - [Tasks](#tasks-5)
    - [Success Criteria](#success-criteria-5)
  - [Phase 6: Workload proof](#phase-6-workload-proof)
    - [Tasks](#tasks-6)
    - [Success Criteria](#success-criteria-6)
- [File Changes](#file-changes)
- [Testing Plan](#testing-plan)
- [Dependencies](#dependencies)
- [References](#references)
<!-- markdownlint-restore -->
<!--toc:end-->

<!--docz:objective:start-->
## Objective

Each phase should leave a runnable example and a reviewable change. The numbered order is the default. Issuer extraction is independent of generator work once resource protection passes. An unavailable external environment blocks its own verification only.

**Implements:** [RFC-0001](../rfc/0001-mcpkit.md) and [ADR-0001](../adr/0001-repository-and-sdk.md)

<!--docz:objective:end-->

<!--docz:scope:start-->
## Scope

<!--docz:in-scope:start-->
### In Scope

- The module baseline, an SDK-only test server and recorded Docz reference behavior
- Resource protection for two test resources that share one disposable issuer
- A Docz-shaped compatibility fixture and a disposable Keycloak trial
- The optional issuer adapter against test storage
- The generator, with Repo Guardian, Boop and Lore fixtures
- A workload identity proof in an isolated environment

<!--docz:in-scope:end-->

<!--docz:out-of-scope:start-->
### Out of Scope

- Changes to consumer repositories. Keep them separate.
- The actual Docz migration, which is authorized and reviewed separately
- Production credentials and production issuance, which needs a security review first
- Write effects, until host policy and recovery are tested

<!--docz:out-of-scope:end-->
<!--docz:scope:end-->

## Implementation Phases

A phase is complete when all its tasks are checked off and its success criteria are met. Check a task only for a verified result.

<!--docz:phase:start-->
### Phase 0: Establish the baseline

<!--docz:tasks:start-->
#### Tasks

- [x] Inspect local instructions, existing module files and CI. Choose a Go version compatible with the first consumers. Record exact source revisions and stable SDK release notes. Recorded in [INV-0001](../investigation/0001-phase-0-baseline-toolchain-sdk-and-reference-revisions.md).
- [x] Create a root module and CI checks if absent. Add an SDK-only stateless test server and a disposable client. Demonstrate one successful call and one invalid input.
- [x] Record Docz's existing protocol, OAuth routes, six tool schemas and resource templates from source or captured synthetic fixtures. Mark unverified behavior explicitly. Recorded in [INV-0002](../investigation/0002-docz-reference-behavior-protocol-oauth-routes-tools-and.md).

<!--docz:tasks:end-->

<!--docz:criteria:start-->
#### Success Criteria

- A clean checkout can run the baseline without credentials.
- Keep consumer changes separate.

<!--docz:criteria:end-->
<!--docz:phase:end-->

---

<!--docz:phase:start-->
### Phase 1: Protect the first reader

Read [runtime](../design/0001-runtime.md), [OAuth](../design/0002-oauth-oidc.md) and [verification](../design/0005-verification.md).

<!--docz:tasks:start-->
#### Tasks

- [x] Implement minimal identity, registry, HTTP construction, metadata, bearer verification, read-only policy and audit hooks.
- [x] Mount two test resources under distinct canonical URLs. Share one disposable issuer and configure separate permissions. Include a handwritten scoped tool and one resource read.
- [x] Exercise discovery, audience rejection, ID token rejection, missing scope, hidden objects, cancellation and redaction. Add an executable example with synthetic data.

<!--docz:tasks:end-->

<!--docz:criteria:start-->
#### Success Criteria

- The access matrix passes under concurrency and rejected calls never reach storage.
- This is the first useful implementation milestone.

<!--docz:criteria:end-->
<!--docz:phase:end-->

---

<!--docz:phase:start-->
### Phase 2: Docz compatibility and external OIDC

<!--docz:tasks:start-->
#### Tasks

- [x] Implement telemetry, shared limiter injection, typed errors and fixed versus caller-dependent catalog rules.
- [x] Build a Docz-shaped fixture. Compare old and new HTTP behavior. Keep the existing issuer behind a host verifier adapter. Verified locally against a reconstruction of Docz written from its source, with synthetic data; not against a running Docz ([INV-0003](../investigation/0003-docz-shaped-fixture-sdk-direct-and-mcpkit-handlers-compared.md)).
- [x] Run a disposable Keycloak trial for service credentials and interactive authorization separately. Record resource indicator and client registration results. Verified live against a local disposable Keycloak 26.7.3, with the interactive flow driven by a test and not by an MCP client ([INV-0004](../investigation/0004-keycloak-trial-service-credentials-interactive-authorization.md)).

<!--docz:tasks:end-->

<!--docz:criteria:start-->
#### Success Criteria

- Local parity is demonstrated.
- Label live interoperability pending if no environment is available.
- Authorize and review an actual Docz migration separately.

<!--docz:criteria:end-->
<!--docz:phase:end-->

---

<!--docz:phase:start-->
### Phase 3: Reusable authorization server

<!--docz:tasks:start-->
#### Tasks

- [x] Inventory Docz's client metadata, consent, token, refresh and revocation behavior. Compare maintained engines and record an ADR. Inventory from source in [INV-0005](../investigation/0005-docz-issuer-inventory-clients-consent-tokens-refresh-and.md); comparison in [ADR-0002](../adr/0002-oauth-engine-for-the-optional-issuer.md), which is Proposed and awaits the owner's decision.
- [ ] Implement the optional issuer adapter against test storage and host login callbacks. Test redirect rules, S256, scope narrowing, code replay, revocation, rotation and concurrent redemption. **deferred - human required:** the owner deferred the issuer on 2026-12-30 because no consumer needs one. Docz keeps its own, and the others can use an external identity provider with `oauth/resource`. Reopen when a consumer needs its own login and consent. [ADR-0002](../adr/0002-oauth-engine-for-the-optional-issuer.md) keeps the engine comparison and stays Proposed; its recommended engine would need the module's Go floor raised to 1.27.
- [ ] Rehearse rollback with outstanding grants and retained signing keys. Require a security review before production issuance. **deferred - human required:** depends on the issuer adapter above, which the owner deferred, and the security review is a human step.

<!--docz:tasks:end-->

<!--docz:criteria:start-->
#### Success Criteria

- The browser fixture works across two instances with shared state. Not met: deferred with the adapter, by the owner's decision.
- Do not block Phase 4 on an engine decision. Phase 4 proceeds.

<!--docz:criteria:end-->
<!--docz:phase:end-->

---

<!--docz:phase:start-->
### Phase 4: Generator and Repo Guardian

Read [generator](../design/0004-generator.md).

<!--docz:tasks:start-->
#### Tasks

- [x] Implement validate, generate and check. Start with getSummary, then listRepositoryControls. **Verified locally** on a copy of the Repo Guardian contract (`examples/guardian/api`, source commit recorded beside it): all three commands run, the generated package compiles and its generated contract test passes. The contract goes past the design's first subset in both operations, so nullable values, a choice between objects and untyped values each got an explicit Go form; every other choice between schemas is rejected with its location.
- [x] Add golden files, negative cases and a compiled consuming fixture. Use a scoped service fake with a call counter and distinct results. **Verified locally, synthetic.** The golden files are the two committed generated packages, compared byte for byte and also compiled and run: `internal/gen/shapes` (a synthetic contract with every supported shape) and `examples/guardian` (the Repo Guardian contract behind a host adapter over a scoped in-memory fleet that counts its reads). Both are called through the official client. Forty rejected contract shapes have golden findings with positions. Negative controls: a no-op generated handler and a loosened bound each failed the suites.
- [x] Validate a second generation produces no diff and a newly added REST endpoint stays hidden. **Verified locally.** Generating twice from scratch gives the same bytes for both committed fixtures, and `just generate` run twice leaves the working tree unchanged. Reversing every mapping in the contract, or the order of the tool blocks, changes nothing. Adding a read and a mutation to either contract changes no byte of the output, so the compiled package still lists the selected tools only; selecting the new read is what exposes it. A field added to a response a tool returns is reported as out of date. Negative controls: unsorted fields and a per-run value in the header each failed these tests.

<!--docz:tasks:end-->

<!--docz:criteria:start-->
#### Success Criteria

- The official client receives real adapter data and a missing adapter fails visibly. **Met locally, synthetic.** In `examples/guardian` the official client's results are the in-memory fleet's own records, per caller, through the generated bindings. A host mounted without an adapter fails at startup with the generated package's error and serves nothing. Nothing was run against Repo Guardian itself.

<!--docz:criteria:end-->
<!--docz:phase:end-->

---

<!--docz:phase:start-->
### Phase 5: Second consumers

<!--docz:tasks:start-->
#### Tasks

- [x] Add Boop listFindings and getRepositorySecurity fixtures. Verify existing generated model reuse where practical. **Verified locally, synthetic.** `examples/boop` generates both operations from an unmodified copy of Boop's contract (source commit recorded beside it) with no change to the generator, and serves them to the official client from a scoped in-memory store that counts its reads. Model reuse was checked two ways. The two tools share one generated `Finding`. And an excerpt of Boop's own oapi-codegen models (same commit) is what the store takes and returns: tests show the two sets of models describe the same JSON, property by property, and that the adapter's field-by-field mapping keeps it, including absent, null and zero values. They are different Go types (`Id` and `ID`, `int` and `int64`), so a host maps between them; it cannot pass its own types through. One difference is recorded: Boop's model encodes a required list left nil as null, and the adapter sends an empty list. Negative controls: a dropped field, a lost optional number, a dropped filter and a changed tag in the host's model each failed the suites. Nothing was run against Boop itself.
- [x] Add separate Lore person and service catalogs following [policy](../design/0003-policy-and-workloads.md). Use proposal fixtures only. **Verified locally, synthetic.** `examples/lore` serves handwritten read tools named after Lore's gateway design (commit recorded beside it): a person's agent and a service agent each list their own catalog, and the other kind's tool is answered like one that does not exist. The host's own authorizer knows people by issuer and subject and service agents by declared client, with a ceiling and a grant. Through the official client the tests cover two tenants, both kinds, two issuers with the same subject string, counts and pages taken after the scope, and the design's table through `lore_get_policy` over stored proposal fixtures (confirmed, unconfirmed, expired, stale head, none). A revoked grant, an expired grant, an undeclared service client, a tool above the ceiling, an unknown person and a person named like an agent are each denied with the reason and policy revision in the audit and no read of the store; a revocation also stops an open connection. The proposals are unchanged after every case. Negative controls: six changes to the policy, the store and the tools each failed the suites. **Not built:** Lore's proposing tool and its write tools, because the runtime accepts no effect but a read. **Not exercised:** workload identity (Phase 6) and resource reads. Two runtime limits were found: `identity.Request` carries no resource or tenant for a tool call, so repository scope is applied in the handler; and `Principal.GrantID` is never set and the audit event has no grant field, so the audit names the actor and the policy revision and not the grant.
- [ ] Record SPT readiness and verify the correct Bros repository before scoping either integration. **deferred - human required:** no repository named Bros is visible under `donaldgifford` or its organizations, so the owner has to name it. The other half is done: SPT's readiness is recorded in [INV-0006](../investigation/0006-consumer-compatibility-repo-guardian-boop-lore-spt-and-bros.md). It is not ready: at the commit read it has designs and a scaffold, no OpenAPI document and no API. Neither integration was scoped.

<!--docz:tasks:end-->

<!--docz:criteria:start-->
#### Success Criteria

- The runtime requires no consumer-specific imports. **Met.** Phase 5 changed no runtime package: the three fixtures are under `examples/` and use the public API only. `just deps-check` now fails if a runtime package depends on an example or on a consumer's module.
- Publish a compatibility report before tagging a candidate. **Written, not yet complete.** [INV-0006](../investigation/0006-consumer-compatibility-repo-guardian-boop-lore-spt-and-bros.md) is in the repository and stays Open until the Bros repository is named. No candidate was tagged; tags belong to the release train.

<!--docz:criteria:end-->
<!--docz:phase:end-->

---

<!--docz:phase:start-->
### Phase 6: Workload proof

<!--docz:tasks:start-->
#### Tasks

- [x] Verify two SPIFFE identities in an isolated environment and document where TLS terminates. **Verified locally: synthetic, and live against a disposable SPIRE. Not on a cluster.** `workload/spiffe` verifies the X.509-SVID a peer presented, against the bundles the host accepts and at the host's clock, on every request; resource protection puts the result on the principal and in the audit. Synthetic: nine certificates a listener accepts are refused, an SVID that expires on an open connection is refused on the next request, and one client reaching one resource four ways is seen as itself directly and through TCP passthrough, as the proxy behind one that terminates TLS with its own SVID, and as nobody behind one with none, whatever identity headers come with it. A certificate that does not verify is answered 403 and never served as a caller with no workload. Live: `just spire-trial` starts SPIRE 1.17.0 in local Docker, and two copies of one program with one token, told apart by SPIRE only by the user they run as, are each named by the handler and the audit with their own SPIFFE ID; a process with no entry gets no identity and a certificate SPIRE did not issue is refused. Negative controls: four changes to the code and the setup each failed the tests. [INV-0007](../investigation/0007-spiffe-workload-evidence-and-where-tls-terminates.md) is the write-up and says where TLS terminates. **Not verified:** the isolated Talos workload DESIGN-0003 plans, the Kubernetes attestor, and a real mesh or ingress hop; the agent doing this work may not deploy to a cluster. **Changed for existing code:** `mcptest.Network` servers now request a client certificate, a workload set by a host's own token verifier is dropped, and go-spiffe is a new dependency that raised several minimum versions.
- [x] Bind an OAuth grant to one workload. Prove the other workload is denied with the same token. Test expiry, revocation and identity rotation. **Verified locally: synthetic, and live against a disposable SPIRE. Not on a cluster.** A service agent's grant in `examples/lore` can name one workload by SPIFFE ID, matched exactly in the host's policy. Synthetic, through the official client with one token string: the bound workload is served directly and through TCP passthrough; another workload, the same name in another accepted trust domain, no certificate, and the bound workload behind either kind of terminating proxy are denied with the reason and the workload seen in the audit and no read of the store; a certificate naming the bound workload from the wrong key is answered 403 before the policy. An SVID that expires stops the grant on its open connection and a rotated one restores it; revocation and the grant's own expiry deny the bound workload with fresh evidence; rebinding moves the grant on an open connection. Live, with a one-rule policy in the test: SPIRE's second workload is denied with the first one's token, and the first is served again after SPIRE replaced its 60 second SVID. **Finding:** the replaced SVID was accepted until it expired and refused after, so rotation is not revocation. Negative controls: six changes to the policy and the trial each failed the tests. Results are in [INV-0007](../investigation/0007-spiffe-workload-evidence-and-where-tls-terminates.md). **Not verified:** Lore's own policy against SPIRE-issued certificates, a stored grant, and anything on a cluster.
- [x] Evaluate broker and authzd integration only after proof. Keep writes off until host policy and recovery are tested. **Evaluated from mcpkit's side, by reading its code and tests. authzd and the broker themselves were not read, and nothing was built.** [INV-0008](../investigation/0008-broker-and-authzd-integration-after-the-workload-proof.md) answers DESIGN-0003's open question with "not yet". Both fit the runtime as built: a relationship adapter behind `identity.Authorizer`, where a failing policy already denies with `policy_unavailable`, and a broker inside a handler, which has the verified workload and never the caller's token. Neither would do useful work today: the authorizer is given no target for a tool call, so it cannot be asked about an object, and no tool calls another service. Writes stay off. They are refused at registration, in policy and in the generator, each with a test; one for Lore's policy was added here. Host policy is tested with fixtures. Recovery is not: nothing implements or tests an intent record, an idempotency key or reconciliation. **The owner's:** no repository named authzd is visible and no broker is chosen, so the owner has to name both before they can be evaluated from their side, and decides whether to build either. The proof this follows is local, not on a cluster.

<!--docz:tasks:end-->

<!--docz:criteria:start-->
#### Success Criteria

- Evidence identifies the actual requesting workload and loss of that evidence fails closed. **Met locally: synthetic, and live against a disposable SPIRE. Not on a cluster.** The handler and the audit name the workload whose key completed TLS with the host, for two workloads with one token. Loss fails closed three ways: a certificate that does not verify or has expired is answered 403; a caller with no certificate, or behind a proxy that terminates TLS, has no workload or the proxy's, and a grant bound to a workload denies it; and an error from the host's policy denies. A host that binds no grant to a workload serves callers without one, which is the host's choice. [INV-0007](../investigation/0007-spiffe-workload-evidence-and-where-tls-terminates.md) lists what is not verified, first of all the isolated Talos workload the design plans. **Live testing on a cluster is deferred by the owner (2026-12-30):** no consumer uses workload evidence yet and there is no environment to test it in. The code ships as built; do not rely on it in a deployment until that trial is run.

<!--docz:criteria:end-->
<!--docz:phase:end-->

---

<!--docz:file-changes:start-->
## File Changes

Paths follow the dependency table in [ADR-0001](../adr/0001-repository-and-sdk.md). Exact files are decided in each phase.

| File | Action | Phase | Description |
| ---- | ------ | ----- | ----------- |
| go.mod, CI | Modify | 0 | SDK pin and baseline checks |
| root package | Create | 1 | Registry, policy dispatch, HTTP construction |
| identity/ | Create | 1 | Verified caller and authorization contracts |
| oauth/resource/ | Create | 1 | Metadata, challenge, token verification |
| mcptest/ | Create | 1 | Disposable issuer and test clients |
| examples/ | Create | 1 | Executable example with synthetic data |
| telemetry/ | Create | 2 | Optional observers |
| oauth/issuer/ | Create | 3 | Optional authorization server integration |
| cmd/mcpkit/, internal/gen/ | Create | 4 | CLI, HCL, operation selection, emission |
| workload/spiffe/ | Create | 6 | Optional verification of a TLS peer's X.509-SVID |

<!--docz:file-changes:end-->

<!--docz:testing:start-->
## Testing Plan

[DESIGN-0005](../design/0005-verification.md) defines the fixtures and the access matrix. Run these once the module exists, and record any check that is unavailable:

```sh
go version
go list -m all
go test ./...
go test -race ./...
go vet ./...
git diff --check
git status --short
```

At Phase 4 add generated fixture compilation and a second generation with a byte-for-byte comparison. A successful build alone cannot detect a no-op handler.

<!--docz:testing:end-->

<!--docz:dependencies:start-->
## Dependencies

- The official MCP Go SDK. The review baseline is v1.9.1 with protocol 2026-07-28. Verify current stable releases before pinning.
- A Go version compatible with the first consumers.
- Reference sources: Docz, Repo Guardian, Boop and Lore. Record the commit used for each fixture.
- A disposable Keycloak realm for Phase 2. Its absence blocks only the live interoperability result.
- An isolated SPIRE environment for Phase 6.

<!--docz:dependencies:end-->

<!--docz:references:start-->
## References

- [RFC-0001](../rfc/0001-mcpkit.md) and [ADR-0001](../adr/0001-repository-and-sdk.md)
- [DESIGN-0001](../design/0001-runtime.md): runtime
- [DESIGN-0002](../design/0002-oauth-oidc.md): OAuth
- [DESIGN-0003](../design/0003-policy-and-workloads.md): policy and workloads
- [DESIGN-0004](../design/0004-generator.md): generator
- [DESIGN-0005](../design/0005-verification.md): verification
- [Agent handoff](../../MCPKIT-HANDOFF.md)

<!--docz:references:end-->
