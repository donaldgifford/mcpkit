// Package identity defines the verified caller of an MCP request and the
// contract a host uses to authorize what that caller may do.
//
// A [Principal] is built only by verification middleware, after a token has
// been checked. Tool and resource handlers read it with [FromContext]. An
// [Authorizer] answers whether a principal may perform one operation, and
// denies by default.
//
// The package depends on the standard library only, so a host can implement
// [Authorizer] without importing the rest of mcpkit.
package identity
