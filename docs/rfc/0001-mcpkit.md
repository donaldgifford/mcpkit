---
id: RFC-0001
title: "MCPKit"
status: Accepted
author: Donald Gifford
created: 2026-12-30
---

<!-- markdownlint-disable-file MD025 MD041 -->

# RFC-0001: MCPKit

<!--toc:start-->
<!-- markdownlint-capture -->
<!-- markdownlint-disable MD013 -->
- [Summary](#summary)
- [Problem Statement](#problem-statement)
- [Proposed Solution](#proposed-solution)
  - [First demonstration](#first-demonstration)
  - [Proposed experience](#proposed-experience)
  - [Scope and milestones](#scope-and-milestones)
  - [Application fit](#application-fit)
- [Alternatives Considered](#alternatives-considered)
- [Risks and Mitigations](#risks-and-mitigations)
- [Success Criteria](#success-criteria)
  - [Open decisions](#open-decisions)
- [References](#references)
<!-- markdownlint-restore -->
<!--toc:end-->

<!--docz:summary:start-->
## Summary

Build github.com/donaldgifford/mcpkit as one Go module that ships an embeddable MCP runtime, reusable OAuth integrations, and a CLI for generating typed bindings. A service team should be able to expose a single authorized operation without writing protocol middleware, running another server or adding a generator to its build. A team with an OpenAPI contract can opt into generation later.

<!--docz:summary:end-->

<!--docz:problem:start-->
## Problem Statement

Docz already solved two different problems. Its MCP server speaks the protocol and calls scoped readers. Its OAuth subsystem can validate externally issued access tokens and issue its own after browser login and consent. Copying these into six applications would distribute protocol maintenance, issuer validation, consent and token lifecycle fixes across six teams.

The earlier mcp-go-gen project has useful HCL, OpenAPI and deterministic rendering ideas. Its generated embed entry point returns nil without mounting anything. Its generated handlers require strings and can return success without invoking a backend. A generated program that builds is insufficient evidence of integration.

<!--docz:problem:end-->

<!--docz:proposal:start-->
## Proposed Solution

### First demonstration

The first working demonstration uses two independent resource URLs and one test issuer. A client can read a permitted Docz document. The same token fails against Repo Guardian. A second token for Repo Guardian returns only the repositories that principal can see. This is the most important demonstration of reuse.

### Proposed experience

1. The host configures its canonical HTTPS resource, accepted issuers, permission mapping and service adapters. It mounts metadata and authenticated HTTP handlers on its existing router.
2. The host registers typed Go tools or imports generated registrations. Both use one registry, one policy path and one audit format.
3. A client discovers the authorization server, obtains an access token for this resource and calls a tool. The service enforces object visibility in its existing read path.
4. Teams requiring browser login can compose the optional issuer with their existing OIDC login, consent UI and storage. Teams with suitable external issuers skip that component entirely.
5. Workload attestation can later constrain an existing grant without changing the tool function.

### Scope and milestones

| Milestone | Proof of value | Explicit exclusion |
| --- | --- | --- |
| Authenticated reads | Two audiences, one issuer, scoped tool and resource | Production credentials |
| Docz parity | Six typed tools, resource templates, shared limits, existing browser flow | Replacing the login UI |
| Generator | Repo Guardian read operations execute through typed adapters | Automatic REST exposure |
| Reuse | Boop contract plus Lore person and service catalogs | Unrestricted mutations |
| Workload pilot | Verified workload plus delegated grant | Implicit user impersonation |

### Application fit

| Consumer | First integration | Host retains |
| --- | --- | --- |
| Docz | Handwritten tools and resources | Visibility, search, login, consent, store |
| Repo Guardian | Generated compliance reads | SQL scope, control semantics, reconciliation |
| Boop | Generated dependency and finding reads | Inventory filters and assessment policy |
| Lore | Curated search and proposals | GitHub App identity and approvals |
| SPT | Read-only workflow status once its API is stable | Workflow submission and ownership |
| Bros | Inventory before committing to a design | Repository unavailable during review |

<!--docz:proposal:end-->

<!--docz:alternatives:start-->
## Alternatives Considered

- A fleet-wide MCP gateway would centralize deployment but require a new service to understand every application's authorization and availability. Start embedded.
- A thin SDK-only wrapper avoids generator maintenance but leaves repeated OAuth integration and API bindings.
- Generating entire servers would again distribute security fixes into templates.

One shared module makes upgrades explicit through each consumer's dependency pin. Each service must still rebuild and deploy.

<!--docz:alternatives:end-->

<!--docz:risks:start-->
## Risks and Mitigations

| Risk | Impact | Likelihood | Mitigation |
| ---- | ------ | ---------- | ---------- |
| A common issuer implementation increases the impact of a defect. | High | Not assessed | Keep issuance optional, isolate state and keys per deployment, and require independent review before production issuance. |

A shared library does not imply common signing keys, a common audience, or a global permission namespace.

<!--docz:risks:end-->

<!--docz:criteria:start-->
## Success Criteria

Release the first candidate when two distinct host fixtures pass the access matrix, the generated adapter calls a real fixture service, and a consumer can upgrade and roll back without changing its public URL. Track deployment evidence separately from fixture results.

### Open decisions

Open decisions for pilots include the first production issuer, the OAuth engine for optional issuance, and the initial supported client matrix. Start with a local test issuer, Keycloak as the first interoperability target and the official Go client. Do not assume that discovery alone proves agent login works.

<!--docz:criteria:end-->

<!--docz:references:start-->
## References

Read [ADR-0001](../adr/0001-repository-and-sdk.md), then the [implementation plan](../impl/0001-delivery.md). The plan links the component designs and acceptance tests.

- [ADR-0001](../adr/0001-repository-and-sdk.md): repository, module and SDK boundaries
- [IMPL-0001](../impl/0001-delivery.md): ordered delivery checklist

<!--docz:references:end-->
