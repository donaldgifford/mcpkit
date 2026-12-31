# Design Documents

This directory contains detailed design documents for feature implementation.

## What are Design Documents?

Design documents describe **how a feature or system will be built**. Each design
document includes:

- **Overview**: What is being designed and why
- **Goals and Non-Goals**: Scope boundaries
- **Detailed Design**: Architecture, APIs, data models
- **Testing Strategy**: How the design will be validated
- **Migration Plan**: How to roll out the changes

## Creating a New Design Document

```bash
docz create design "Your Design Title"
```

## Design Status

- **Draft**: Initial draft, still being written
- **In Review**: Ready for review and feedback
- **Approved**: Approved and ready for implementation
- **Implemented**: Design has been fully implemented
- **Abandoned**: Design was not pursued

<!-- BEGIN DOCZ AUTO-GENERATED -->
## All Design

<!-- markdownlint-capture -->
<!-- markdownlint-disable MD013 -->
| ID | Title | Status | Date | Author | Link |
| --- | --- | --- | --- | --- | --- |
| DESIGN-0001 | Embedded runtime and application boundaries | Implemented | 2026-12-30 | Donald Gifford | [0001-runtime.md](0001-runtime.md) |
| DESIGN-0002 | OAuth resource protection and OIDC integration | Approved | 2026-12-30 | Donald Gifford | [0002-oauth-oidc.md](0002-oauth-oidc.md) |
| DESIGN-0003 | Principal, policy and workload identity | Approved | 2026-12-30 | Donald Gifford | [0003-policy-and-workloads.md](0003-policy-and-workloads.md) |
| DESIGN-0004 | Typed binding generator | Implemented | 2026-12-30 | Donald Gifford | [0004-generator.md](0004-generator.md) |
| DESIGN-0005 | Observability, compatibility and rollout | Approved | 2026-12-30 | Donald Gifford | [0005-verification.md](0005-verification.md) |
<!-- markdownlint-restore -->
<!-- END DOCZ AUTO-GENERATED -->
