package guardian

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/donaldgifford/mcpkit"
	"github.com/donaldgifford/mcpkit/examples/guardian/internal/guardianmcp"
	"github.com/donaldgifford/mcpkit/oauth/resource"
)

const (
	// ResourceURL is the MCP resource the host serves.
	ResourceURL = "https://guardian.example.test/mcp"
	// ScopeCompliance is the scope every caller needs. It grants the
	// fleet summary.
	ScopeCompliance = "compliance:read"
	// ScopeRepositories grants reading one repository's controls.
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

// Mount registers the generated tools, served from fleet, and adds the
// resource's handlers to mux.
//
// A nil fleet is the missing adapter: Mount returns the error from the
// generated Register and adds nothing to mux, so the host does not start
// with tools that answer nothing.
func Mount(mux *http.ServeMux, opts *Options, fleet *Fleet) error {
	if mux == nil || opts == nil {
		return errors.New("guardian: a mux and options are required")
	}
	target, err := url.Parse(ResourceURL)
	if err != nil {
		return fmt.Errorf("guardian: parse resource URL: %w", err)
	}

	// The permissions are the ones the binding file gave the tools. Which
	// scope grants which permission is the host's decision.
	authorizer := mcpkit.NewScopeAuthorizer(mcpkit.ScopeGrants{opts.IssuerURL: {
		ScopeCompliance:   {"compliance.read"},
		ScopeRepositories: {"repositories.read"},
	}})
	registry, err := mcpkit.NewRegistry(&mcpkit.RegistryOptions{
		Name:        "guardian",
		Version:     "v0.0.0",
		Permissions: guardianmcp.Permissions(),
		Authorizer:  authorizer,
		Audit:       opts.Audit,
		Now:         opts.Now,
	})
	if err != nil {
		return fmt.Errorf("guardian: %w", err)
	}

	// A nil *service in the interface would not be a nil interface, so
	// the adapter is only built when there is something behind it.
	var adapter guardianmcp.Service
	if fleet != nil {
		adapter = &service{fleet: fleet}
	}
	if err := guardianmcp.Register(registry, adapter); err != nil {
		return fmt.Errorf("guardian: %w", err)
	}

	protection, err := resource.New(&resource.Config{
		Resource:     ResourceURL,
		ResourceName: "Repo Guardian (fixture)",
		Issuers: []resource.Issuer{{
			URL:        opts.IssuerURL,
			Algorithms: []string{"ES256"},
			Profile:    resource.ProfileRFC9068,
		}},
		RequiredScopes: []string{ScopeCompliance},
		Now:            opts.Now,
		HTTPClient:     opts.HTTPClient,
	})
	if err != nil {
		return fmt.Errorf("guardian: %w", err)
	}
	endpoints, err := mcpkit.NewHTTP(registry, &mcpkit.HTTPConfig{
		Protector:    protection,
		AllowedHosts: []string{target.Host},
	})
	if err != nil {
		return fmt.Errorf("guardian: %w", err)
	}

	mux.Handle(target.Host+target.Path, endpoints.MCP)
	for path, handler := range endpoints.Metadata {
		mux.Handle(target.Host+path, handler)
	}

	return nil
}
