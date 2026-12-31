---
id: INV-0008
title: "Broker and authzd integration after the workload proof"
status: Concluded
author: Donald Gifford
created: 2026-12-30
---

<!-- markdownlint-disable-file MD025 MD041 -->

# INV-0008: Broker and authzd integration after the workload proof

<!--toc:start-->
<!-- markdownlint-capture -->
<!-- markdownlint-disable MD013 -->
- [Question](#question)
- [Hypothesis](#hypothesis)
- [Context](#context)
- [Approach](#approach)
- [Environment](#environment)
- [Findings](#findings)
  - [Where a relationship adapter would attach](#where-a-relationship-adapter-would-attach)
  - [What happens when policy is down](#what-happens-when-policy-is-down)
  - [Where a broker would attach](#where-a-broker-would-attach)
  - [Writes](#writes)
  - [What is missing](#what-is-missing)
- [Conclusion](#conclusion)
- [Recommendation](#recommendation)
- [References](#references)
<!-- markdownlint-restore -->
<!--toc:end-->

<!--docz:question:start-->
## Question

Now that a host can verify the workload behind a request, is it worth adding an authzd or SpiceDB adapter for relationship checks and a broker for downstream credentials? May writes be turned on?

<!--docz:question:end-->

<!--docz:hypothesis:start-->
## Hypothesis

Both fit behind interfaces the runtime already has, so neither needs a change to the registry. Neither is useful yet, because the runtime does not tell policy what a tool call is about and no tool calls another service. Writes stay off because nothing has tested recovery.

<!--docz:hypothesis:end-->

<!--docz:context:start-->
## Context

[IMPL-0001](../impl/0001-delivery.md) Phase 6 asks for this evaluation only after the workload proof, and for writes to stay off until host policy and recovery are tested. [DESIGN-0003](../design/0003-policy-and-workloads.md) lists the integrations as the last step of the workload roadmap, keeps them out of the registry, and asks whether they are worth adding.

The proof is [INV-0007](0007-spiffe-workload-evidence-and-where-tls-terminates.md). It is local: a synthetic authority and a disposable SPIRE, not a cluster.

This is an evaluation of mcpkit's side only. No repository named authzd is visible under the owner's account or the organizations that could be listed, and the design names OpenBao or an egress broker without choosing one. Neither system was read or run.

**Triggered by:** IMPL-0001 Phase 6

<!--docz:context:end-->

<!--docz:approach:start-->
## Approach

1. Find where each integration would attach in the runtime as built, and what it would be given there.
2. Check what the runtime does when policy fails, since a remote policy service can be down.
3. List what each integration would need that the runtime does not provide.
4. Check every place a write is refused, and whether the two conditions for turning writes on are met.

Nothing was built. Each statement below is from the code and tests at the commit this document was written on.

<!--docz:approach:end-->

<!--docz:environment:start-->
## Environment

| Component | Version / Value |
| --------- | --------------- |
| mcpkit | branch `feat/impl-0001-delivery`, after Phase 6 tasks 1 and 2 |
| authzd | Not found. Not read. |
| Broker | Not chosen. Not read. |
| Evidence | Reading of this repository's code and its existing tests. No integration was run. |

<!--docz:environment:end-->

<!--docz:findings:start-->
## Findings

### Where a relationship adapter would attach

`identity.Authorizer` is the place. It has one method, `Decide`, which receives the request context and an `identity.Request` and returns a decision with a bounded reason and a policy revision. The registry takes any implementation. `examples/lore` supplies its own, so a host can already put a remote policy service behind it without the runtime importing anything.

| The adapter would need | What the runtime gives it today |
| --- | --- |
| The subject | Issuer, subject, client ID, kind and the verified workload. Enough to name a subject. |
| The permission | The permission the tool was registered with. |
| The object | Nothing for a tool call. `Request.Resource` is set to the URI for a resource read and is empty for a tool call. `Request.Tenant` is never set. |
| A deadline | The request context is passed to `Decide`. |
| A place for a consistency token | `Decision.PolicyRevision` reaches the audit event. |
| A decision cache | None. `Decide` runs on every call. |

The missing object is what matters. A relationship check asks whether a subject may act on an object. For a tool call the authorizer can only answer whether the subject may use the tool at all. `examples/lore` shows the consequence: its authorizer gates the tool, and each handler asks the policy for the caller's repositories and scopes the query itself. A SpiceDB check per object would have to live in the handler or the store too, where the runtime does not audit it.

A list is a second case. Checking each row after reading it is the pattern DESIGN-0003 forbids. A relationship system answers a list with a lookup of the objects a subject may see, which belongs in the host's query, not in `Decide`.

### What happens when policy is down

An error from `Decide` denies the call with the reason `policy_unavailable`, even if the returned decision said allowed, and the error text is not recorded. A test in the root package covers it. A remote adapter that times out therefore fails closed without further work.

### Where a broker would attach

In the handler, which is host code. A handler gets the verified principal from the context and would ask the broker for a credential for that principal.

- The caller's access token does not reach a handler. The principal carries no token and no raw claims, by design, so a host cannot forward it downstream. A broker would authenticate the host, by the host's own identity, and be told who the caller is.
- The verified workload is on the principal, so a broker call can be refused unless the grant's workload is present. That is what the proof added.
- No tool in this repository calls another service. Every example reads an in-memory store. A broker has nothing to issue a credential for until a tool does.
- The broker's main use in the design is the write path: Lore executing an approval as its own GitHub App. Writes are off.

### Writes

A write is refused in three places, each with a test:

| Place | Behaviour |
| --- | --- |
| Registration | `AddTool` accepts no effect but `read`. |
| Policy | The scope authorizer and Lore's policy deny a request whose effect is not `read`. |
| Generator | Binding format 1 rejects any effect but `read`. |

The plan's two conditions for turning them on:

| Condition | State |
| --- | --- |
| Host policy tested | Met with fixtures. `examples/lore` tests a host policy with kinds, grants, expiry, revocation and a workload binding. Not tested against a real consumer. |
| Recovery tested | Not met. Nothing here implements or tests a durable intent record, an idempotency key, or reconciling an ambiguous outcome before a retry. DESIGN-0003 requires all three before a mutation. |

Writes stay off. No code was changed for this evaluation.

### What is missing

Before a relationship adapter is worth building:

- A canonical target, and a tenant where there is one, on `identity.Request` for tool calls. [INV-0006](0006-consumer-compatibility-repo-guardian-boop-lore-spt-and-bros.md) recorded the same gap from Lore's side.
- The grant on the principal and in the audit event. `Principal.GrantID` exists and nothing sets it.
- The authzd repository or its API, to see what a check and a lookup look like and what they cost.

Before a broker is worth building:

- A tool that calls another service, with a named downstream.
- A choice of broker, and how the host authenticates to it.
- For the write path: write effects and tested recovery.

For both:

- The workload proof repeated on the isolated cluster. A broker that issues credentials on workload evidence should rest on more than a local trial.

<!--docz:findings:end-->

<!--docz:conclusion:start-->
## Conclusion

Both integrations fit the runtime as built: a relationship adapter behind `identity.Authorizer`, which already fails closed, and a broker inside a handler, which already has the verified workload. Neither needs the registry to import anything. Neither would do useful work today. An adapter cannot be asked about an object the runtime does not name, and a broker has no downstream call to serve while every tool reads a fixture and writes are off.

**Answer:** No, not yet. The seams exist and the need does not.

<!--docz:conclusion:end-->

<!--docz:recommendation:start-->
## Recommendation

- Do not add either integration now.
- First give policy the target of a tool call. That is a runtime change with a design question of its own: how a tool declares which argument names its object.
- Then set the grant on the principal and in the audit event.
- Keep writes off until a design for intent records and reconciliation exists and is tested. That work is larger than either integration.
- The owner decides whether to build either, and has to name the authzd repository and the broker before they can be evaluated from their side.

<!--docz:recommendation:end-->

<!--docz:references:start-->
## References

- [DESIGN-0003](../design/0003-policy-and-workloads.md): the workload roadmap and the rule that these stay out of the registry
- [INV-0007](0007-spiffe-workload-evidence-and-where-tls-terminates.md): the workload proof this follows
- [INV-0006](0006-consumer-compatibility-repo-guardian-boop-lore-spt-and-bros.md): the same runtime gaps, found from Lore's side
- [identity/identity.go](../../identity/identity.go): the authorizer contract and the request it receives
- [examples/lore/policy.go](../../examples/lore/policy.go): a host policy behind that contract
- [SpiceDB concepts](https://authzed.com/docs/spicedb/concepts/relationships): checks and lookups
- [OpenBao](https://openbao.org/docs/): the broker the design names

<!--docz:references:end-->
