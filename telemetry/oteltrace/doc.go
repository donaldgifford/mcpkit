// Package oteltrace reports the runtime's stages as OpenTelemetry spans.
//
// It is optional. A host that wants traces creates a [Tracer] on its own
// tracer provider and passes it to the registry:
//
//	tracer, err := oteltrace.New(&oteltrace.Options{TracerProvider: provider})
//	// ...
//	mcpkit.NewRegistry(&mcpkit.RegistryOptions{Observer: tracer /* ... */})
//
// Each request gets a span for the whole HTTP exchange, and inside it one
// for each call dispatched, the policy decision and the host's handler, so
// a slow request can be traced to the part that was slow. The handler's
// context carries its span, so the host's storage and outgoing calls
// appear beneath it, and the audit sink's context carries the call's span,
// so an audit record can hold the trace ID.
//
// The package reads no incoming trace headers and uses no global provider
// or propagator. Whether a request continues a caller's trace is the
// host's decision, made in its own HTTP middleware; the spans here are
// children of whatever span the request context already holds. Nothing
// here feeds into an authorization decision.
//
// Span attributes come from fixed sets and from the registry. No subject,
// URI, argument, token or error text is recorded, and no error is attached
// to a span.
package oteltrace
