// Package mcpkit is an embeddable Model Context Protocol runtime for Go
// services.
//
// A host application builds a [Registry] of typed tools and resource
// templates at startup, then calls [NewHTTP] to get the protected MCP
// handler and the public metadata handlers, and mounts them on its own
// router. The official MCP Go SDK handles protocol framing, JSON Schema and
// transport.
//
// mcpkit adds the same checks to every operation, whether handwritten or
// generated:
//
//   - The request must carry a verified identity.Principal. A [Protector],
//     normally a resource.Protection, verifies the credential before the
//     MCP payload is read.
//   - An identity.Authorizer decides each call. A denial, or an authorizer
//     that fails, means the host's handler is never invoked.
//   - One [AuditEvent] is recorded for every tool call and resource read,
//     including calls that were refused or never reached a handler.
//   - A handler's error text never reaches the client. The client sees a
//     fixed message and the audit event ID.
//
// The registry is frozen when the first endpoint is built. Only read
// effects exist in this release.
//
// The API is still provisional. See docs/rfc/0001-mcpkit.md and
// docs/design/0001-runtime.md.
package mcpkit
