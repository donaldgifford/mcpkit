package doczshape_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/donaldgifford/mcpkit"
	"github.com/donaldgifford/mcpkit/examples/doczshape"
	"github.com/donaldgifford/mcpkit/identity"
	"github.com/donaldgifford/mcpkit/mcptest"
)

// at returns the value at a path of object keys and list indexes in a
// compared answer, or nil.
func at(value any, path ...any) any {
	for _, step := range path {
		switch key := step.(type) {
		case string:
			object, _ := value.(map[string]any)
			value = object[key]
		case int:
			list, _ := value.([]any)
			if key >= len(list) {
				return nil
			}
			value = list[key]
		}
	}

	return value
}

// names returns the name of every entry of a listing.
func names(listing any, field string) []string {
	entries, _ := listing.([]any)
	found := make([]string, 0, len(entries))
	for _, entry := range entries {
		name, _ := at(entry, field).(string)
		found = append(found, name)
	}
	slices.Sort(found)

	return found
}

// TestReconstructionServesTheRecordedContract holds the SDK-direct handler
// to what INV-0002 recorded from Docz's source, so that the comparison is
// against that contract and not merely against whatever this package
// happens to do.
func TestReconstructionServesTheRecordedContract(t *testing.T) {
	t.Parallel()

	w := newWorld(t, 1000)
	legacy := w.sides[doczshape.ModeLegacy]
	send := func(r *request) map[string]any { return legacy.send(t, r.build(t, w.tokens)) }

	t.Run("challenge", func(t *testing.T) {
		t.Parallel()
		resp, err := legacy.client.Do((&request{rpc: rpcListTools}).build(t, w.tokens))
		if err != nil {
			t.Fatalf("POST error = %v", err)
		}
		defer resp.Body.Close()

		const want = `Bearer resource_metadata="https://docz.example.test/.well-known/oauth-protected-resource", scope="public:read"`
		if got := resp.Header.Get("WWW-Authenticate"); resp.StatusCode != http.StatusUnauthorized || got != want {
			t.Errorf("status %d with challenge %q, want 401 with %q", resp.StatusCode, got, want)
		}
	})

	t.Run("discovery", func(t *testing.T) {
		t.Parallel()
		got := send(&request{token: tokenAlice, rpc: "server/discover"})

		result := at(got, "body", "result")
		if name := at(result, "_meta", "io.modelcontextprotocol/serverInfo", "name"); name != "docz-api" {
			t.Errorf("server name = %v, want docz-api", name)
		}
		if versions := render(at(result, "supportedVersions")); versions != `["2026-07-28"]` {
			t.Errorf("supported versions = %s, want only 2026-07-28", versions)
		}
		if ttl := render(at(result, "ttlMs")); ttl != "3600000" {
			t.Errorf("ttlMs = %s, want one hour", ttl)
		}
	})

	t.Run("tools", func(t *testing.T) {
		t.Parallel()
		got := send(&request{token: tokenAlice, rpc: rpcListTools})

		tools := at(got, "body", "result", "tools")
		want := []string{"get_doc", "get_impl_progress", "get_page", "list_docs", "list_repos", "search_docs"}
		if found := names(tools, "name"); !slices.Equal(found, want) {
			t.Errorf("tools = %v, want %v", found, want)
		}
		for i := range want {
			const hints = `{"idempotentHint":true,"openWorldHint":false,"readOnlyHint":true}`
			annotations, _ := at(tools, i, "annotations").(map[string]any)
			delete(annotations, "title")
			if rendered := render(annotations); rendered != hints {
				t.Errorf("%v annotations = %s, want %s", at(tools, i, "name"), rendered, hints)
			}
		}
		if ttl := render(at(got, "body", "result", "ttlMs")); ttl != "3600000" {
			t.Errorf("tools/list ttlMs = %s, want one hour", ttl)
		}
		if required := render(at(tools, 5, "inputSchema", "required")); required != `["query"]` {
			t.Errorf("search_docs required = %s, want only query", required)
		}
	})

	t.Run("templates", func(t *testing.T) {
		t.Parallel()
		got := send(&request{token: tokenAlice, rpc: "resources/templates/list"})

		want := []string{
			"docz://{owner}/{name}/adr/{id}", "docz://{owner}/{name}/design/{id}", "docz://{owner}/{name}/impl/{id}",
			"docz://{owner}/{name}/investigation/{id}", "docz://{owner}/{name}/rfc/{id}", "docz://{owner}/{name}/runbook/{id}",
			"docz://{owner}/{name}/{type}/{id}",
		}
		if found := names(at(got, "body", "result", "resourceTemplates"), "uriTemplate"); !slices.Equal(found, want) {
			t.Errorf("templates = %v, want %v", found, want)
		}
	})

	t.Run("read", func(t *testing.T) {
		t.Parallel()
		got := send(&request{token: tokenAlice, rpc: rpcReadResource, name: "docz://acme/handbook/rfc/RFC-0001"})

		contents := at(got, "body", "result", "contents")
		if first, second := at(contents, 0, "mimeType"), at(contents, 1, "mimeType"); first != "text/markdown" || second != "application/json" {
			t.Errorf("content types = %v then %v, want markdown then JSON", first, second)
		}
		if at(contents, 2) != nil {
			t.Error("a read returned more than two contents")
		}
	})

	t.Run("methods", func(t *testing.T) {
		t.Parallel()
		for _, method := range []string{http.MethodGet, http.MethodDelete} {
			if got := send(&request{method: method, token: tokenAlice}); render(got["status"]) != "405" {
				t.Errorf("%s status = %v, want 405", method, got["status"])
			}
		}
	})
}

