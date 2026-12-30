// Package prom reports the runtime's measurements as Prometheus metrics.
//
// It is optional. A host that wants these metrics creates a [Metrics] on
// its own registerer and passes it to the registry and to the resource
// protection:
//
//	metrics, err := prom.New(&prom.Options{Registerer: registry})
//	// ...
//	mcpkit.NewRegistry(&mcpkit.RegistryOptions{Observer: metrics /* ... */})
//	resource.New(&resource.Config{Observer: metrics /* ... */})
//
// Nothing is registered on import, and the default Prometheus registerer
// is never used.
//
// Every label value comes from a fixed set, from the registry or from the
// host's configuration. No subject, URI, argument, token or error text is
// ever a label.
package prom
