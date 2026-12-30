package doczshape

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// This file reconstructs how Docz mounts MCP at commit cb2642d: the SDK
// used directly, a bearer gate in front of it and the per-caller budget
// between the two. It is written the way Docz's source reads, so that the
// comparison catches a difference in the mcpkit handler and not one
// introduced here by sharing code with it.

const (
	protocolVersion = "2026-07-28"
	serverName      = "docz-api"
	publicScope     = "public:read"
	resourceScheme  = "docz://"
	mimeMarkdown    = "text/markdown"
	mimeJSON        = "application/json"

	// listTTLMs is Docz's cache hint on server/discover and every list.
	listTTLMs = 60 * 60 * 1000

	legacyMetadataPath = "/.well-known/oauth-protected-resource"
)

// instructions is Docz's text for a client's model.
const instructions = `docz-api serves a fleet's documentation: RFCs, ADRs, design documents,
implementation plans, investigations, and runbooks, one repository at a
time. Start with list_repos, then list_docs for a repository, then get_doc
for one document's markdown and typed fields. search_docs finds documents
across every repository you may read. get_impl_progress answers "how far
along is this plan" without the document's text. Every tool is read-only.`

// builtinTypes each get their own resource template beside the generic one.
var builtinTypes = []string{kindRFC, kindADR, "design", kindImpl, "investigation", "runbook"}

type sessionKey struct{}

// callerOf returns the subject the gate verified.
func callerOf(ctx context.Context) string {
	session, _ := ctx.Value(sessionKey{}).(claims) //nolint:errcheck // absent means the zero value, which reads nothing

	return session.Subject
}

// legacyServer builds the SDK server as Docz does.
func legacyServer(store *Store, version string) *sdk.Server {
	server := sdk.NewServer(
		&sdk.Implementation{Name: serverName, Version: version},
		&sdk.ServerOptions{
			Instructions:              instructions,
			SupportedProtocolVersions: []string{protocolVersion},
			SetCacheable: func(_ context.Context, req sdk.Request, c *sdk.Cacheable) {
				if _, read := req.(*sdk.ReadResourceRequest); read {
					return
				}
				c.TTLMs = listTTLMs
			},
		},
	)

	sdk.AddTool(server, &sdk.Tool{
		Name:        "list_repos",
		Description: "List every repository you may read, with its document types.",
		Annotations: legacyAnnotations("List repositories"),
	}, func(ctx context.Context, _ *sdk.CallToolRequest, _ struct{}) (*sdk.CallToolResult, ListReposOut, error) {
		out, err := store.listRepos(callerOf(ctx))

		return legacyResult(out.ResultText(), err), out, err
	})
	sdk.AddTool(server, &sdk.Tool{
		Name: "list_docs",
		Description: "List a repository's documents without their text: every type, " +
			"or one type by name, id prefix, or alias, optionally filtered by status.",
		Annotations: legacyAnnotations("List documents"),
	}, func(ctx context.Context, _ *sdk.CallToolRequest, in ListDocsIn) (*sdk.CallToolResult, ListDocsOut, error) {
		out, err := store.listDocs(callerOf(ctx), in)

		return legacyResult(out.ResultText(), err), out, err
	})
	sdk.AddTool(server, &sdk.Tool{
		Name: "get_doc",
		Description: "Read one document by its id (IMPL-0018): the summary, the full markdown, " +
			"its Confluence page when exported, and the typed fields its type parses to.",
		Annotations: legacyAnnotations("Read a document"),
	}, func(ctx context.Context, _ *sdk.CallToolRequest, in DocIn) (*sdk.CallToolResult, DocOut, error) {
		out, err := store.getDoc(callerOf(ctx), in)

		return legacyResult(out.ResultText(), err), out, err
	})
	sdk.AddTool(server, &sdk.Tool{
		Name: "search_docs",
		Description: "Full-text search across every repository you may read, with snippets and facet counts. " +
			"Filter by repo, type, status, author, or source (doc or page).",
		Annotations: legacyAnnotations("Search documents"),
	}, func(ctx context.Context, _ *sdk.CallToolRequest, in *SearchIn) (*sdk.CallToolResult, SearchOut, error) {
		out, err := store.searchDocs(callerOf(ctx), in)

		return legacyResult(out.ResultText(), err), out, err
	})
	sdk.AddTool(server, &sdk.Tool{
		Name: "get_impl_progress",
		Description: "How far along an implementation plan is: each phase's tasks with done and total counts " +
			"and its open questions, without the document's text.",
		Annotations: legacyAnnotations("Implementation progress"),
	}, func(ctx context.Context, _ *sdk.CallToolRequest, in DocIn) (*sdk.CallToolResult, ProgressOut, error) {
		out, err := store.implProgress(callerOf(ctx), in)

		return legacyResult(out.ResultText(), err), out, err
	})
	sdk.AddTool(server, &sdk.Tool{
		Name: "get_page",
		Description: "Read a repository's landing page (path \"index\"), its changelog (path \"changelog\"), " +
			"or a published page by its path.",
		Annotations: legacyAnnotations("Read a page"),
	}, func(ctx context.Context, _ *sdk.CallToolRequest, in PageIn) (*sdk.CallToolResult, PageOut, error) {
		out, err := store.getPage(callerOf(ctx), in)

		return legacyResult(out.ResultText(), err), out, err
	})

	legacyResources(server, store)

	return server
}