// TestSpentBudget compares what a caller with no budget left is told.
func TestSpentBudget(t *testing.T) {
	t.Parallel()

	w := newWorld(t, 2)
	listRepos := call("list_repos", map[string]any{})
	for range 2 {
		if legacy, kit := w.both(t, &listRepos); render(legacy["status"]) != "200" || render(kit["status"]) != "200" {
			t.Fatalf("status within budget = %v and %v, want 200 from both", legacy["status"], kit["status"])
		}
	}
	w.clock.Advance(20 * time.Second)

	legacy, kit := w.both(t, &listRepos)

	// mcpkit answers in plain text where Docz uses its REST error
	// envelope. The status and the wait are the same.
	want := []intended{
		{pointer: "/body", legacy: `{"error":"rate limited"}`, kit: `"Too Many Requests"`},
		{pointer: "/headers/Content-Type", legacy: `"application/json"`, kit: `"text/plain"`},
	}
	got := compare("", legacy, kit)
	if len(got) != len(want) {
		t.Errorf("differences = %+v, want exactly %+v", got, want)
	}
	for i := range got {
		if !slices.ContainsFunc(want, func(w intended) bool { return w.matches(&got[i]) }) {
			t.Errorf("unlisted difference at %s: SDK-direct %s, mcpkit %s", got[i].pointer, got[i].legacy, got[i].kit)
		}
	}
	for mode, answer := range map[doczshape.Mode]map[string]any{doczshape.ModeLegacy: legacy, doczshape.ModeMCPKit: kit} {
		if render(answer["status"]) != "429" || at(answer, "headers", "Retry-After") != "40" || render(answer["storeReads"]) != "0" {
			t.Errorf("%s over budget = status %v, Retry-After %v, %v store reads; want 429, 40 and none",
				mode, answer["status"], at(answer, "headers", "Retry-After"), answer["storeReads"])
		}
	}

	// Another caller has a budget of their own.
	other := request{token: tokenBob, rpc: rpcCallTool, name: "list_repos", args: map[string]any{}}
	if legacy, kit := w.both(t, &other); render(legacy["status"]) != "200" || render(kit["status"]) != "200" {
		t.Errorf("another caller's status = %v and %v, want 200 from both", legacy["status"], kit["status"])
	}

	w.clock.Advance(40 * time.Second)
	if legacy, kit := w.both(t, &listRepos); render(legacy["status"]) != "200" || render(kit["status"]) != "200" {
		t.Errorf("status in the next window = %v and %v, want 200 from both", legacy["status"], kit["status"])
	}
}

