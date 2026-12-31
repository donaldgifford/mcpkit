package doczshape_test

import (
	"fmt"
	"net/http"
	"path"
	"testing"

	"github.com/donaldgifford/mcpkit/examples/doczshape"
)

// parityCase is one request and the store state it is sent in.
type parityCase struct {
	name    string
	request request
	// status is what the reconstruction must answer. It is stated so that
	// two handlers agreeing on a wrong answer still fails.
	status int
	// setup changes a store before the request. Both stores get it, and
	// both are put back afterwards.
	setup func(*doczshape.Store)
}

func call(tool string, args map[string]any) request {
	return request{token: tokenAlice, rpc: rpcCallTool, name: tool, args: args}
}

func read(uri string) request {
	return request{token: tokenAlice, rpc: rpcReadResource, name: uri}
}

var handbookRFC = map[string]any{"repo": "acme/handbook", "id": "RFC-0001"}

func parityCases() []parityCase {
	return []parityCase{
		// Credentials.
		{name: "no token", status: 401, request: request{rpc: rpcListTools}},
		{name: "malformed token", status: 401, request: request{token: tokenGarbage, rpc: rpcListTools}},
		{name: "expired token", status: 401, request: request{token: tokenExpired, rpc: rpcListTools}},
		{name: "token for another audience", status: 401, request: request{token: tokenWrongAudience, rpc: rpcListTools}},
		{name: "ID token", status: 200, request: request{token: tokenID, rpc: rpcCallTool, name: "list_repos", args: map[string]any{}}},
		{
			name:    "token without the scope",
			status:  200,
			request: request{token: tokenNoScope, rpc: rpcCallTool, name: "list_repos", args: map[string]any{}},
		},
		{name: "foreign origin", status: 200, request: request{token: tokenAlice, origin: "https://evil.example", rpc: rpcListTools}},

		// Transport.
		{name: "GET", status: 405, request: request{method: http.MethodGet, token: tokenAlice}},
		{name: "DELETE", status: 405, request: request{method: http.MethodDelete, token: tokenAlice}},

		// Catalog.
		{name: "server/discover", status: 200, request: request{token: tokenAlice, rpc: "server/discover"}},
		{name: "tools/list", status: 200, request: request{token: tokenAlice, rpc: rpcListTools}},
		{name: "resources/templates/list", status: 200, request: request{token: tokenAlice, rpc: "resources/templates/list"}},
		{name: "resources/list", status: 200, request: request{token: tokenAlice, rpc: "resources/list"}},

		// Tools.
		{name: "list_repos", status: 200, request: call("list_repos", map[string]any{})},
		{
			name:    "list_repos as another caller",
			status:  200,
			request: request{token: tokenBob, rpc: rpcCallTool, name: "list_repos", args: map[string]any{}},
		},
		{name: "list_docs", status: 200, request: call("list_docs", map[string]any{"repo": "acme/handbook"})},
		{
			name:    "list_docs by type and status",
			status:  200,
			request: call("list_docs", map[string]any{"repo": "acme/handbook", "type": "ADR", "status": "proposed"}),
		},
		{name: "list_docs of an unknown type", status: 200, request: call("list_docs", map[string]any{"repo": "acme/handbook", "type": "memo"})},
		{name: "get_doc", status: 200, request: call("get_doc", handbookRFC)},
		{name: "search_docs", status: 200, request: call("search_docs", map[string]any{"query": "paved road", "limit": 2})},
		{name: "get_impl_progress", status: 200, request: call("get_impl_progress", map[string]any{"repo": "acme/handbook", "id": "IMPL-0001"})},
		{name: "get_page index", status: 200, request: call("get_page", map[string]any{"repo": "acme/handbook", "path": "index"})},
		{name: "get_page published", status: 200, request: call("get_page", map[string]any{"repo": "acme/handbook", "path": "guides/setup"})},

		// Tool failures.
		{
			name:    "get_doc in another caller's repository",
			status:  200,
			request: call("get_doc", map[string]any{"repo": "acme/private", "id": "RFC-0001"}),
		},
		{name: "get_doc in a hidden repository", status: 200, request: call("get_doc", map[string]any{"repo": "acme/archived", "id": "RFC-0001"})},
		{name: "get_doc in a missing repository", status: 200, request: call("get_doc", map[string]any{"repo": "acme/nowhere", "id": "RFC-0001"})},
		{name: "get_doc of a missing document", status: 200, request: call("get_doc", map[string]any{"repo": "acme/handbook", "id": "RFC-0099"})},
		{name: "get_page with no index", status: 200, request: call("get_page", map[string]any{"repo": "acme/bare", "path": "index"})},
		{name: "get_doc without a required argument", status: 200, request: call("get_doc", map[string]any{"repo": "acme/handbook"})},
		{name: "unknown tool", status: 400, request: call("delete_doc", handbookRFC)},
		{
			name: "search with no search backend", status: 200, request: call("search_docs", map[string]any{"query": "paved road"}),
			setup: func(s *doczshape.Store) { s.SetSearch(false) },
		},
		{name: "store failure", status: 200, request: call("get_doc", handbookRFC), setup: func(s *doczshape.Store) { s.Fail(true) }},

		// Resources.
		{name: "read a document", status: 200, request: read("docz://acme/handbook/rfc/RFC-0001")},
		{name: "read through the generic template", status: 200, request: read("docz://acme/handbook/RFC/RFC-0001")},
		{name: "read another caller's document", status: 400, request: read("docz://acme/private/rfc/RFC-0001")},
		{name: "read a missing document", status: 400, request: read("docz://acme/handbook/rfc/RFC-0099")},
		{name: "read a URI no template matches", status: 400, request: read("docz://acme/handbook")},

		// Metadata.
		{name: "metadata at Docz's path", status: 200, request: request{method: http.MethodGet, path: "/.well-known/oauth-protected-resource"}},
		{
			name:    "metadata at the RFC 9728 path",
			status:  404,
			request: request{method: http.MethodGet, path: "/.well-known/oauth-protected-resource/mcp"},
		},
	}
}