// legacyResources adds one template per built-in type and one generic. The
// lists hold templates because the documents a caller may see differ by
// caller.
func legacyResources(server *sdk.Server, store *Store) {
	read := func(ctx context.Context, req *sdk.ReadResourceRequest) (*sdk.ReadResourceResult, error) {
		uri := req.Params.URI
		markdown, fields, err := store.readDocument(callerOf(ctx), uri)
		if err != nil {
			return nil, sdk.ResourceNotFoundError(uri)
		}

		return &sdk.ReadResourceResult{Contents: []*sdk.ResourceContents{
			{URI: uri, MIMEType: mimeMarkdown, Text: markdown},
			{URI: uri, MIMEType: mimeJSON, Text: fields},
		}}, nil
	}
	for _, name := range builtinTypes {
		server.AddResourceTemplate(&sdk.ResourceTemplate{
			Name:        "docz-" + name,
			Title:       strings.ToUpper(name[:1]) + name[1:] + " documents",
			Description: fmt.Sprintf("One %s document by repository and id, as markdown and as its typed fields.", name),
			URITemplate: resourceScheme + "{owner}/{name}/" + name + "/{id}",
			MIMEType:    mimeMarkdown,
		}, read)
	}
	server.AddResourceTemplate(&sdk.ResourceTemplate{
		Name:        "docz-document",
		Title:       "Documents",
		Description: "One document of any type by repository, type, and id, as markdown and as its typed fields.",
		URITemplate: resourceScheme + "{owner}/{name}/{type}/{id}",
		MIMEType:    mimeMarkdown,
	}, read)
}

// legacyAnnotations are the same for every tool: read-only, idempotent and
// a closed world.
func legacyAnnotations(title string) *sdk.ToolAnnotations {
	closed := false

	return &sdk.ToolAnnotations{Title: title, ReadOnlyHint: true, IdempotentHint: true, OpenWorldHint: &closed}
}

// legacyResult is the one text block beside structuredContent. On an error
// it is nil and the SDK reports the error's text as the tool's failure.
func legacyResult(text string, err error) *sdk.CallToolResult {
	if err != nil {
		return nil
	}

	return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: text}}}
}

// legacyGate is Docz's bearer gate for a token caller: any failure is a
// 401 with the challenge, before the SDK sees the request. It checks no
// scope.
func legacyGate(verifier *tokenVerifier, metadataURL string, next http.Handler) http.Handler {
	challenge := fmt.Sprintf(`Bearer resource_metadata=%q, scope=%q`, metadataURL, publicScope)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		scheme, raw, ok := strings.Cut(r.Header.Get("Authorization"), " ")
		raw = strings.TrimSpace(raw)
		if !ok || !strings.EqualFold(scheme, "Bearer") || raw == "" {
			legacyError(w, http.StatusUnauthorized, challenge, "authentication required")

			return
		}
		session, err := verifier.verify(r.Context(), raw)
		if err != nil {
			legacyError(w, http.StatusUnauthorized, challenge, "authentication required")

			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), sessionKey{}, session)))
	})
}

// legacyLimit refuses a caller with no budget left: 429, Retry-After and
// the REST error envelope.
func legacyLimit(budget *Budget, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ok, retryAfter := budget.Allow(callerOf(r.Context()))
		if !ok {
			w.Header().Set("Retry-After", strconv.FormatInt(int64(math.Ceil(retryAfter.Seconds())), 10))
			legacyError(w, http.StatusTooManyRequests, "", "rate limited")

			return
		}
		next.ServeHTTP(w, r)
	})
}

// legacyError writes Docz's JSON error envelope.
func legacyError(w http.ResponseWriter, status int, challenge, message string) {
	if challenge != "" {
		w.Header().Set("WWW-Authenticate", challenge)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	// A failed write means the client went away; there is no one to tell.
	_, _ = fmt.Fprintf(w, "{\"error\":%q}\n", message) //nolint:errcheck // see above
}

// legacyMetadata serves the protected resource metadata at Docz's path.
func legacyMetadata(resourceURL, issuerURL string) http.Handler {
	document := fmt.Sprintf(
		`{"resource":%q,"authorization_servers":[%q],"bearer_methods_supported":["header"],"resource_name":%q,"scopes_supported":[%q]}`,
		resourceURL, issuerURL, serverName, publicScope,
	)

	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		// A failed write means the client went away; there is no one to tell.
		_, _ = w.Write([]byte(document)) //nolint:errcheck // see above
	})
}
