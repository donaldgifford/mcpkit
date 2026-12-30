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
// # Mounting a resource
//
// A resource is one registry, one protector and the endpoints built from
// them:
//
//	authorizer := mcpkit.NewScopeAuthorizer(mcpkit.ScopeGrants{
//		issuerURL: {"docs:read": {"docs.read"}},
//	})
//	registry, err := mcpkit.NewRegistry(&mcpkit.RegistryOptions{
//		Name:        "docs",
//		Permissions: authorizer.Permissions(),
//		Authorizer:  authorizer,
//	})
//	// ...
//	err = mcpkit.AddTool(registry, &mcpkit.Tool{
//		Name:       "get_document",
//		Permission: "docs.read",
//		Effect:     mcpkit.EffectRead,
//	}, getDocument)
//	// ...
//	endpoints, err := mcpkit.NewHTTP(registry, &mcpkit.HTTPConfig{
//		Protector:    protection, // from oauth/resource
//		AllowedHosts: []string{"docs.example.test"},
//	})
//	// ...
//	mux.Handle("docs.example.test/mcp", endpoints.MCP)
//	for path, handler := range endpoints.Metadata {
//		mux.Handle("docs.example.test"+path, handler)
//	}
//
// A handler reads the caller with identity.FromContext and passes it to
// the host's own service, which decides which objects that caller may see.
// It returns [ErrNotFound] for an object that is missing or hidden.
//
// The examples/readers package is a complete consumer: two resources that
// share an issuer and a listener, with the access-matrix test.
//
// # What a client sees
//
// Only protocol revision [ProtocolVersion] is served. A tool call that is
// denied, that fails, or whose arguments do not match the input schema
// returns a tool error result. A resource read that is denied, hidden,
// missing or failed returns the same not-found error in every case.
//
// The API is still provisional. See docs/rfc/0001-mcpkit.md and
// docs/design/0001-runtime.md.
package mcpkit
