package doczshape

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/donaldgifford/mcpkit"
	"github.com/donaldgifford/mcpkit/identity"
	"github.com/donaldgifford/mcpkit/oauth/resource"
)

// This file mounts the same contract with mcpkit, as a host migrating from
// the SDK-direct handler would write it.

// readPermission is the one permission every operation needs. The host's
// own visibility rules, not policy, decide which repositories a caller
// reads.
const readPermission = "docs.read"

// subjectOf returns the subject mcpkit verified through the host's
// verifier.
func subjectOf(ctx context.Context) (string, bool) {
	principal, ok := identity.FromContext(ctx)

	return principal.Subject, ok
}

// kitTool adapts one of the store's reads to an mcpkit handler: the caller
// comes from the verified principal, and the store's error is translated
// to what mcpkit reports.
func kitTool[I, O any](read func(caller string, in I) (O, error)) mcpkit.ToolHandler[I, O] {
	return func(ctx context.Context, in I) (O, error) {
		caller, ok := subjectOf(ctx)
		if !ok {
			// Fail closed: with no verified caller the store is not asked.
			var zero O

			return zero, mcpkit.ErrNotFound
		}
		out, err := read(caller, in)

		return out, translate(err)
	}
}

// translate maps the host's errors to mcpkit's. Every kind of missing
// thing becomes the one not-found answer, which mcpkit words the same for
// all of them. Anything unrecognized is returned as it is and reaches the
// client as an opaque failure with a reference.
func translate(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, errSearchUnavailable):
		return mcpkit.Unavailable(errSearchUnavailable.Error(), err)
	case errors.Is(err, errRepoNotFound), errors.Is(err, errDocNotFound), errors.Is(err, errTypeNotFound),
		errors.Is(err, errPageNotFound), errors.Is(err, errIndexNotFound), errors.Is(err, errChangelogNotFound):
		return mcpkit.NotFound(err)
	default:
		return err
	}
}

// kitRegistry registers the six tools and seven templates.
func kitRegistry(cfg *Config) (*mcpkit.Registry, error) {
	authorizer := mcpkit.NewScopeAuthorizer(mcpkit.ScopeGrants{
		cfg.IssuerURL: {publicScope: {readPermission}},
	})
	registry, err := mcpkit.NewRegistry(&mcpkit.RegistryOptions{
		Name:         serverName,
		Version:      cfg.Version,
		Instructions: instructions,
		Permissions:  authorizer.Permissions(),
		Authorizer:   authorizer,
		Audit:        cfg.Audit,
		Now:          cfg.Now,
		// The catalog is the same for every caller, so Docz's one-hour
		// hint on the listings carries over.
		CatalogTTL: time.Hour,
	})
	if err != nil {
		return nil, err
	}
	store := cfg.Store

	tool := func(name, title, description string) *mcpkit.Tool {
		return &mcpkit.Tool{
			Name: name, Title: title, Description: description,
			Permission: readPermission, Effect: mcpkit.EffectRead, ClosedWorld: true,
		}
	}
	err = errors.Join(
		mcpkit.AddTool(registry,
			tool("list_repos", "List repositories", "List every repository you may read, with its document types."),
			kitTool(func(caller string, _ struct{}) (ListReposOut, error) { return store.listRepos(caller) })),
		mcpkit.AddTool(registry,
			tool("list_docs", "List documents", "List a repository's documents without their text: every type, "+
				"or one type by name, id prefix, or alias, optionally filtered by status."),
			kitTool(store.listDocs)),
		mcpkit.AddTool(registry,
			tool("get_doc", "Read a document", "Read one document by its id (IMPL-0018): the summary, the full markdown, "+
				"its Confluence page when exported, and the typed fields its type parses to."),
			kitTool(store.getDoc)),
		mcpkit.AddTool(registry,
			tool("search_docs", "Search documents", "Full-text search across every repository you may read, with snippets "+
				"and facet counts. Filter by repo, type, status, author, or source (doc or page)."),
			kitTool(store.searchDocs)),
		mcpkit.AddTool(registry,
			tool("get_impl_progress", "Implementation progress", "How far along an implementation plan is: each phase's "+
				"tasks with done and total counts and its open questions, without the document's text."),
			kitTool(store.implProgress)),
		mcpkit.AddTool(registry,
			tool("get_page", "Read a page", "Read a repository's landing page (path \"index\"), its changelog "+
				"(path \"changelog\"), or a published page by its path."),
			kitTool(store.getPage)),
	)
	if err != nil {
		return nil, err
	}

	read := func(ctx context.Context, uri string) ([]mcpkit.ResourceContent, error) {
		caller, ok := subjectOf(ctx)
		if !ok {
			return nil, mcpkit.ErrNotFound
		}
		markdown, fields, err := store.readDocument(caller, uri)
		if err != nil {
			return nil, mcpkit.NotFound(err)
		}

		return []mcpkit.ResourceContent{{MIMEType: mimeMarkdown, Text: markdown}, {MIMEType: mimeJSON, Text: fields}}, nil
	}
	template := func(name, title, description, pattern string) error {
		return registry.AddResourceTemplate(&mcpkit.ResourceTemplate{
			Name: name, Title: title, Description: description,
			URITemplate: resourceScheme + pattern, MIMEType: mimeMarkdown, Permission: readPermission,
		}, read)
	}
	for _, name := range builtinTypes {
		err = template(
			"docz-"+name,
			strings.ToUpper(name[:1])+name[1:]+" documents",
			fmt.Sprintf("One %s document by repository and id, as markdown and as its typed fields.", name),
			"{owner}/{name}/"+name+"/{id}",
		)
		if err != nil {
			return nil, err
		}
	}
	err = template("docz-document", "Documents",
		"One document of any type by repository, type, and id, as markdown and as its typed fields.",
		"{owner}/{name}/{type}/{id}")
	if err != nil {
		return nil, err
	}

	return registry, nil
}

