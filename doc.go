// Package mcpkit is an embeddable Model Context Protocol runtime for Go
// services.
//
// A host application builds an immutable registry of typed tools and
// resources at startup, then mounts the protected MCP handler and the
// public metadata handlers on its own router. The official MCP Go SDK
// handles protocol framing, JSON Schema and transport; mcpkit applies
// the same access checks, limits and audit hooks to handwritten and
// generated tools.
//
// The API is under design. See docs/rfc/0001-mcpkit.md and
// docs/design/0001-runtime.md.
package mcpkit
