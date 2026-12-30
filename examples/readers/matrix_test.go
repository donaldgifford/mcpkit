package readers_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptrace"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/donaldgifford/mcpkit"
	"github.com/donaldgifford/mcpkit/examples/readers"
	"github.com/donaldgifford/mcpkit/mcptest"
)

// The matrix adds two callers to the synthetic ones. Both belong to
// repositories, so only the credential or the policy stands between them
// and the data.
const (
	// intruder belongs to every repository at both resources but never
	// presents an acceptable credential.
	intruder = "intruder"
	// auditorC belongs to alpha at Guardian and holds both Guardian scopes.
	auditorC = "auditor-c"
)

// matrixStores returns the synthetic data with the matrix callers added.
func matrixStores() (*readers.DocStore, *readers.ControlStore) {
	docs := readers.NewDocStore(
		readers.Membership{
			reader(readers.ReaderA): {"alpha"},
			reader(readers.ReaderB): {"beta"},
			reader(intruder):        {"alpha", "beta"},
		},
		readers.Document{Repo: "alpha", ID: "runbook", Title: "Alpha runbook", Text: "alpha text"},
		readers.Document{Repo: "beta", ID: "design", Title: "Beta design", Text: "beta text"},
	)
	controls := readers.NewControlStore(
		readers.Membership{
			reader(readers.AuditorA): {"alpha"},
			reader(readers.AuditorB): {"beta", "gamma"},
			reader(auditorC):         {"alpha"},
			reader(intruder):         {"alpha", "beta", "gamma"},
		},
		readers.Controls{Repo: "alpha", Passing: 3, Failing: []string{"branch-protection"}},
		readers.Controls{Repo: "beta", Passing: 2, Failing: []string{"codeowners", "secret-scanning"}},
		readers.Controls{Repo: "gamma", Passing: 5},
	)

	return docs, controls
}

func getDocument(repo, id string) *sdk.CallToolParams {
	return &sdk.CallToolParams{Name: "get_document", Arguments: map[string]any{"repo": repo, "id": id}}
}

// wireError returns the JSON-RPC error inside err.
func wireError(t *testing.T, err error) *jsonrpc.Error {
	t.Helper()

	var wire *jsonrpc.Error
	if !errors.As(err, &wire) {
		t.Fatalf("error = %v (%T), want a *jsonrpc.Error", err, err)
	}

	return wire
}