// anyValue in an intended difference matches whatever is there.
const anyValue = "*"

// intended is one difference between the handlers that is meant. The
// pointer may use * for one path segment.
type intended struct {
	pointer string
	legacy  string
	kit     string
}

func (i *intended) matches(d *difference) bool {
	if ok, err := path.Match(i.pointer, d.pointer); err != nil || !ok {
		return false
	}

	return (i.legacy == anyValue || i.legacy == d.legacy) && (i.kit == anyValue || i.kit == d.kit)
}

// The challenge of a refused credential.
//
// mcpkit answers in plain text where Docz uses its REST error envelope; a
// client acts on the status and the challenge. mcpkit advertises the RFC
// 9728 metadata path for a resource that has a path, and serves Docz's
// path as an alias so a client that learned it keeps working.
var refusedCredential = []intended{
	{pointer: "/body", legacy: `{"error":"authentication required"}`, kit: `"Unauthorized"`},
	{pointer: "/headers/Content-Type", legacy: `"application/json"`, kit: `"text/plain"`},
	{
		pointer: "/headers/WWW-Authenticate/resource_metadata",
		legacy:  `"https://docz.example.test/.well-known/oauth-protected-resource"`,
		kit:     `"https://docz.example.test/.well-known/oauth-protected-resource/mcp"`,
	},
}

// A token that was presented and refused is also told so, as RFC 6750
// section 3.1 asks.
var refusedToken = append([]intended{
	{pointer: "/headers/WWW-Authenticate/error", legacy: absent, kit: `"invalid_token"`},
}, refusedCredential...)

// refusedBeforeTheSDK is a request Docz serves and mcpkit refuses with
// status and text, before the SDK or the store sees it.
func refusedBeforeTheSDK(status int, text string) []intended {
	return []intended{
		{pointer: "/status", legacy: "200", kit: fmt.Sprint(status)},
		{pointer: "/body", legacy: anyValue, kit: fmt.Sprintf("%q", text)},
		{pointer: "/headers/Content-Type", legacy: `"text/event-stream"`, kit: `"text/plain"`},
		{pointer: "/headers/Cache-Control", legacy: `"no-cache, no-transform"`, kit: absent},
	}
}

// notFound is a missing thing: Docz names what was missing and mcpkit
// gives one answer for all of them. Both say the same for a repository
// that is hidden, another caller's or absent.
func notFound(legacyText string) []intended {
	return []intended{{pointer: "/body/result/content/0/text", legacy: fmt.Sprintf("%q", legacyText), kit: `"not found"`}}
}

// A resource's contents depend on who asked, so mcpkit marks them private
// to the caller. Docz leaves the SDK's default. Both are immediately stale.
var privateRead = []intended{{pointer: "/body/result/cacheScope", legacy: `"public"`, kit: `"private"`}}

