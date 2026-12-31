---
id: DESIGN-0004
title: "Typed binding generator"
status: Implemented
author: Donald Gifford
created: 2026-12-30
---

<!-- markdownlint-disable-file MD025 MD041 -->

# DESIGN-0004: Typed binding generator

<!--toc:start-->
<!-- markdownlint-capture -->
<!-- markdownlint-disable MD013 -->
- [Overview](#overview)
- [Goals and Non-Goals](#goals-and-non-goals)
  - [Goals](#goals)
  - [Non-Goals](#non-goals)
- [Background](#background)
  - [Prior art](#prior-art)
- [Detailed Design](#detailed-design)
  - [Pipeline](#pipeline)
  - [As built in Phase 4](#as-built-in-phase-4)
- [API / Interface Changes](#api--interface-changes)
  - [First input](#first-input)
  - [Generated boundary](#generated-boundary)
- [Data Model](#data-model)
- [Testing Strategy](#testing-strategy)
  - [Test matrix](#test-matrix)
- [Migration / Rollout Plan](#migration--rollout-plan)
- [Open Questions](#open-questions)
- [References](#references)
<!-- markdownlint-restore -->
<!--toc:end-->

<!--docz:overview:start-->
## Overview

The mcpkit CLI generates explicit Go registrations and contracts. Teams write the adapter that connects the generated contract to an existing service. A missing adapter must fail compilation or startup. The CLI never emits credentials or a success-only handler.

<!--docz:overview:end-->

## Goals and Non-Goals

<!--docz:goals:start-->
### Goals

- Generate explicit Go registrations and contracts that a team connects to an existing service through its own adapter.
- Make a missing adapter fail compilation or startup.
- Produce deterministic output, so a second generation is byte-for-byte identical.
- Expose only the operations a team selects. An unrelated REST operation creates zero new tools.

<!--docz:goals:end-->

<!--docz:non-goals:start-->
### Non-Goals

- Emitting credentials or a success-only handler.
- Remote references, non-GET operations and request bodies in the first implementation.
- Rewriting main.go or application-owned handlers.
- Standalone server scaffolding, until a consumer needs a separate binary.
- An HTTP proxy. A future HTTP proxy needs its own destination policy, credential adapter, timeout and response limits.

<!--docz:non-goals:end-->

<!--docz:background:start-->
## Background

### Prior art

Use [mcp-go-gen](https://github.com/donaldgifford/mcp-go-gen) as a reference.

| Prior art | MCPKit behavior |
| --- | --- |
| HCL and OpenAPI operation selectors | Keep the idea, define a new schema |
| dst edits at a hook | Explicit registration in host code |
| Emitted auth and telemetry packages | Import shared runtime components |
| String-only parameters | Typed, validated input adapters |
| Stubbed proxy calls | Require a real service implementation |
| Standalone scaffolding | Defer until a consumer needs a separate binary |

<!--docz:background:end-->

<!--docz:detailed-design:start-->
## Detailed Design

### Pipeline

1. Parse HCL with source positions. Evaluate hclkit before adding another parser abstraction. Reject unknown keys and duplicate tool names. Read an explicitly versioned local OpenAPI document.
2. Resolve operationId uniquely. Merge path-level and operation-level parameters by location and name. Resolve local references with cycle and depth limits. Reject non-GET operations, bodies, unsupported unions, ambiguous response types and undeclared effects in the initial subset.
3. Build a normalized representation containing tool name, effect, permission, operation, description, input fields, requiredness, schema constraints, response and source ranges. Reject Go name collisions after normalization.
4. Preserve integer widths, booleans, array element types and optional values. Distinguish absent from zero. Support nullable only with an explicit representation or reject with a source location. Require an explicit mapping for multiple successful representations. Allow a host type mapping to existing oapi-codegen models after compatibility tests.
5. Generate bindings.gen.go, register.gen.go and contract.gen_test.go. Format with go/format. Sort stable keys, omit timestamps and absolute paths. Stage and validate before replacing owned outputs. Detect hand-edited generated files and report conflicts. Never rewrite main.go or application-owned handlers.
6. Compile a consuming package and call a tool through the official client. Assert the adapter was invoked once with the authenticated context and exact typed values. Compare the returned structured data against the expected fixture.

### As built in Phase 4

This records where the first implementation differs from the sketch above or settles something it left open. The supported shapes are listed in the `internal/gen` package documentation.

- The binding file is read with `hashicorp/hcl` and `gohcl` directly, with no evaluation context, so variables and functions are errors. hclkit was evaluated and not used: its `go` directive is above this module's floor, and its loader adds evaluation contexts and merging that format 1 forbids.
- The contract is read by a small reader in `internal/gen/openapi` that keeps line and column for every finding. It accepts OpenAPI 3.1 with local references only and reads only the schemas a selected operation reaches, so an unsupported shape elsewhere in the contract is not a finding.
- Both Repo Guardian operations go past the first subset. Following the rollout rule, three shapes got an explicit Go form and regression fixtures: a nullable value is a pointer, a choice between objects in a response is `map[string]any`, and an untyped value in a response is `any`. Every other choice between schemas is rejected with its location. An optional `any` that is null is omitted from the output, because Go cannot tell the two apart there.
- The names are `<Tool>Input` and `<Tool>Output`, not the shorter names in the sketch below. When a response is a named component the output is an alias of that component's type, so two tools returning the same component share one Go type.
- Bounds, lengths, patterns, enums and item counts on inputs are enforced by a generated `validate` method before the adapter is called, and are stated in the field descriptions. The model-facing schema carries them only as text. A constraint the generator cannot enforce on an input is rejected.
- Each generated file carries a checksum of its own content. `check` and `generate` use it to tell stale output from hand-edited output and from a file the generator did not write. `generate` refuses to replace the last two (the first only without `-force`) and writes nothing when any file is refused. A formatter that rewrites a generated file makes it read as edited.
- All file access goes through one `os.Root` at the project root, so a source or output path that leaves it, including through a symlink, is refused.
- Service methods take their input by value. A host that lints for large parameters needs an exclusion for generated signatures.

<!--docz:detailed-design:end-->

<!--docz:api-changes:start-->
## API / Interface Changes

### First input

This is proposed MCPKit format 1. It has its own version namespace. Reject legacy mcpgen_version inputs with a migration diagnostic.

```hcl
mcpkit_version = "1"

bindings {
  package = "guardianmcp"
  source  = "api/openapi.yaml"
  output  = "internal/guardianmcp"
}

tool "get_compliance_summary" {
  operation_id = "getSummary"
  description  = "Summarize compliance across visible repositories."
  permission   = "compliance.read"
  effect       = "read"
}

tool "list_repository_controls" {
  operation_id = "listRepositoryControls"
  description  = "List controls for one visible repository."
  permission   = "repositories.read"
  effect       = "read"
}
```

Run mcpkit validate, mcpkit generate and mcpkit check against the same explicit input file. Check renders in memory and exits nonzero on drift without writing. Resolve paths under the selected project root. Disallow remote references and output path traversal in the first implementation.

### Generated boundary

```go
type Service interface {
    GetComplianceSummary(context.Context, SummaryInput) (SummaryOutput, error)
    ListRepositoryControls(context.Context, ControlsInput) (ControlsOutput, error)
}

func Register(r *mcpkit.Registry, service Service) error
```

The host translates inputs, derives storage scope from context, and maps outputs into deliberately exposed fields. Review the model-facing response schema for internal fields before enabling a tool. Treat a newly added response field as reviewable drift. Adding an unrelated REST operation creates zero new tools.

<!--docz:api-changes:end-->

<!--docz:data-model:start-->
## Data Model

The generator stores nothing. Its in-memory normalized representation is described in pipeline step 3. Its outputs are bindings.gen.go, register.gen.go and contract.gen_test.go in the configured output directory.

<!--docz:data-model:end-->

<!--docz:testing:start-->
## Testing Strategy

### Test matrix

Golden tests cover optional false, explicit zero, missing required input, arrays, enums, 64-bit IDs, duplicate IDs, unsupported bodies, stale output and generation twice. Include an unselected mutation such as evaluateRepository. Assert it cannot be discovered or called.

<!--docz:testing:end-->

<!--docz:rollout:start-->
## Migration / Rollout Plan

Test [Repo Guardian](https://github.com/donaldgifford/repo-guardian/blob/HEAD/api/openapi.yaml) first and [Boop](https://github.com/donaldgifford/boop/blob/HEAD/api/openapi.yaml) second. Record the source commit for each fixture. If a real schema exceeds the subset, report the exact unsupported shape and add a regression fixture before expanding support.

<!--docz:rollout:end-->

<!--docz:open-questions:start-->
## Open Questions

- Is hclkit sufficient, or is another parser abstraction needed? **Answered in Phase 4:** neither. `hashicorp/hcl` with `gohcl` is enough, and hclkit would raise the module's Go floor.
- How is nullable represented, or is it rejected in format 1? **Answered in Phase 4:** as a pointer, or as the nil value of a list, map or `any`.
- Can a host type mapping reuse existing oapi-codegen models once compatibility tests exist? Still open. Nothing maps to host types. The Boop fixture in Phase 5 shows what a host writes without it: its oapi-codegen models describe the same JSON and are different Go types, so the adapter maps them field by field.
- Should a choice between objects stay `map[string]any`, or get a typed form? Phase 4 chose the map so `listRepositoryControls` could generate. The owner has not reviewed that choice.

<!--docz:open-questions:end-->

<!--docz:references:start-->
## References

- [mcp-go-gen](https://github.com/donaldgifford/mcp-go-gen): prior art
- [Repo Guardian OpenAPI](https://github.com/donaldgifford/repo-guardian/blob/HEAD/api/openapi.yaml): first fixture source
- [Boop OpenAPI](https://github.com/donaldgifford/boop/blob/HEAD/api/openapi.yaml): second fixture source
- [DESIGN-0001](0001-runtime.md): the registry that generated code registers with
- [ADR-0001](../adr/0001-repository-and-sdk.md): the generator is never imported by the runtime

<!--docz:references:end-->
