// Package guardian is a host that serves two read-only Repo Guardian
// operations as MCP tools through bindings mcpkit generated.
//
// The pieces are the ones a real host has:
//
//   - api/openapi.yaml is the contract: an unmodified copy of Repo
//     Guardian's, at the commit recorded in api/SOURCE.md.
//   - mcpkit.hcl selects two of its operations and gives each a tool name,
//     a description and a permission.
//   - internal/guardianmcp is what "mcpkit generate" wrote from those two
//     files: the Service interface, the typed inputs and outputs, and
//     Register. Nobody edits it.
//   - This package is everything a person writes: the adapter that
//     implements Service on top of the host's own data, and the mount.
//
// The adapter is where a caller's visibility is applied. The generated
// code checks that an input is well formed and the runtime checks the
// permission, but only the host knows which repositories a caller may see.
//
// It is a fixture. [Fleet] is an in-memory stand-in for Repo Guardian's
// store; nothing here calls Repo Guardian, and Repo Guardian does not use
// this package. The contract has one mutation, evaluateRepository, which
// the binding file does not select: the tests check that it cannot be
// discovered or called.
package guardian
