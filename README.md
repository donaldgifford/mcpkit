# mcpkit

An embeddable [Model Context Protocol](https://modelcontextprotocol.io) runtime
for Go services, with reusable OAuth resource protection and a CLI that
generates typed tool bindings from an OpenAPI contract.

> **Status:** early. The runtime and OAuth resource protection exist for
> read-only tools and resources, with optional Prometheus and OpenTelemetry
> observers. They are exercised by examples with synthetic data and by a trial
> against a disposable local Keycloak. The API is provisional, the generator is
> not built yet, and nothing has been verified against a production identity
> provider or a real MCP client.

## Try it

```bash
go run ./examples/readers/cmd/readers
```

This starts two MCP resources and a disposable issuer in one process, makes the
calls a client would make, and prints which were served and which were refused.
[`examples/readers`](examples/readers) is the code behind it and the place to
see the API in use. [`examples/doczshape`](examples/doczshape) shows a host
moving from the SDK to mcpkit while keeping its own token verification.

## What it will provide

- **Runtime** (`github.com/donaldgifford/mcpkit`) — a typed tool and resource
  registry mounted on the host's existing HTTP router, built on the official
  [MCP Go SDK](https://github.com/modelcontextprotocol/go-sdk).
- **OAuth resource protection** — protected resource metadata, Bearer challenges
  and access-token verification, with an optional issuer integration for hosts
  that need browser login and consent.
- **Generator** (`cmd/mcpkit`) — `validate`, `generate` and `check` for
  explicit, typed Go registrations selected from an OpenAPI document.

The library and the CLI ship from one Go module at one version.

## Documentation

- [RFC-0001](docs/rfc/0001-mcpkit.md) — problem, first demonstration and scope
- [ADR-0001](docs/adr/0001-repository-and-sdk.md) — one module, official SDK,
  package boundaries
- [IMPL-0001](docs/impl/0001-delivery.md) — ordered delivery checklist, linking
  the five designs

## Development

```bash
mise install   # toolchain pinned in mise.toml
just check     # vet + lint + test
just --list    # every recipe
```

See [CONTRIBUTING.md](CONTRIBUTING.md).
