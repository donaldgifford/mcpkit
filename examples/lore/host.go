package lore

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/donaldgifford/mcpkit"
	"github.com/donaldgifford/mcpkit/oauth/resource"
)

// ResourceURL is the MCP resource the host serves.
const ResourceURL = "https://lore.example.test/mcp"

// Options is what the host supplies to mount the resource.
type Options struct {
	// Issuers are the authorization servers whose tokens are accepted.
	Issuers []string
	// ServiceClients are the client IDs that act for themselves. A token
	// from one of them is a service agent's, and from any other client a
	// person's. Being listed here makes a client a service; it takes an
	// [Agent] in the policy for it to be allowed anything.
	ServiceClients []string
	// HTTPClient fetches the issuers' metadata and keys.
	HTTPClient *http.Client
	// Now is the clock. It defaults to time.Now.
	Now func() time.Time
	// Audit receives one event per call. It is optional.
	Audit mcpkit.AuditSink
	// Workload verifies the workload on a caller's TLS connection, for
	// the agents whose grants are bound to one. It is optional: without
	// it no caller has a workload, and such an agent is denied.
	Workload resource.WorkloadVerifier
}

// Mount registers the tools, served from store under policy, and adds
// the resource's handlers to mux.
func Mount(mux *http.ServeMux, opts *Options, store *Store, policy *Policy) error {
	if mux == nil || opts == nil || store == nil || policy == nil {
		return errors.New("lore: a mux, options, a store and a policy are required")
	}
	target, err := url.Parse(ResourceURL)
	if err != nil {
		return fmt.Errorf("lore: parse resource URL: %w", err)
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}

	registry, err := mcpkit.NewRegistry(&mcpkit.RegistryOptions{
		Name:        "lore",
		Version:     "v0.0.0",
		Permissions: []string{PermissionThreads, PermissionInbox, PermissionQueue},
		// The policy is the authorizer: nothing is allowed by a scope
		// alone.
		Authorizer: policy,
		Audit:      opts.Audit,
		Now:        now,
	})
	if err != nil {
		return fmt.Errorf("lore: %w", err)
	}
	if err := (&tools{store: store, policy: policy, now: now}).register(registry); err != nil {
		return fmt.Errorf("lore: %w", err)
	}

	issuers := make([]resource.Issuer, 0, len(opts.Issuers))
	for _, issuer := range opts.Issuers {
		issuers = append(issuers, resource.Issuer{
			URL:            issuer,
			Algorithms:     []string{"ES256"},
			Profile:        resource.ProfileRFC9068,
			ServiceClients: opts.ServiceClients,
		})
	}
	protection, err := resource.New(&resource.Config{
		Resource:       ResourceURL,
		ResourceName:   "Lore (fixture)",
		Issuers:        issuers,
		RequiredScopes: []string{ScopeRead},
		Now:            now,
		HTTPClient:     opts.HTTPClient,
		Workload:       opts.Workload,
	})
	if err != nil {
		return fmt.Errorf("lore: %w", err)
	}
	endpoints, err := mcpkit.NewHTTP(registry, &mcpkit.HTTPConfig{
		Protector:    protection,
		AllowedHosts: []string{target.Host},
	})
	if err != nil {
		return fmt.Errorf("lore: %w", err)
	}

	mux.Handle(target.Host+target.Path, endpoints.MCP)
	for path, handler := range endpoints.Metadata {
		mux.Handle(target.Host+path, handler)
	}

	return nil
}
