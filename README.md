# mcpkit

An embeddable [Model Context Protocol](https://modelcontextprotocol.io) runtime
for Go services, with reusable OAuth resource protection and a CLI that
generates typed tool bindings from an OpenAPI contract.

> **Status:** early. The runtime and OAuth resource protection exist for
> read-only tools and resources, with optional Prometheus and OpenTelemetry
> observers. They are exercised by examples with synthetic data and by a trial
> against a disposable local Keycloak. The generator writes bindings for
> selected read-only GET operations and is exercised on a copy of one real
> contract. An optional verifier puts the workload behind a request on the
> caller, from its X.509-SVID, and is exercised with a disposable local SPIRE.
> The API is provisional, the optional issuer integration is not built, tools
> cannot write, and nothing has been verified against a production identity
> provider, a real MCP client or a cluster.

## Install

```bash
go get github.com/donaldgifford/mcpkit@latest
go get -tool github.com/donaldgifford/mcpkit/cmd/mcpkit@latest
```

The first adds the library. The second pins the generator as a tool of your
module, at the same version, so `go tool mcpkit` runs the release the bindings
were written for. Versions are `v0`: the API can change between minor versions.
The module needs Go 1.26 or later. Each
[release](https://github.com/donaldgifford/mcpkit/releases) also has the CLI as
an archive with checksums and an SBOM.

## Try it

```bash
go run ./examples/readers/cmd/readers
```

This starts two MCP resources and a disposable issuer in one process, makes the
calls a client would make, and prints which were served and which were refused.
[`examples/readers`](examples/readers) is the code behind it and the place to
see the API in use. [`examples/doczshape`](examples/doczshape) shows a host
moving from the SDK to mcpkit while keeping its own token verification.
[`examples/lore`](examples/lore) gives a person's agent and a service agent
different catalogs under the host's own policy.

## Generate bindings

```bash
go run ./cmd/mcpkit validate examples/guardian/mcpkit.hcl
go run ./cmd/mcpkit generate examples/guardian/mcpkit.hcl
go run ./cmd/mcpkit check examples/guardian/mcpkit.hcl
```

A binding file names an OpenAPI 3.1 contract and the operations to expose as
tools. `generate` writes a `Service` interface for the host to implement, a
`Register` function and a contract test. `check` exits 1 when the committed
output is out of date or was edited by hand. An operation the binding file does
not select produces nothing. [`examples/guardian`](examples/guardian) is a host
built on generated bindings, [`examples/boop`](examples/boop) is one that keeps
the models it already generates from the same contract, and `internal/gen`'s
package documentation lists the contract shapes format 1 accepts.

## Workload evidence

```bash
just spire-trial   # needs Docker
```

A host that gives [`workload/spiffe`](workload/spiffe) the trust bundles it
accepts gets the caller's verified SPIFFE ID on the principal and in the audit,
taken from the certificate on the TLS connection and from nothing else. Its own
policy can then bind a grant to one workload, as
[`examples/lore`](examples/lore) does: the same token from any other workload is
denied. The workload is whoever completed TLS with the host, so behind a proxy
that terminates TLS it is the proxy.
[INV-0007](docs/investigation/0007-spiffe-workload-evidence-and-where-tls-terminates.md)
has the results and what is not verified.

## What it will provide

- **Runtime** (`github.com/donaldgifford/mcpkit`) — a typed tool and resource
  registry mounted on the host's existing HTTP router, built on the official
  [MCP Go SDK](https://github.com/modelcontextprotocol/go-sdk).
- **OAuth resource protection** — protected resource metadata, Bearer challenges
  and access-token verification, with an optional issuer integration for hosts
  that need browser login and consent.
- **Workload evidence** (`workload/spiffe`) — optional verification of the
  caller's X.509-SVID, for hosts whose policy binds a grant to a workload.
- **Generator** (`cmd/mcpkit`) — `validate`, `generate` and `check` for
  explicit, typed Go registrations selected from an OpenAPI document.

The library and the CLI ship from one Go module at one version.

## Documentation

- [Concepts](docs/concepts.md) — the vocabulary, and which parts are MCP's and
  which are mcpkit's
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