// kitEndpoints protects the registry with the host's own verifier and
// returns what to mount.
func kitEndpoints(cfg *Config, verifier *tokenVerifier, host string) (*mcpkit.Endpoints, error) {
	registry, err := kitRegistry(cfg)
	if err != nil {
		return nil, fmt.Errorf("register: %w", err)
	}

	protection, err := resource.New(&resource.Config{
		Resource:     cfg.ResourceURL,
		ResourceName: serverName,
		// The existing issuer stays as it is. Its tokens are checked by
		// the verification code the host already has.
		Verifier: resource.VerifierFunc(func(ctx context.Context, token string) (*identity.Principal, error) {
			accepted, err := verifier.verify(ctx, token)
			if err != nil {
				return nil, err
			}

			return principalOf(&accepted), nil
		}),
		AuthorizationServers: []string{cfg.IssuerURL},
		RequiredScopes:       []string{publicScope},
		// Clients that learned Docz's metadata path keep working.
		MetadataAliases: []string{legacyMetadataPath},
	})
	if err != nil {
		return nil, fmt.Errorf("protect: %w", err)
	}

	limiter := mcpkit.LimiterFunc(func(r *http.Request) (bool, time.Duration) {
		// The same key the SDK-direct handler spends from, so the budget
		// is one budget whichever handler is mounted.
		caller, _ := subjectOf(r.Context())

		return cfg.Budget.Allow(caller)
	})

	return mcpkit.NewHTTP(registry, &mcpkit.HTTPConfig{
		Protector:        protection,
		AllowedHosts:     []string{host},
		PrincipalLimiter: limiter,
	})
}

// principalOf maps what the host's verifier accepted to a principal. A
// subject the host minted for a person starts with "user:"; anything else
// is a service.
func principalOf(accepted *claims) *identity.Principal {
	kind := identity.KindService
	if strings.HasPrefix(accepted.Subject, "user:") {
		kind = identity.KindUser
	}

	return &identity.Principal{
		Issuer:   accepted.Issuer,
		Subject:  accepted.Subject,
		ClientID: accepted.ClientID,
		Kind:     kind,
		Scopes:   accepted.Scopes,
	}
}
