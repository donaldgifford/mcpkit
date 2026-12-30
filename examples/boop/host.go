package boop

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/donaldgifford/mcpkit"
	"github.com/donaldgifford/mcpkit/examples/boop/internal/boopmcp"
	"github.com/donaldgifford/mcpkit/oauth/resource"
)

const (
	// ResourceURL is the MCP resource the host serves.
	ResourceURL = "https://boop.example.test/mcp"
	// ScopeFindings is the scope every caller needs. It grants listing
	// findings.
	ScopeFindings = "findings:read"
	// ScopeRepositories grants reading one repository's security buckets.
	ScopeRepositories = "repositories:read"
)

// Options is what the host supplies to mount the resource.
type Options struct {
	// IssuerURL is the authorization server whose tokens are accepted.
	IssuerURL string
	// HTTPClient fetches the issuer's metadata and keys.
	HTTPClient *http.Client
	// Now is the clock. It defaults to time.Now.
	Now func() time.Time
	// Audit receives one event per call. It is optional.
	Audit mcpkit.AuditSink
}

// Mount registers the generated tools, served from store, and adds the
// resource's handlers to mux.
//
// A nil store is the missing adapter: Mount returns the error from the
// generated Register and adds nothing to mux, so the host does not start
// with tools that answer nothing.
func Mount(mux *http.ServeMux, opts *Options, store *Store) error {
	if mux == nil || opts == nil {
		return errors.New("boop: a mux and options are required")
	}
	target, err := url.Parse(ResourceURL)
	if err != nil {
		return fmt.Errorf("boop: parse resource URL: %w", err)
	}

	// The permissions are the ones the binding file gave the tools. Which
	// scope grants which permission is the host's decision.
	authorizer := mcpkit.NewScopeAuthorizer(mcpkit.ScopeGrants{opts.IssuerURL: {
		ScopeFindings:     {"findings.read"},
		ScopeRepositories: {"repositories.read"},
	}})
	registry, err := mcpkit.NewRegistry(&mcpkit.RegistryOptions{
		Name:        "boop",
		Version:     "v0.0.0",
		Permissions: boopmcp.Permissions(),
		Authorizer:  authorizer,
		Audit:       opts.Audit,
		Now:         opts.Now,
	})
	if err != nil {
		return fmt.Errorf("boop: %w", err)
	}

	// A nil *service in the interface would not be a nil interface, so
	// the adapter is only built when there is something behind it.
	var adapter boopmcp.Service
	if store != nil {
		adapter = &service{store: store}
	}
	if err := boopmcp.Register(registry, adapter); err != nil {
		return fmt.Errorf("boop: %w", err)
	}

	protection, err := resource.New(&resource.Config{
		Resource:     ResourceURL,
		ResourceName: "Boop (fixture)",
		Issuers: []resource.Issuer{{
			URL:        opts.IssuerURL,
			Algorithms: []string{"ES256"},
			Profile:    resource.ProfileRFC9068,
		}},
		RequiredScopes: []string{ScopeFindings},
		Now:            opts.Now,
		HTTPClient:     opts.HTTPClient,
	})
	if err != nil {
		return fmt.Errorf("boop: %w", err)
	}
	endpoints, err := mcpkit.NewHTTP(registry, &mcpkit.HTTPConfig{
		Protector:    protection,
		AllowedHosts: []string{target.Host},
	})
	if err != nil {
		return fmt.Errorf("boop: %w", err)
	}

	mux.Handle(target.Host+target.Path, endpoints.MCP)
	for path, handler := range endpoints.Metadata {
		mux.Handle(target.Host+path, handler)
	}

	return nil
}