// TestDiscoveryFromChallenge walks the path a client takes with no prior
// knowledge: the challenge names the metadata, the metadata names the
// issuer, and a token from that issuer for that resource is accepted.
func TestDiscoveryFromChallenge(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		resourceURL  string
		tool         string
		wantMetadata string
		wantScope    string
		subject      string
	}{
		{
			name: "docs", resourceURL: readers.DocsURL, tool: "get_document",
			wantMetadata: docsMeta, wantScope: readers.DocsScope, subject: readers.ReaderA,
		},
		{
			name: "guardian", resourceURL: readers.GuardianURL, tool: "get_summary",
			wantMetadata: guardMeta, wantScope: readers.GuardianScope, subject: readers.AuditorA,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t, nil, nil)

			call := &rawCall{url: tt.resourceURL, tool: tt.tool, arguments: map[string]any{}}
			refused := call.send(t.Context(), t, f.client)
			if refused.status != http.StatusUnauthorized {
				t.Fatalf("POST without a token status = %d, want 401", refused.status)
			}
			if got := refused.param("resource_metadata"); got != tt.wantMetadata {
				t.Fatalf("challenge resource_metadata = %q, want %q", got, tt.wantMetadata)
			}
			if got := refused.param("scope"); got != tt.wantScope {
				t.Errorf("challenge scope = %q, want %q", got, tt.wantScope)
			}
			if got := refused.param("error"); got != "" {
				t.Errorf("challenge error = %q, want none for a request with no token", got)
			}

			var protected struct {
				Resource             string   `json:"resource"`
				AuthorizationServers []string `json:"authorization_servers"`
			}
			status, body := f.get(t, refused.param("resource_metadata"), "")
			if status != http.StatusOK {
				t.Fatalf("GET resource metadata status = %d, want 200", status)
			}
			if err := json.Unmarshal(body, &protected); err != nil {
				t.Fatalf("resource metadata is not JSON: %v", err)
			}
			if protected.Resource != tt.resourceURL {
				t.Fatalf("metadata resource = %q, want %q", protected.Resource, tt.resourceURL)
			}
			if len(protected.AuthorizationServers) != 1 {
				t.Fatalf("metadata authorization_servers = %v, want one issuer", protected.AuthorizationServers)
			}

			// RFC 8414 puts the well-known segment before the issuer path.
			discovered := protected.AuthorizationServers[0]
			issuerMeta := strings.Replace(discovered, "/realms/", "/.well-known/oauth-authorization-server/realms/", 1)
			var server struct {
				Issuer  string `json:"issuer"`
				JWKSURI string `json:"jwks_uri"`
			}
			status, body = f.get(t, issuerMeta, "")
			if status != http.StatusOK {
				t.Fatalf("GET %s status = %d, want 200", issuerMeta, status)
			}
			if err := json.Unmarshal(body, &server); err != nil {
				t.Fatalf("issuer metadata is not JSON: %v", err)
			}
			if server.Issuer != f.issuer.URL() || server.JWKSURI != f.issuer.JWKSURL() {
				t.Errorf("issuer metadata = %+v, want issuer %s and keys at %s", server, f.issuer.URL(), f.issuer.JWKSURL())
			}

			call.token = f.issuer.AccessToken(t, &mcptest.TokenSpec{
				Subject:  tt.subject,
				ClientID: agentClient,
				Audience: []string{protected.Resource},
				Scopes:   []string{refused.param("scope")},
			})
			if accepted := call.send(t.Context(), t, f.client); accepted.status != http.StatusOK {
				t.Errorf("POST with a token for the discovered resource status = %d, want 200: %s",
					accepted.status, accepted.body)
			}
		})
	}
}

