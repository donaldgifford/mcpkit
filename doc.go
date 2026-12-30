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
// # Describing operations
//
// A [Tool] has a title and a description, and the hints a client is told
// follow from what it declares: a read is marked read-only and idempotent,
// and [Tool.ClosedWorld] says it reaches nothing outside the host. An
// operation limited with Kinds is listed only to callers of those kinds.
// To anyone else it does not exist.
//
// A handler returns a typed output, which the client receives as
// structured content. The text beside it is the output's JSON unless the
// output implements [ResultTexter].
//
// A handler reports failure with [NotFound], [Invalid] or [Unavailable].
// Any other error reaches the client as a fixed message.
//
// # Limits and measurement
//
// [HTTPConfig] takes two optional [Limiter] values. PreAuthLimiter runs
// before the credential is checked, for a budget by network peer.
// PrincipalLimiter runs after, with the verified caller in the request
// context, so a host can spend the same budget its other routes do. A
// refused request is answered 429 and never reaches a handler.
//
// [RegistryOptions.Observer] receives the timing and outcome of each
// stage of a request. The telemetry/prom and telemetry/oteltrace packages
// are observers for Prometheus and OpenTelemetry. Nothing is measured, and
// neither library is linked, unless a host asks.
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
// share an issuer and a listener, with the access-matrix test. The
// examples/doczshape package mounts one host with the SDK directly and
// with mcpkit, behind the host's own token verifier, and compares the two.
//
// # What a client sees
//
// Only protocol revision [ProtocolVersion] is served. A tool call that is
// denied, that fails, or whose arguments do not match the input schema
// returns a tool error result. A resource read that is denied, hidden,
// missing or failed returns the same not-found error, unless the handler
// said the request was invalid or the service unavailable.
//
// Listings carry a cache hint. A catalog that is the same for every caller
// may be reused for [RegistryOptions.CatalogTTL] by any cache. Listings
// that differ by caller, and all resource contents, are private to the
// caller and immediately stale.
//
// The API is still provisional. See docs/rfc/0001-mcpkit.md and
// docs/design/0001-runtime.md.
package mcpkit
