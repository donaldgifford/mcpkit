// Package readers is a small consumer of mcpkit: two read-only MCP
// resources, Docs and Guardian, that trust one issuer and share one
// listener, with synthetic data.
//
// It exists to show the public API in use and to carry the access-matrix
// test. Each resource has its own canonical URL, required scope and
// permissions, so a token or a grant for one is worth nothing at the other.
// Which objects a caller may see is decided by the stores, from the
// verified principal, and never from tool arguments.
//
// Nothing here is production code. The data is made up and the stores are
// in memory.
package readers