// TestBudgetIsSharedWithTheRESTRoute checks that, under either handler, a
// caller's MCP and REST requests spend one budget.
func TestBudgetIsSharedWithTheRESTRoute(t *testing.T) {
	t.Parallel()

	w := newWorld(t, 2)
	rest := request{method: http.MethodGet, path: doczshape.RESTReposPath, token: tokenAlice}
	listRepos := call("list_repos", map[string]any{})

	for mode, s := range w.sides {
		if got := s.send(t, rest.build(t, w.tokens)); render(got["status"]) != "200" {
			t.Errorf("%s: REST status = %v, want 200", mode, got["status"])
		}
		if got := s.send(t, listRepos.build(t, w.tokens)); render(got["status"]) != "200" {
			t.Errorf("%s: MCP status = %v, want 200", mode, got["status"])
		}
		if got := s.send(t, listRepos.build(t, w.tokens)); render(got["status"]) != "429" {
			t.Errorf("%s: MCP status after a REST and an MCP request = %v, want 429 from a budget of 2", mode, got["status"])
		}
		if got := s.send(t, rest.build(t, w.tokens)); render(got["status"]) != "429" {
			t.Errorf("%s: REST status with the budget spent = %v, want 429", mode, got["status"])
		}
	}
}

// TestModeIsAStartupChoice starts one host's data under each mode in turn,
// ending where it began, as a rollout and its rollback would.
func TestModeIsAStartupChoice(t *testing.T) {
	t.Parallel()

	clock := mcptest.NewClock(epoch)
	identityNetwork := mcptest.NewNetwork(t)
	w := &world{clock: clock, issuer: mcptest.NewIssuer(t, identityNetwork, issuerURL, clock), audit: &auditLog{}}
	w.tokens = map[string]string{tokenAlice: w.issuer.AccessToken(t, &mcptest.TokenSpec{
		Subject: doczshape.Alice, ClientID: "agent-app", Audience: []string{resourceURL}, Scopes: []string{publicScope},
	})}
	// One store and one budget outlive every restart. Nothing in them
	// belongs to a handler.
	store, budget := doczshape.SyntheticStore(), doczshape.NewBudget(1000, clock.Now)

	getDoc := call("get_doc", handbookRFC)
	unauthenticated := request{rpc: rpcListTools}
	metadata := request{method: http.MethodGet, path: "/.well-known/oauth-protected-resource"}
	rest := request{method: http.MethodGet, path: doczshape.RESTReposPath, token: tokenAlice}

	var documents []string
	steps := []doczshape.Mode{doczshape.ModeLegacy, doczshape.ModeMCPKit, doczshape.ModeLegacy, doczshape.ModeOff}
	for _, mode := range steps {
		host := startHost(t, w, mode, store, budget, identityNetwork)
		send := func(r *request) map[string]any { return host.send(t, r.build(t, w.tokens)) }

		if got := send(&rest); render(got["status"]) != "200" {
			t.Errorf("%s: REST status = %v, want 200 in every mode", mode, got["status"])
		}
		if mode == doczshape.ModeOff {
			for _, r := range []*request{&getDoc, &unauthenticated, &metadata} {
				if got := send(r); render(got["status"]) != "404" {
					t.Errorf("off: %s %s status = %v, want 404", r.method, r.path, got["status"])
				}
			}

			continue
		}

		got := send(&getDoc)
		if render(got["status"]) != "200" || at(got, "body", "result", "isError") != nil {
			t.Fatalf("%s: get_doc = %s, want a result", mode, render(got))
		}
		documents = append(documents, render(at(got, "body", "result", "structuredContent")))

		// Which handler answered shows in the challenge.
		wantError := mode == doczshape.ModeMCPKit
		w.tokens[tokenGarbage] = "not-a-token"
		challenged := send(&request{token: tokenGarbage, rpc: rpcListTools})
		if _, hasError := at(challenged, "headers", "WWW-Authenticate").(map[string]any)["error"]; hasError != wantError {
			t.Errorf("%s: challenge = %v, want error parameter present = %t", mode, at(challenged, "headers", "WWW-Authenticate"), wantError)
		}
		if got := send(&metadata); render(got["status"]) != "200" {
			t.Errorf("%s: metadata at Docz's path status = %v, want 200", mode, got["status"])
		}
	}

	if len(documents) != 3 || documents[0] != documents[1] || documents[1] != documents[2] {
		t.Errorf("get_doc across legacy, mcpkit and legacy again = %v, want the same document each time", documents)
	}
}

