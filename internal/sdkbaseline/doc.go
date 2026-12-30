// Package sdkbaseline holds tests that exercise the official MCP Go SDK on
// its own, with no mcpkit code in the request path.
//
// The tests record the SDK behavior mcpkit builds on: a stateless
// Streamable HTTP server, a typed tool, a successful call and a rejected
// call. Run them after an SDK upgrade to separate an SDK behavior change
// from an mcpkit regression.
package sdkbaseline
