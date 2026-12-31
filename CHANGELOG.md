# Changelog

All notable changes to this project are documented here. The format is
based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and
this project adheres to [Semantic Versioning](https://semver.org/).
## [unreleased]

### Documentation

- Add a concepts page that separates MCP's ideas from mcpkit's

### Miscellaneous Tasks

- *(docz)* Enable the API surface for this repository

## [0.1.0] - 2026-12-31

### Features

- Add identity, resource protection, registry and HTTP endpoints
- *(examples)* Mount two reader resources behind one issuer
- Add telemetry, limiters, typed errors and per-kind catalogs
- *(examples)* Add a Docz-shaped fixture behind a host verifier adapter
- *(oauth)* Add a Keycloak token profile and a live trial
- *(gen)* Add mcpkit validate, generate and check
- *(examples)* Add Lore catalogs for a person's and a service agent
- *(workload)* Verify the TLS peer's X.509-SVID as workload evidence
- *(examples)* Bind a Lore agent's grant to one workload

### Documentation

- Import the MCPKit proposal as docz documents
- *(impl)* Record the Phase 0 baseline in INV-0001
- *(impl)* Record Docz reference behavior in INV-0002
- Note the SDK baseline package after Phase 0
- Describe the runtime as built after Phase 1
- Describe the runtime as built after Phase 2
- *(adr)* Inventory Docz's issuer and compare OAuth engines
- *(impl)* Defer the issuer adapter until the engine is chosen
- Record the generator as built and close Phase 4
- *(inv)* Report consumer compatibility and SPT's readiness
- Close Phase 5 and keep consumers out of the runtime's imports
- *(inv)* Evaluate broker and authzd integration from the runtime's side
- Record workload evidence as built and close Phase 6
- Defer the issuer adapter and the cluster trial of workload evidence
- Set document statuses after IMPL-0001
- Say how to install the library and the generator

### Testing

- *(sdkbaseline)* Add an SDK-only stateless server and client
- *(examples)* Add the access matrix and a runnable example
- *(gen)* Add golden bindings, negative cases and a consuming host
- *(gen)* Show that generation is stable and additions stay hidden
- *(gen)* Add a Boop fixture that keeps the host's own models

### Miscellaneous Tasks

- Adapt the service scaffold for a library and CLI module
- Pin tool versions and hold Go on the 1.26 line
- Update actions, pin CI tools and trim unused tooling

