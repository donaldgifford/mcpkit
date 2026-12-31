package readers

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/donaldgifford/mcpkit"
	"github.com/donaldgifford/mcpkit/oauth/resource"
)

// The Docs resource.
const (
	DocsURL        = "https://docs.example.test/mcp"
	DocsScope      = "docs:read"
	DocsPermission = "docs.read"
)

// The Guardian resource. Every caller needs [GuardianScope]. Reading the
// findings behind a summary needs [FindingsScope] as well, so a caller
// that passes the scope gate can still be refused by policy.
const (
	GuardianURL        = "https://guardian.example.test/mcp"
	GuardianScope      = "compliance:read"
	GuardianPermission = "compliance.read"
	FindingsScope      = "compliance:findings"
	FindingsPermission = "compliance.findings.read"
)

// Options are what both resources share.
type Options struct {
	// IssuerURL is the one issuer both resources trust.
	IssuerURL string
	// HTTPClient fetches the issuer's signing keys.
	HTTPClient *http.Client
	// Now is the clock for token checks and audit events.
	Now func() time.Time
	// Audit receives one event per tool call and resource read.
	Audit mcpkit.AuditSink
}

// Mount registers both resources on mux. The patterns name the host, so
// the two can share one listener: each answers only for its own host, on
// the MCP endpoint and on the metadata path alike.
func Mount(mux *http.ServeMux, opts *Options, docs *DocStore, controls *ControlStore) error {
	if err := mountDocs(mux, opts, docs); err != nil {
		return fmt.Errorf("mount docs: %w", err)
	}
	if err := mountGuardian(mux, opts, controls); err != nil {
		return fmt.Errorf("mount guardian: %w", err)
	}

	return nil
}

type getDocumentInput struct {
	Repo string `json:"repo" jsonschema:"the repository the document belongs to"`
	ID   string `json:"id"   jsonschema:"the document ID within the repository"`
}

func mountDocs(mux *http.ServeMux, opts *Options, store *DocStore) error {
	registry, err := newRegistry(opts, "docs", mcpkit.ScopeGrants{
		opts.IssuerURL: {DocsScope: {DocsPermission}},
	})
	if err != nil {
		return err
	}

	err = mcpkit.AddTool(registry, &mcpkit.Tool{
		Name:        "get_document",
		Description: "Read one document from a repository the caller belongs to.",
		Permission:  DocsPermission,
		Effect:      mcpkit.EffectRead,
	}, func(ctx context.Context, in getDocumentInput) (Document, error) {
		reader, ok := readerFrom(ctx)
		if !ok {
			// Fail closed: without a verified caller there is no scope to
			// read within, so the store is not asked.
			return Document{}, mcpkit.ErrNotFound
		}

		return store.Document(ctx, reader, in.Repo, in.ID)
	})
	if err != nil {
		return err
	}

	err = registry.AddResourceTemplate(&mcpkit.ResourceTemplate{
		Name:        "document",
		Title:       "Document",
		Description: "The text of one document.",
		URITemplate: "docs://{repo}/{id}",
		MIMEType:    "text/markdown",
		Permission:  DocsPermission,
	}, func(ctx context.Context, uri string) ([]mcpkit.ResourceContent, error) {
		reader, ok := readerFrom(ctx)
		repo, id, valid := splitDocumentURI(uri)
		if !ok || !valid {
			return nil, mcpkit.ErrNotFound
		}
		doc, err := store.Document(ctx, reader, repo, id)
		if err != nil {
			return nil, err
		}

		return []mcpkit.ResourceContent{{MIMEType: "text/markdown", Text: doc.Text}}, nil
	})
	if err != nil {
		return err
	}

	return mountResource(mux, opts, registry, DocsURL, "Docs", DocsScope)
}

type getSummaryInput struct{}

type listFindingsInput struct {
	Repository string `json:"repository" jsonschema:"the repository to list failing controls for"`
}

func mountGuardian(mux *http.ServeMux, opts *Options, store *ControlStore) error {
	registry, err := newRegistry(opts, "guardian", mcpkit.ScopeGrants{
		opts.IssuerURL: {
			GuardianScope: {GuardianPermission},
			FindingsScope: {FindingsPermission},
		},
	})
	if err != nil {
		return err
	}

	err = mcpkit.AddTool(registry, &mcpkit.Tool{
		Name:        "get_summary",
		Description: "Summarize the compliance controls of the caller's repositories.",
		Permission:  GuardianPermission,
		Effect:      mcpkit.EffectRead,
	}, func(ctx context.Context, _ getSummaryInput) (Summary, error) {
		reader, ok := readerFrom(ctx)
		if !ok {
			return Summary{}, mcpkit.ErrNotFound
		}

		return store.Summary(ctx, reader), nil
	})
	if err != nil {
		return err
	}

	err = mcpkit.AddTool(registry, &mcpkit.Tool{
		Name:        "list_findings",
		Description: "List the failing controls of one of the caller's repositories.",
		Permission:  FindingsPermission,
		Effect:      mcpkit.EffectRead,
	}, func(ctx context.Context, in listFindingsInput) (Findings, error) {
		reader, ok := readerFrom(ctx)
		if !ok {
			return Findings{}, mcpkit.ErrNotFound
		}

		return store.Findings(ctx, reader, in.Repository)
	})
	if err != nil {
		return err
	}

	return mountResource(mux, opts, registry, GuardianURL, "Guardian", GuardianScope)
}

// newRegistry returns a registry that declares exactly the permissions
// grants can give.
func newRegistry(opts *Options, name string, grants mcpkit.ScopeGrants) (*mcpkit.Registry, error) {
	authorizer := mcpkit.NewScopeAuthorizer(grants)

	return mcpkit.NewRegistry(&mcpkit.RegistryOptions{
		Name:        name,
		Version:     "v0.0.0",
		Permissions: authorizer.Permissions(),
		Authorizer:  authorizer,
		Audit:       opts.Audit,
		Now:         opts.Now,
	})
}

// mountResource protects registry as the resource at resourceURL and
// registers its endpoints on mux under that URL's host.
func mountResource(mux *http.ServeMux, opts *Options, registry *mcpkit.Registry, resourceURL, name, scope string) error {
	target, err := url.Parse(resourceURL)
	if err != nil {
		return fmt.Errorf("parse resource URL: %w", err)
	}

	protection, err := resource.New(&resource.Config{
		Resource:     resourceURL,
		ResourceName: name,
		Issuers: []resource.Issuer{{
			URL:        opts.IssuerURL,
			Algorithms: []string{"ES256"},
			Profile:    resource.ProfileRFC9068,
		}},
		RequiredScopes: []string{scope},
		Now:            opts.Now,
		HTTPClient:     opts.HTTPClient,
	})
	if err != nil {
		return err
	}

	endpoints, err := mcpkit.NewHTTP(registry, &mcpkit.HTTPConfig{
		Protector:    protection,
		AllowedHosts: []string{target.Host},
	})
	if err != nil {
		return err
	}

	mux.Handle(target.Host+target.Path, endpoints.MCP)
	for path, handler := range endpoints.Metadata {
		mux.Handle(target.Host+path, handler)
	}

	return nil
}

// splitDocumentURI splits docs://{repo}/{id}.
func splitDocumentURI(uri string) (repo, id string, ok bool) {
	rest, found := strings.CutPrefix(uri, "docs://")
	if !found {
		return "", "", false
	}
	repo, id, found = strings.Cut(rest, "/")
	if !found || repo == "" || id == "" || strings.Contains(id, "/") {
		return "", "", false
	}

	return repo, id, true
}
