---
id: DESIGN-0005
title: "Observability, compatibility and rollout"
status: Approved
author: Donald Gifford
created: 2026-12-30
---

<!-- markdownlint-disable-file MD025 MD041 -->

# DESIGN-0005: Observability, compatibility and rollout

<!--toc:start-->
<!-- markdownlint-capture -->
<!-- markdownlint-disable MD013 -->
- [Overview](#overview)
- [Goals and Non-Goals](#goals-and-non-goals)
  - [Goals](#goals)
  - [Non-Goals](#non-goals)
- [Background](#background)
- [Detailed Design](#detailed-design)
  - [Instrumentation](#instrumentation)
- [API / Interface Changes](#api--interface-changes)
- [Data Model](#data-model)
- [Testing Strategy](#testing-strategy)
  - [Test identities](#test-identities)
- [Migration / Rollout Plan](#migration--rollout-plan)
  - [Rollout](#rollout)
  - [Release evidence](#release-evidence)
- [Open Questions](#open-questions)
- [References](#references)
<!-- markdownlint-restore -->
<!--toc:end-->

<!--docz:overview:start-->
## Overview

Use mcptest to run the same contract against handwritten and generated tools. Start an in-process HTTPS resource and a disposable issuer with separate test keys. Use the official SDK client for normal calls and raw HTTP fixtures for metadata, challenge headers and protocol errors. Never require production access for CI.

<!--docz:overview:end-->

## Goals and Non-Goals

<!--docz:goals:start-->
### Goals

- Run the same contract against handwritten and generated tools.
- Never require production access for CI.
- Keep synthetic fixture results separate from real provider results in release evidence.
- Keep secrets and caller data out of metrics, logs and audit records.

<!--docz:goals:end-->

<!--docz:non-goals:start-->
### Non-Goals

- A fleet-wide latency threshold before the separated spans locate a regression.
- Enabling additional protocol revisions globally to address one client.
- Replaying live mutations.

<!--docz:non-goals:end-->

<!--docz:background:start-->
## Background

This design verifies the components defined in [DESIGN-0001](0001-runtime.md) through [DESIGN-0004](0004-generator.md). Docz is the reference for existing HTTP behavior.

<!--docz:background:end-->

<!--docz:detailed-design:start-->
## Detailed Design

### Instrumentation

Record HTTP duration separately from SDK dispatch, authorization and service spans. Propagate context into storage and outgoing requests. Record registered tool names only after validation. Collapse unknown names to a constant. Never let incoming trace metadata influence authorization.

| Signal | Dimensions or fields |
| --- | --- |
| mcpkit_requests_total | method, outcome |
| mcpkit_tool_duration_seconds | registered tool, outcome |
| mcpkit_policy_decisions_total | effect, decision, bounded reason |
| mcpkit_token_verifications_total | configured issuer alias, outcome |
| Trace resource | service name, app version, runtime version, protocol |
| Restricted audit event | event ID, time, verified actor reference, client, workload if present, tool, decision, target reference, trace ID |

Keep subject IDs, repository names, raw URLs, session IDs and error strings out of metric labels. Do not log tokens, headers, tool arguments, document text or provider responses. Treat agent session correlation as optional and pseudonymous. Separate audit retention from ordinary application logs. Test with sentinel secrets and scan all captured outputs. Rate-limit repeated unauthenticated failures without losing aggregate counts.

<!--docz:detailed-design:end-->

<!--docz:api-changes:start-->
## API / Interface Changes

This design adds the mcptest package, with a disposable issuer, an in-process HTTPS resource and test clients, and the metric names in the instrumentation table. No signatures are designed yet.

As built in Phase 2, the four metrics are in `telemetry/prom` under the names in the table, and `telemetry/oteltrace` records one span per stage: HTTP, dispatch, authorize and handler. Both are tested against one request scenario that plants sentinel text and checks none of it appears in a label, an attribute or an audit event.

<!--docz:api-changes:end-->

<!--docz:data-model:start-->
## Data Model

Nothing is stored by MCPKit. The audit event fields are listed in the instrumentation table. The host owns audit retention.

<!--docz:data-model:end-->

<!--docz:testing:start-->
## Testing Strategy

### Test identities

| Fixture | Resource | Grant | Expected outcome |
| --- | --- | --- | --- |
| Reader A | Docs | docs:read, repo A | Read A, hide B |
| Reader B | Docs | docs:read, repo B | Read B, hide A |
| Reader A token reused | Guardian | Docs audience only | 401 before dispatch |
| Guardian reader | Guardian | compliance:read | Scoped summary only |
| Valid caller missing scope | Docs | unrelated | 403 at scope gate |
| Expired, wrong issuer or ID token | Either | any | 401 before dispatch |
| Service with revoked grant | Lore pilot | previous approval | Denied, no write |

Repeat alternating A and B requests on a reused connection and run concurrently under the race detector. Compare tool lists, templates, structured output, error shape and next-page cursors. Confirm denied requests do not change backend counters. Exercise unknown key IDs, key rollover, bounded discovery failures and recovery. Test the issuer with concurrent code redemption across two replicas sharing state.

<!--docz:testing:end-->

<!--docz:rollout:start-->
## Migration / Rollout Plan

### Rollout

1. Capture the old Docz HTTP behavior and SDK version first. Test the SDK upgrade separately from the runtime migration. Record baseline latency and failure counts with fixed fixtures.
2. Switch one test deployment to the new handler while keeping the issuer unchanged. Run the same requests against both handlers with identical synthetic data. Compare schemas and authorization decisions. Avoid replaying live mutations.
3. Exercise the generated Guardian fixture and a handwritten equivalent. Check cancellation, 429 behavior, response size limits, unavailable dependencies and safe error mapping.
4. Pilot Boop reads and Lore catalog differences. Report unsupported clients by name and version. Do not enable additional protocol revisions globally to address one client without a compatibility test.

Stop rollout on any scope widening, leaked secret, false success or mismatched audience acceptance. Restore the former route or disable MCP. Keep REST working. For latency regressions, use the separated spans to locate the difference before setting a fleet-wide threshold.

### Release evidence

Publish the Go and SDK versions, protocol profile, CLI tag, fixture revisions, commands, test results and unresolved failures. A synthetic issuer pass proves the local contract only. Record Keycloak, interactive client, cross-replica issuance and SPIRE runs independently as passed, failed or untested.

<!--docz:rollout:end-->

<!--docz:open-questions:start-->
## Open Questions

- Which clients make up the initial supported client matrix?
- What baseline latency and failure counts come out of the fixed Docz fixtures?

<!--docz:open-questions:end-->

<!--docz:references:start-->
## References

- [DESIGN-0001](0001-runtime.md), [DESIGN-0002](0002-oauth-oidc.md), [DESIGN-0003](0003-policy-and-workloads.md) and [DESIGN-0004](0004-generator.md)
- [IMPL-0001](../impl/0001-delivery.md): the phases that produce this evidence

<!--docz:references:end-->