// TestRejectedBeforeDispatch sends credentials that must be refused by the
// HTTP layer. Every one belongs to a caller the stores would serve, and
// every token differs from an acceptable one in a single respect, so each
// row fails for the reason it names. Nothing may reach policy or storage.
//
// The rows run in order, not in parallel, because the checks after them
// read counters the whole fixture shares.
func TestRejectedBeforeDispatch(t *testing.T) {
	docs, controls := matrixStores()
	f := newFixture(t, docs, controls)

	type row struct {
		name        string
		resourceURL string
		tool        string
		arguments   map[string]any
		// token mints the credential; nil sends none.
		token      func(t *testing.T) string
		wantStatus int
		wantError  string
	}
	atDocs := func(name string, token func(*testing.T) string, status int, code string) row {
		return row{
			name: name, resourceURL: readers.DocsURL, tool: "get_document",
			arguments: map[string]any{"repo": "alpha", "id": "runbook"},
			token:     token, wantStatus: status, wantError: code,
		}
	}
	atGuardian := func(name string, token func(*testing.T) string, status int, code string) row {
		return row{
			name: name, resourceURL: readers.GuardianURL, tool: "get_summary",
			arguments: map[string]any{},
			token:     token, wantStatus: status, wantError: code,
		}
	}
	access := func(change func(*mcptest.TokenSpec), base *mcptest.TokenSpec) func(*testing.T) string {
		return func(t *testing.T) string {
			t.Helper()
			change(base)

			return f.issuer.AccessToken(t, base)
		}
	}

	rows := []row{
		atDocs("docs: no token", nil, http.StatusUnauthorized, ""),
		atGuardian("guardian: no token", nil, http.StatusUnauthorized, ""),
		atGuardian("guardian: reader A's Docs token reused",
			access(func(*mcptest.TokenSpec) {}, docsToken(readers.ReaderA)),
			http.StatusUnauthorized, "invalid_token"),
		atGuardian("guardian: Guardian scope but Docs audience",
			access(func(s *mcptest.TokenSpec) { s.Audience = []string{readers.DocsURL} }, guardianToken(intruder)),
			http.StatusUnauthorized, "invalid_token"),
		atDocs("docs: Docs scope but Guardian audience",
			access(func(s *mcptest.TokenSpec) { s.Audience = []string{readers.GuardianURL} }, docsToken(intruder)),
			http.StatusUnauthorized, "invalid_token"),
		atDocs("docs: audience is the host without the path",
			access(func(s *mcptest.TokenSpec) { s.Audience = []string{"https://docs.example.test"} }, docsToken(intruder)),
			http.StatusUnauthorized, "invalid_token"),
		atDocs("docs: ID token",
			func(t *testing.T) string {
				t.Helper()

				return f.issuer.IDToken(t, docsToken(intruder))
			},
			http.StatusUnauthorized, "invalid_token"),
		atGuardian("guardian: ID token",
			func(t *testing.T) string {
				t.Helper()

				return f.issuer.IDToken(t, guardianToken(intruder))
			},
			http.StatusUnauthorized, "invalid_token"),
		atDocs("docs: expired",
			access(func(s *mcptest.TokenSpec) { s.TTL = -time.Minute }, docsToken(intruder)),
			http.StatusUnauthorized, "invalid_token"),
		atDocs("docs: another issuer",
			access(func(s *mcptest.TokenSpec) { s.Issuer = "https://id.example.test/realms/other" }, docsToken(intruder)),
			http.StatusUnauthorized, "invalid_token"),
		atDocs("docs: valid caller with an unrelated scope",
			access(func(s *mcptest.TokenSpec) { s.Scopes = []string{"profile:read"} }, docsToken(intruder)),
			http.StatusForbidden, "insufficient_scope"),
		atDocs("docs: valid caller with Guardian's scope",
			access(func(s *mcptest.TokenSpec) { s.Scopes = []string{readers.GuardianScope} }, docsToken(intruder)),
			http.StatusForbidden, "insufficient_scope"),
		atGuardian("guardian: findings scope without the required scope",
			access(func(s *mcptest.TokenSpec) { s.Scopes = []string{readers.FindingsScope} }, guardianToken(intruder)),
			http.StatusForbidden, "insufficient_scope"),
	}

	for _, tt := range rows {
		t.Run(tt.name, func(t *testing.T) {
			call := &rawCall{url: tt.resourceURL, tool: tt.tool, arguments: tt.arguments}
			if tt.token != nil {
				call.token = tt.token(t)
			}
			got := call.send(t.Context(), t, f.client)

			if got.status != tt.wantStatus {
				t.Errorf("status = %d, want %d", got.status, tt.wantStatus)
			}
			if code := got.param("error"); code != tt.wantError {
				t.Errorf("challenge error = %q, want %q", code, tt.wantError)
			}
			wantMetadata, wantScope := docsMeta, readers.DocsScope
			if tt.resourceURL == readers.GuardianURL {
				wantMetadata, wantScope = guardMeta, readers.GuardianScope
			}
			if metadata := got.param("resource_metadata"); metadata != wantMetadata {
				t.Errorf("challenge resource_metadata = %q, want %q", metadata, wantMetadata)
			}
			if scope := got.param("scope"); scope != wantScope {
				t.Errorf("challenge scope = %q, want %q", scope, wantScope)
			}
			if strings.Contains(string(got.body), "alpha") {
				t.Errorf("refusal body carries data: %s", got.body)
			}
		})
	}

	// This fixture has served nothing but refusals.
	if events := f.audit.all(); len(events) != 0 {
		t.Errorf("audit events after refusals = %+v, want none: the calls were never dispatched", events)
	}
	if n := docs.Reads() + controls.Reads(); n != 0 {
		t.Errorf("storage reads after refusals = %d, want 0", n)
	}

	// The same requests are served once the credential is acceptable, so
	// the refusals above were about the credential and nothing else.
	for _, call := range []*rawCall{
		{
			url: readers.DocsURL, tool: "get_document", arguments: map[string]any{"repo": "alpha", "id": "runbook"},
			token: f.issuer.AccessToken(t, docsToken(intruder)),
		},
		{
			url: readers.GuardianURL, tool: "get_summary", arguments: map[string]any{},
			token: f.issuer.AccessToken(t, guardianToken(intruder)),
		},
	} {
		if got := call.send(t.Context(), t, f.client); got.status != http.StatusOK || !strings.Contains(string(got.body), "alpha") {
			t.Errorf("POST %s with an acceptable token = %d %s, want 200 with data", call.url, got.status, got.body)
		}
	}
	if n := docs.ReadsBy(reader(intruder)) + controls.ReadsBy(reader(intruder)); n != 2 {
		t.Errorf("storage reads after two served calls = %d, want 2", n)
	}
}

