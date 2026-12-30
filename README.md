# mcpkit

An embeddable [Model Context Protocol](https://modelcontextprotocol.io)
runtime for Go services, with reusable OAuth resource protection and a CLI
that generates typed tool bindings from an OpenAPI contract.

> **Status:** proposal. The design documents below are drafts and no
> runtime code exists yet.

## What it will provide

- **Runtime** (`github.com/donaldgifford/mcpkit`) — a typed tool and
  resource registry mounted on the host's existing HTTP router, built on
  the official
  [MCP Go SDK](https://github.com/modelcontextprotocol/go-sdk).
- **OAuth resource protection** — protected resource metadata, Bearer
  challenges and access-token verification, with an optional issuer
  integration for hosts that need browser login and consent.
- **Generator** (`cmd/mcpkit`) — `validate`, `generate` and `check` for
  explicit, typed Go registrations selected from an OpenAPI document.

The library and the CLI ship from one Go module at one version.

## Documentation

- [RFC-0001](docs/rfc/0001-mcpkit.md) — problem, first demonstration and
  scope
- [ADR-0001](docs/adr/0001-repository-and-sdk.md) — one module, official
  SDK, package boundaries
- [IMPL-0001](docs/impl/0001-delivery.md) — ordered delivery checklist,
  linking the five designs

## Development

```bash
mise install   # toolchain pinned in mise.toml
just check     # vet + lint + test
just --list    # every recipe
```

See [CONTRIBUTING.md](CONTRIBUTING.md).
