// Package boop is a host that serves two read-only Boop operations as MCP
// tools through bindings mcpkit generated, while keeping the API models it
// already had.
//
// It is the second consumer of the generator, after examples/guardian,
// and it is there to answer one question the first could not: what a
// host that already generates models from the same contract has to do.
//
//   - api/openapi.yaml is the contract: an unmodified copy of Boop's, at
//     the commit recorded in api/SOURCE.md.
//   - mcpkit.hcl selects listFindings and getRepositorySecurity.
//   - internal/boopmcp is what "mcpkit generate" wrote. Nobody edits it.
//   - internal/boopapi is an excerpt of the models Boop generates from the
//     same contract with oapi-codegen. [Store] takes and returns those
//     types, as Boop's own read path does.
//   - This package is the adapter between the two, and the mount.
//
// The two sets of models describe the same JSON and are different Go
// types: the names of some fields differ, and so does the width of some
// integers. The adapter therefore maps one to the other field by field,
// where the compiler sees every field. The tests check that the mapping
// loses nothing: a value of the host's model and the value the adapter
// makes of it encode to the same JSON.
//
// It is a fixture. [Store] is an in-memory stand-in; nothing here calls
// Boop, and Boop does not use this package. The contract has two
// mutations, recheckRepository and rescanRepository, which the binding
// file does not select: the tests check that they cannot be discovered or
// called.
package boop