// TestScopedReads is the allowed half of the matrix: each caller sees its
// own repositories and cannot tell a hidden object from a missing one.
//
// The rows run in order, not in parallel, because each checks the audit
// events and storage reads its own calls added.
func TestScopedReads(t *testing.T) {
	docs, controls := matrixStores()
	f := newFixture(t, docs, controls)

	t.Run("documents", func(t *testing.T) {
		tests := []struct {
			subject string
			own     [2]string
			hidden  [2]string
			title   string
		}{
			{subject: readers.ReaderA, own: [2]string{"alpha", "runbook"}, hidden: [2]string{"beta", "design"}, title: "Alpha runbook"},
			{subject: readers.ReaderB, own: [2]string{"beta", "design"}, hidden: [2]string{"alpha", "runbook"}, title: "Beta design"},
		}
		for _, tt := range tests {
			t.Run(tt.subject, func(t *testing.T) {
				session := f.connect(t, readers.DocsURL, docsToken(tt.subject))

				own, err := session.CallTool(t.Context(), getDocument(tt.own[0], tt.own[1]))
				if err != nil {
					t.Fatalf("CallTool(own) error = %v", err)
				}
				if got := structured[readers.Document](t, own); got.Title != tt.title || got.Repo != tt.own[0] {
					t.Errorf("own document = %+v, want %q in %s", got, tt.title, tt.own[0])
				}

				// A hidden document and one that does not exist must look
				// the same through the tool.
				hidden, err := session.CallTool(t.Context(), getDocument(tt.hidden[0], tt.hidden[1]))
				if err != nil {
					t.Fatalf("CallTool(hidden) error = %v", err)
				}
				missing, err := session.CallTool(t.Context(), getDocument(tt.own[0], "absent"))
				if err != nil {
					t.Fatalf("CallTool(missing) error = %v", err)
				}
				if !hidden.IsError || !missing.IsError || text(t, hidden) != "not found" || text(t, missing) != "not found" {
					t.Errorf("hidden = (%v, %q), missing = (%v, %q); want both to be the error %q",
						hidden.IsError, text(t, hidden), missing.IsError, text(t, missing), "not found")
				}
				if hidden.StructuredContent != nil {
					t.Errorf("hidden document structured content = %v, want none", hidden.StructuredContent)
				}

				// And through the resource read.
				ownURI := "docs://" + tt.own[0] + "/" + tt.own[1]
				read, err := session.ReadResource(t.Context(), &sdk.ReadResourceParams{URI: ownURI})
				if err != nil || len(read.Contents) != 1 || read.Contents[0].Text != tt.own[0]+" text" {
					t.Errorf("ReadResource(%s) = %+v, %v; want the caller's own text", ownURI, read, err)
				}
				hiddenURI := "docs://" + tt.hidden[0] + "/" + tt.hidden[1]
				missingURI := "docs://" + tt.own[0] + "/absent"
				_, hiddenErr := session.ReadResource(t.Context(), &sdk.ReadResourceParams{URI: hiddenURI})
				_, missingErr := session.ReadResource(t.Context(), &sdk.ReadResourceParams{URI: missingURI})
				gotHidden, gotMissing := wireError(t, hiddenErr), wireError(t, missingErr)
				if gotHidden.Code != gotMissing.Code ||
					strings.ReplaceAll(gotHidden.Message, hiddenURI, "") != strings.ReplaceAll(gotMissing.Message, missingURI, "") {
					t.Errorf("hidden read error = {%d %q}, missing = {%d %q}; want them equal apart from the URI",
						gotHidden.Code, gotHidden.Message, gotMissing.Code, gotMissing.Message)
				}

				// Hidden and missing reads were allowed by policy and
				// answered by the store, which is what hid them.
				var outcomes []mcpkit.Outcome
				for _, event := range f.audit.by(tt.subject) {
					if event.Decision != mcpkit.DecisionAllow {
						t.Errorf("audit decision for %s %s = %q, want allow", event.Name, event.Target, event.Decision)
					}
					outcomes = append(outcomes, event.Outcome)
				}
				want := []mcpkit.Outcome{
					mcpkit.OutcomeOK, mcpkit.OutcomeNotFound, mcpkit.OutcomeNotFound,
					mcpkit.OutcomeOK, mcpkit.OutcomeNotFound, mcpkit.OutcomeNotFound,
				}
				if !slices.Equal(outcomes, want) {
					t.Errorf("audit outcomes = %v, want %v", outcomes, want)
				}
				if n := docs.ReadsBy(reader(tt.subject)); n != 6 {
					t.Errorf("document reads by %s = %d, want 6", tt.subject, n)
				}
			})
		}
	})

	t.Run("summaries", func(t *testing.T) {
		tests := []struct {
			subject string
			want    readers.Summary
		}{
			{subject: readers.AuditorA, want: readers.Summary{Repositories: []string{"alpha"}, Passing: 3, Failing: 1}},
			{subject: readers.AuditorB, want: readers.Summary{Repositories: []string{"beta", "gamma"}, Passing: 7, Failing: 2}},
		}
		for _, tt := range tests {
			t.Run(tt.subject, func(t *testing.T) {
				session := f.connect(t, readers.GuardianURL, guardianToken(tt.subject))

				result, err := session.CallTool(t.Context(), &sdk.CallToolParams{Name: "get_summary", Arguments: map[string]any{}})
				if err != nil {
					t.Fatalf("CallTool(get_summary) error = %v", err)
				}
				if got := structured[readers.Summary](t, result); !reflect.DeepEqual(got, tt.want) {
					t.Errorf("get_summary = %+v, want %+v", got, tt.want)
				}
			})
		}
	})

	t.Run("findings need a second grant", func(t *testing.T) {
		findings := &sdk.CallToolParams{Name: "list_findings", Arguments: map[string]any{"repository": "alpha"}}

		// Auditor A belongs to alpha and passes the scope gate, but holds
		// no scope that grants the findings permission.
		before := controls.ReadsBy(reader(readers.AuditorA))
		session := f.connect(t, readers.GuardianURL, guardianToken(readers.AuditorA))
		denied, err := session.CallTool(t.Context(), findings)
		if err != nil {
			t.Fatalf("CallTool(list_findings) error = %v", err)
		}
		if !denied.IsError || !strings.HasPrefix(text(t, denied), "permission denied") {
			t.Errorf("list_findings without the grant = (%v, %q), want a permission denied error",
				denied.IsError, text(t, denied))
		}
		if after := controls.ReadsBy(reader(readers.AuditorA)); after != before {
			t.Errorf("control reads by %s went from %d to %d on a denied call, want no change",
				readers.AuditorA, before, after)
		}
		events := f.audit.by(readers.AuditorA)
		last := events[len(events)-1]
		if last.Name != "list_findings" || last.Decision != mcpkit.DecisionDeny ||
			last.Reason != mcpkit.ReasonNoGrant || last.Outcome != mcpkit.OutcomeDenied {
			t.Errorf("audit event = %+v, want list_findings denied with %q", last, mcpkit.ReasonNoGrant)
		}

		// Auditor C holds both scopes and belongs to alpha only.
		granted := f.connect(t, readers.GuardianURL, guardianToken(auditorC, readers.GuardianScope, readers.FindingsScope))
		result, err := granted.CallTool(t.Context(), findings)
		if err != nil {
			t.Fatalf("CallTool(list_findings) error = %v", err)
		}
		want := readers.Findings{Repository: "alpha", Controls: []string{"branch-protection"}}
		if got := structured[readers.Findings](t, result); !reflect.DeepEqual(got, want) {
			t.Errorf("list_findings = %+v, want %+v", got, want)
		}
		hidden, err := granted.CallTool(t.Context(), &sdk.CallToolParams{
			Name: "list_findings", Arguments: map[string]any{"repository": "beta"},
		})
		if err != nil {
			t.Fatalf("CallTool(list_findings beta) error = %v", err)
		}
		if !hidden.IsError || text(t, hidden) != "not found" {
			t.Errorf("list_findings for a hidden repository = (%v, %q), want the error %q",
				hidden.IsError, text(t, hidden), "not found")
		}
	})
}