// intendedDifferences lists, by case, every difference that is meant. A
// difference that is not here fails the comparison, and so does an entry
// here that no longer occurs.
var intendedDifferences = map[string][]intended{
	"no token":                   refusedCredential,
	"malformed token":            refusedToken,
	"expired token":              refusedToken,
	"token for another audience": refusedToken,

	// Docz's gate checks no scope: any token it verifies is served. mcpkit
	// requires the scope the challenge advertises before anything runs.
	"token without the scope": append(refusedBeforeTheSDK(http.StatusForbidden, "Forbidden"),
		intended{
			pointer: "/headers/WWW-Authenticate", legacy: absent,
			kit: `{"error":"insufficient_scope","resource_metadata":` +
				`"https://docz.example.test/.well-known/oauth-protected-resource/mcp","scheme":"Bearer","scope":"public:read"}`,
		},
		intended{pointer: "/storeReads", legacy: "1", kit: "0"},
	),

	// mcpkit refuses a browser origin that is not on its allowlist. The
	// SDK-direct handler has no origin check.
	"foreign origin": refusedBeforeTheSDK(http.StatusForbidden, "Forbidden"),

	// mcpkit sets the tool's top-level title as well as the older
	// annotations.title, which both handlers send. A client ignores a
	// field it does not know.
	"tools/list": {{pointer: "/body/result/tools/*/title", legacy: absent, kit: anyValue}},

	"list_docs of an unknown type":           notFound("type not found"),
	"get_doc in another caller's repository": notFound("repo not found"),
	"get_doc in a hidden repository":         notFound("repo not found"),
	"get_doc in a missing repository":        notFound("repo not found"),
	"get_doc of a missing document":          notFound("document not found"),
	"get_page with no index":                 notFound("index not found"),

	// mcpkit adds the audit event's ID to a failure that an operator may
	// need to look up.
	"search with no search backend": {{
		pointer: "/body/result/content/0/text", legacy: `"search unavailable"`, kit: `"search unavailable (reference <id>)"`,
	}},
	"store failure": {{
		pointer: "/body/result/content/0/text", legacy: `"internal error"`, kit: `"the request could not be completed (reference <id>)"`,
	}},

	"read a document":                   privateRead,
	"read through the generic template": privateRead,

	// Only mcpkit serves the RFC 9728 path.
	"metadata at the RFC 9728 path": {
		{pointer: "/status", legacy: "404", kit: "200"},
		{pointer: "/body", legacy: `"404 page not found"`, kit: anyValue},
		{pointer: "/headers/Content-Type", legacy: `"text/plain"`, kit: `"application/json"`},
		{pointer: "/headers/Cache-Control", legacy: absent, kit: `"no-store"`},
	},
}

// TestReconstructedParity sends each request to the SDK-direct
// reconstruction of Docz and to the mcpkit handler and fails on any
// difference that is not listed as intended.
//
// It compares mcpkit with a reconstruction written from Docz's source, not
// with Docz. See the package documentation for what that does and does not
// show.
func TestReconstructedParity(t *testing.T) {
	w := newWorld(t, 1000)
	answers := map[doczshape.Mode]map[string]string{doczshape.ModeLegacy: {}, doczshape.ModeMCPKit: {}}
	listed := make(map[string]bool, len(intendedDifferences))

	// The cases share the stores, so neither they nor the test run in
	// parallel.
	for _, tc := range parityCases() {
		t.Run(tc.name, func(t *testing.T) {
			listed[tc.name] = true
			defer func() {
				for _, s := range w.sides {
					s.store.SetSearch(true)
					s.store.Fail(false)
				}
			}()
			if tc.setup != nil {
				for _, s := range w.sides {
					tc.setup(s.store)
				}
			}

			legacy, kit := w.both(t, &tc.request)
			answers[doczshape.ModeLegacy][tc.name] = render(legacy["body"])
			answers[doczshape.ModeMCPKit][tc.name] = render(kit["body"])

			if got := render(legacy["status"]); got != fmt.Sprint(tc.status) {
				t.Errorf("reconstruction status = %s, want %d", got, tc.status)
			}

			want := intendedDifferences[tc.name]
			occurred := make([]bool, len(want))
			for _, d := range compare("", legacy, kit) {
				matched := false
				for i := range want {
					if want[i].matches(&d) {
						matched, occurred[i] = true, true
					}
				}
				if !matched {
					t.Errorf("unlisted difference at %s\n  SDK-direct: %s\n  mcpkit:     %s", d.pointer, d.legacy, d.kit)
				}
			}
			for i := range want {
				if !occurred[i] {
					t.Errorf("intended difference at %s did not occur: want SDK-direct %s, mcpkit %s",
						want[i].pointer, want[i].legacy, want[i].kit)
				}
			}
		})
	}

	for name := range intendedDifferences {
		if !listed[name] {
			t.Errorf("intended differences are listed for %q, which is not a case", name)
		}
	}

	// Existence hiding: on each handler, a repository the caller may not
	// read and a hidden one are answered exactly as one that is absent.
	for mode, byCase := range answers {
		missing := byCase["get_doc in a missing repository"]
		for _, name := range []string{"get_doc in another caller's repository", "get_doc in a hidden repository"} {
			if byCase[name] != missing {
				t.Errorf("%s: %q is answered %s, want the answer for a missing repository, %s", mode, name, byCase[name], missing)
			}
		}
	}
}