// TestMCPKitCallsAreAuditedAsTheHostsCaller checks that the principal the
// host's own verifier accepted is who mcpkit authorizes and audits.
func TestMCPKitCallsAreAuditedAsTheHostsCaller(t *testing.T) {
	t.Parallel()

	w := newWorld(t, 1000)
	kit := w.sides[doczshape.ModeMCPKit]
	getDoc := call("get_doc", handbookRFC)
	legacyOnly := w.sides[doczshape.ModeLegacy].send(t, getDoc.build(t, w.tokens))
	if render(legacyOnly["status"]) != "200" || len(w.audit.all()) != 0 {
		t.Fatalf("the SDK-direct handler answered %v and recorded %d events, want 200 and none", legacyOnly["status"], len(w.audit.all()))
	}

	kit.send(t, getDoc.build(t, w.tokens))
	kit.store.Fail(true)
	kit.send(t, getDoc.build(t, w.tokens))

	events := w.audit.all()
	if len(events) != 2 {
		t.Fatalf("recorded %d events, want 2", len(events))
	}
	wantActor := mcpkit.Actor{Issuer: issuerURL, Subject: doczshape.Alice, ClientID: "agent-app", Kind: identity.KindUser}
	for i, wantOutcome := range []mcpkit.Outcome{mcpkit.OutcomeOK, mcpkit.OutcomeError} {
		event := events[i]
		if event.Actor != wantActor || event.Name != "get_doc" || event.Decision != mcpkit.DecisionAllow || event.Outcome != wantOutcome {
			t.Errorf("event %d = %+v, want get_doc allowed for %+v with outcome %s", i, event, wantActor, wantOutcome)
		}
	}
}

func TestNewHostRejectsBadConfig(t *testing.T) {
	t.Parallel()

	valid := func() *doczshape.Config {
		return &doczshape.Config{
			Mode: doczshape.ModeMCPKit, ResourceURL: resourceURL, IssuerURL: issuerURL, KeysURL: issuerURL + "/jwks",
			HTTPClient: http.DefaultClient, Store: doczshape.SyntheticStore(), Budget: doczshape.NewBudget(1, nil),
		}
	}
	if _, err := doczshape.NewHost(valid()); err != nil {
		t.Fatalf("NewHost(valid) error = %v", err)
	}

	tests := []struct {
		name   string
		change func(*doczshape.Config)
		want   string
	}{
		{name: "no store", change: func(c *doczshape.Config) { c.Store = nil }, want: "are required"},
		{name: "no budget", change: func(c *doczshape.Config) { c.Budget = nil }, want: "are required"},
		{name: "no HTTP client", change: func(c *doczshape.Config) { c.HTTPClient = nil }, want: "are required"},
		{name: "unknown mode", change: func(c *doczshape.Config) { c.Mode = "both" }, want: "is not one of"},
		{
			name:   "resource without a path",
			change: func(c *doczshape.Config) { c.ResourceURL = "https://docz.example.test" },
			want:   "https URL with a path",
		},
		{
			name:   "resource over http",
			change: func(c *doczshape.Config) { c.ResourceURL = "http://docz.example.test/mcp" },
			want:   "https URL with a path",
		},
		{name: "issuer over http", change: func(c *doczshape.Config) { c.IssuerURL = "http://id.example.test" }, want: "protect"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			cfg := valid()
			tt.change(cfg)

			_, err := doczshape.NewHost(cfg)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("NewHost() error = %v, want one containing %q", err, tt.want)
			}
		})
	}
	if _, err := doczshape.NewHost(nil); err == nil {
		t.Error("NewHost(nil) error = nil, want an error")
	}
}