// TestCallersAlternateOnOneConnection sends requests from two callers down
// the same connection and checks that each response belongs to the caller
// who asked. Identity must come from each request, never from the
// connection.
func TestCallersAlternateOnOneConnection(t *testing.T) {
	t.Parallel()
	docs, controls := matrixStores()
	f := newFixture(t, docs, controls)

	type caller struct {
		token string
		own   [2]string
		other [2]string
		title string
	}
	a := caller{
		token: f.issuer.AccessToken(t, docsToken(readers.ReaderA)),
		own:   [2]string{"alpha", "runbook"}, other: [2]string{"beta", "design"}, title: "Alpha runbook",
	}
	b := caller{
		token: f.issuer.AccessToken(t, docsToken(readers.ReaderB)),
		own:   [2]string{"beta", "design"}, other: [2]string{"alpha", "runbook"}, title: "Beta design",
	}

	reused := 0
	trace := &httptrace.ClientTrace{GotConn: func(info httptrace.GotConnInfo) {
		if info.Reused {
			reused++
		}
	}}
	ctx := httptrace.WithClientTrace(t.Context(), trace)

	const rounds = 6
	for i := range rounds {
		who, otherTitle := a, b.title
		if i%2 == 1 {
			who, otherTitle = b, a.title
		}

		own := (&rawCall{
			url: readers.DocsURL, token: who.token, tool: "get_document",
			arguments: map[string]any{"repo": who.own[0], "id": who.own[1]},
		}).send(ctx, t, f.client)
		if own.status != http.StatusOK || !strings.Contains(string(own.body), who.title) {
			t.Errorf("round %d: own document = %d %s, want 200 with %q", i, own.status, own.body, who.title)
		}

		other := (&rawCall{
			url: readers.DocsURL, token: who.token, tool: "get_document",
			arguments: map[string]any{"repo": who.other[0], "id": who.other[1]},
		}).send(ctx, t, f.client)
		if strings.Contains(string(other.body), otherTitle) || !strings.Contains(string(other.body), "not found") {
			t.Errorf("round %d: the other caller's document = %s, want not found", i, other.body)
		}
	}

	// Twelve requests in sequence: all but the first ride a connection the
	// other caller has already used.
	if want := rounds*2 - 1; reused != want {
		t.Errorf("requests on a reused connection = %d, want %d", reused, want)
	}
}

// TestMatrixUnderConcurrency runs allowed, hidden, denied and refused calls
// at once. Run with -race. Every caller must get only its own data, and
// the storage counters must account for exactly the calls that were
// allowed to reach them.
func TestMatrixUnderConcurrency(t *testing.T) {
	t.Parallel()
	docs, controls := matrixStores()
	f := newFixture(t, docs, controls)

	const (
		workers = 4
		rounds  = 8
	)

	readerA := f.connect(t, readers.DocsURL, docsToken(readers.ReaderA))
	readerB := f.connect(t, readers.DocsURL, docsToken(readers.ReaderB))
	auditorA := f.connect(t, readers.GuardianURL, guardianToken(readers.AuditorA))
	wrongAudience := f.issuer.AccessToken(t, docsToken(intruder))
	noScope := docsToken(intruder)
	noScope.Scopes = []string{"profile:read"}
	missingScope := f.issuer.AccessToken(t, noScope)

	// Each job returns an error rather than failing the test, because it
	// runs on its own goroutine.
	documents := func(session *sdk.ClientSession, own, hidden [2]string, title string) func(context.Context) error {
		return func(ctx context.Context) error {
			result, err := session.CallTool(ctx, getDocument(own[0], own[1]))
			if err != nil {
				return err
			}
			raw, err := json.Marshal(result.StructuredContent)
			if err != nil {
				return err
			}
			if result.IsError || !strings.Contains(string(raw), title) {
				return errors.New("own document: got " + string(raw) + ", want " + title)
			}

			result, err = session.CallTool(ctx, getDocument(hidden[0], hidden[1]))
			if err != nil {
				return err
			}
			if !result.IsError || result.StructuredContent != nil {
				return errors.New("hidden document was served to " + title + "'s reader")
			}

			return nil
		}
	}
	refused := func(call *rawCall, want int) func(context.Context) error {
		return func(ctx context.Context) error {
			if got := call.send(ctx, t, f.client); got.status != want {
				return errors.New("refused call: got status " + http.StatusText(got.status) + ", want " + http.StatusText(want))
			}

			return nil
		}
	}
	jobs := []func(context.Context) error{
		documents(readerA, [2]string{"alpha", "runbook"}, [2]string{"beta", "design"}, "Alpha runbook"),
		documents(readerB, [2]string{"beta", "design"}, [2]string{"alpha", "runbook"}, "Beta design"),
		func(ctx context.Context) error {
			result, err := auditorA.CallTool(ctx, &sdk.CallToolParams{Name: "get_summary", Arguments: map[string]any{}})
			if err != nil {
				return err
			}
			raw, err := json.Marshal(result.StructuredContent)
			if err != nil {
				return err
			}
			if string(raw) != `{"failing":1,"passing":3,"repositories":["alpha"]}` {
				return errors.New("summary for auditor A: got " + string(raw))
			}
			// Policy denies this one: no scope grants the permission.
			result, err = auditorA.CallTool(ctx, &sdk.CallToolParams{
				Name: "list_findings", Arguments: map[string]any{"repository": "alpha"},
			})
			if err != nil {
				return err
			}
			if !result.IsError {
				return errors.New("findings were served without the grant")
			}

			return nil
		},
		refused(&rawCall{url: readers.GuardianURL, token: wrongAudience, tool: "get_summary", arguments: map[string]any{}},
			http.StatusUnauthorized),
		refused(&rawCall{
			url: readers.DocsURL, token: missingScope, tool: "get_document",
			arguments: map[string]any{"repo": "alpha", "id": "runbook"},
		}, http.StatusForbidden),
	}

	errs := make(chan error, len(jobs)*workers)
	for _, job := range jobs {
		for range workers {
			go func() {
				for range rounds {
					if err := job(t.Context()); err != nil {
						errs <- err

						return
					}
				}
				errs <- nil
			}()
		}
	}
	for range len(jobs) * workers {
		if err := <-errs; err != nil {
			t.Error(err)
		}
	}

	const perCaller = workers * rounds
	counts := []struct {
		name string
		got  int64
		want int64
	}{
		// One own and one hidden read per round.
		{name: "document reads by reader A", got: docs.ReadsBy(reader(readers.ReaderA)), want: 2 * perCaller},
		{name: "document reads by reader B", got: docs.ReadsBy(reader(readers.ReaderB)), want: 2 * perCaller},
		// The summary reaches the store; the denied findings call does not.
		{name: "control reads by auditor A", got: controls.ReadsBy(reader(readers.AuditorA)), want: perCaller},
		// Refused at the HTTP layer, at either resource.
		{name: "document reads by the intruder", got: docs.ReadsBy(reader(intruder)), want: 0},
		{name: "control reads by the intruder", got: controls.ReadsBy(reader(intruder)), want: 0},
		{name: "all document reads", got: docs.Reads(), want: 4 * perCaller},
		{name: "all control reads", got: controls.Reads(), want: perCaller},
	}
	for _, c := range counts {
		if c.got != c.want {
			t.Errorf("%s = %d, want %d", c.name, c.got, c.want)
		}
	}

	if events := f.audit.by(intruder); len(events) != 0 {
		t.Errorf("audit events for the intruder = %d, want 0: its calls were never dispatched", len(events))
	}
	denied := 0
	for _, event := range f.audit.by(readers.AuditorA) {
		if event.Outcome == mcpkit.OutcomeDenied {
			denied++
		}
	}
	if denied != perCaller {
		t.Errorf("denied audit events for auditor A = %d, want %d", denied, perCaller)
	}
	if got, want := len(f.audit.all()), 6*perCaller; got != want {
		t.Errorf("audit events = %d, want %d", got, want)
	}
}

// TestCancellationReachesTheStore cancels a call while the store is still
// working on it.
func TestCancellationReachesTheStore(t *testing.T) {
	t.Parallel()
	docs, controls := matrixStores()
	f := newFixture(t, docs, controls)
	session := f.connect(t, readers.DocsURL, docsToken(readers.ReaderA))

	resume := docs.Pause()
	defer resume()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	done := make(chan error, 1)
	go func() {
		_, err := session.CallTool(ctx, getDocument("alpha", "runbook"))
		done <- err
	}()

	waitFor(t, "the call to reach the store", func() bool { return docs.ReadsBy(reader(readers.ReaderA)) == 1 })
	cancel()

	if err := <-done; err == nil {
		t.Error("CallTool() error = nil after cancellation, want an error")
	}
	// The store returns only when its context ends, so an audit event
	// proves the cancellation reached it.
	waitFor(t, "the audit event", func() bool { return len(f.audit.by(readers.ReaderA)) == 1 })
	if event := f.audit.by(readers.ReaderA)[0]; event.Outcome != mcpkit.OutcomeCanceled {
		t.Errorf("audit outcome = %q, want %q", event.Outcome, mcpkit.OutcomeCanceled)
	}

	// The resource still serves the next call.
	resume()
	result, err := session.CallTool(t.Context(), getDocument("alpha", "runbook"))
	if err != nil {
		t.Fatalf("CallTool() after a canceled call error = %v", err)
	}
	if got := structured[readers.Document](t, result); got.Title != "Alpha runbook" {
		t.Errorf("document after a canceled call = %+v, want Alpha runbook", got)
	}
}

// waitFor polls until done reports true.
func waitFor(t *testing.T, what string, done func() bool) {
	t.Helper()

	deadline := time.Now().Add(10 * time.Second)
	for !done() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(2 * time.Millisecond)
	}
}
