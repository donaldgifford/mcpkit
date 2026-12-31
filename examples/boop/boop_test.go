package boop_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/donaldgifford/mcpkit/examples/boop"
	"github.com/donaldgifford/mcpkit/mcptest"
)

const (
	issuerURL    = "https://id.example.test/realms/lab"
	resourceHost = "boop.example.test"

	toolFindings = "list_findings"
	toolSecurity = "get_repository_security"

	keyRepo     = "repo"
	keyLimit    = "limit"
	keySeverity = "severity"
	keyCursor   = "cursor"
	keyID       = "id"
	jsonNull    = "null"
)

var epoch = time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)

// world is the host on a private network with a disposable issuer.
type world struct {
	store  *boop.Store
	issuer *mcptest.Issuer
	client *http.Client
}

func newWorld(t *testing.T) *world {
	t.Helper()

	network := mcptest.NewNetwork(t)
	clock := mcptest.NewClock(epoch)
	w := &world{
		store:  boop.SyntheticStore(issuerURL),
		issuer: mcptest.NewIssuer(t, network, issuerURL, clock),
		client: network.Client(),
	}

	mux := http.NewServeMux()
	err := boop.Mount(mux, &boop.Options{IssuerURL: issuerURL, HTTPClient: network.Client(), Now: clock.Now}, w.store)
	if err != nil {
		t.Fatalf("Mount() error = %v", err)
	}
	if err := network.Start(t.Context(), mux, resourceHost); err != nil {
		t.Fatalf("Network.Start() error = %v", err)
	}

	return w
}

// reads is how many calls reached the store.
func (w *world) reads() int {
	return w.store.Calls(boop.OpFindings) + w.store.Calls(boop.OpSecurity)
}

// connect opens an official client session as subject. With no scopes
// named, the caller holds both.
func (w *world) connect(t *testing.T, subject string, scopes ...string) *sdk.ClientSession {
	t.Helper()

	if len(scopes) == 0 {
		scopes = []string{boop.ScopeFindings, boop.ScopeRepositories}
	}
	token := w.issuer.AccessToken(t, &mcptest.TokenSpec{
		Subject:  subject,
		ClientID: "agent-app",
		Audience: []string{boop.ResourceURL},
		Scopes:   scopes,
	})
	client := sdk.NewClient(&sdk.Implementation{Name: "boop-test", Version: "v0.0.0"}, nil)
	session, err := client.Connect(t.Context(), &sdk.StreamableClientTransport{
		Endpoint:             boop.ResourceURL,
		HTTPClient:           mcptest.WithBearer(w.client, token),
		DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		t.Fatalf("Connect() as %s error = %v", subject, err)
	}
	t.Cleanup(func() {
		// Closing after the server has stopped returns an error that says
		// nothing about the test.
		_ = session.Close()
	})

	return session
}

// call calls a tool and returns the JSON of its result, or the reason it
// was refused. A refusal is a protocol error or an error result,
// depending on which layer refused.
func call(t *testing.T, session *sdk.ClientSession, tool string, arguments map[string]any) (result, refusal string) {
	t.Helper()

	got, err := session.CallTool(t.Context(), &sdk.CallToolParams{Name: tool, Arguments: arguments})
	if err != nil {
		return "", err.Error()
	}
	if len(got.Content) == 0 {
		t.Fatal("the tool result has no content")
	}
	block, ok := got.Content[0].(*sdk.TextContent)
	if !ok {
		t.Fatalf("content type = %T, want *sdk.TextContent", got.Content[0])
	}
	if got.IsError {
		return "", block.Text
	}

	return block.Text, ""
}

// The parts of the contract's models the tests read. They are declared
// here, not taken from either generated package, so that the tests read
// the wire and not a generator's idea of it.
type finding struct {
	ID       int64  `json:"id"`
	RepoID   *int64 `json:"repo_id"`
	Severity string `json:"severity"`
	FixedBy  *struct {
		Branch   string          `json:"branch"`
		PrNumber json.RawMessage `json:"pr_number"`
	} `json:"fixed_by"`
}

type page struct {
	Items      []finding       `json:"items"`
	NextCursor json.RawMessage `json:"next_cursor"`
}

type security struct {
	RepoID     int64           `json:"repo_id"`
	ComputedAt json.RawMessage `json:"computed_at"`
	Buckets    []struct {
		Bucket string `json:"bucket"`
		Counts struct {
			Critical int64 `json:"critical"`
			High     int64 `json:"high"`
			Total    int64 `json:"total"`
		} `json:"counts"`
		Top []finding `json:"top"`
	} `json:"buckets"`
}

func decode[T any](t *testing.T, raw string) T {
	t.Helper()

	var out T
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatalf("result %s does not decode: %v", raw, err)
	}

	return out
}

// ids joins the ids of findings, in the order they came.
func ids(findings []finding) string {
	out := make([]string, 0, len(findings))
	for i := range findings {
		out = append(out, strconv.FormatInt(findings[i].ID, 10))
	}

	return strings.Join(out, ",")
}

var largeFinding = strconv.FormatInt(boop.LargeID+2, 10)

// TestTheClientReceivesTheStoresFindings checks that what the official
// client is given is what the store answered for that caller, in the
// store's order, and that the store was read once, for that caller.
func TestTheClientReceivesTheStoresFindings(t *testing.T) {
	t.Parallel()

	tests := []struct {
		subject string
		want    string
	}{
		{subject: boop.Alice, want: "1,2,3,4," + largeFinding + ",5"},
		{subject: boop.Bob, want: "7"},
		// Carol was granted nothing. She gets a list of nothing.
		{subject: boop.Carol},
	}
	for _, tt := range tests {
		t.Run(tt.subject, func(t *testing.T) {
			t.Parallel()

			w := newWorld(t)
			raw, refusal := call(t, w.connect(t, tt.subject), toolFindings, nil)
			if refusal != "" {
				t.Fatalf("CallTool(%s) was refused: %s", toolFindings, refusal)
			}
			got := decode[page](t, raw)

			if ids(got.Items) != tt.want {
				t.Errorf("findings = %s, want %s", ids(got.Items), tt.want)
			}
			// A list with nothing in it is an empty list, and the last
			// page says so with a null the contract requires.
			if got.Items == nil || string(got.NextCursor) != jsonNull {
				t.Errorf("result = %s, want a list and a null next_cursor", raw)
			}
			// Nobody here is an operator, so the finding tied to no
			// repository is shown to nobody.
			if strings.Contains(raw, "imported licence finding") {
				t.Errorf("result %s has the finding tied to no repository", raw)
			}

			if got, want := w.store.Calls(boop.OpFindings), 1; got != want {
				t.Errorf("findings reads = %d, want %d", got, want)
			}
			if got, want := w.store.Callers(), []boop.Caller{{Issuer: issuerURL, Subject: tt.subject}}; !slices.Equal(got, want) {
				t.Errorf("the store was read for %v, want %v", got, want)
			}
		})
	}
}

// TestFiltersReachTheStoreTyped checks the input side of the adapter:
// each argument arrives as the filter of the host's own model, with its
// type, and an explicit false or a 64-bit id is not lost on the way.
func TestFiltersReachTheStoreTyped(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		arguments map[string]any
		wantQuery string
		want      string
	}{
		{name: "no filters", wantQuery: `{}`, want: "1,2,3,4," + largeFinding + ",5"},
		{name: "a severity", arguments: map[string]any{keySeverity: boop.SeverityHigh}, wantQuery: `{"severity":"high"}`, want: "2,3"},
		{
			name:      "an explicit false",
			arguments: map[string]any{"kev": false, "kind": "vulnerability", "state": boop.StateOpen},
			wantQuery: `{"kind":"vulnerability","state":"open","kev":false}`, want: "2,3",
		},
		{
			name:      "a repository id a float64 cannot hold",
			arguments: map[string]any{keyRepo: boop.LargeID},
			wantQuery: `{"repo":` + strconv.FormatInt(boop.LargeID, 10) + `}`, want: largeFinding,
		},
		{
			name:      "an owner in another case and a bucket",
			arguments: map[string]any{"owner": "ACME", "bucket": boop.BucketNoFix},
			wantQuery: `{"owner":"ACME","bucket":"no-fix"}`, want: "3",
		},
		{name: "a source", arguments: map[string]any{"source": "grype"}, wantQuery: `{"source":"grype"}`, want: "1"},
		{
			name:      "a package without a version",
			arguments: map[string]any{"purl": "pkg:npm/left-pad"},
			wantQuery: `{"purl":"pkg:npm/left-pad"}`,
			want:      "1",
		},
		{
			name:      "an advisory another owner also has",
			arguments: map[string]any{"advisory": boop.AdvisoryShared},
			wantQuery: `{"advisory":"CVE-2026-0001"}`, want: "1",
		},
		{name: "only findings tied to no repository", arguments: map[string]any{"unattached": true}, wantQuery: `{"unattached":true}`},
		{
			name:      "a fix state and the largest page",
			arguments: map[string]any{"fix_state": "fixed", keyLimit: 200},
			wantQuery: `{"fix_state":"fixed","limit":200}`, want: "1,2,5",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			w := newWorld(t)
			raw, refusal := call(t, w.connect(t, boop.Alice), toolFindings, tt.arguments)
			if refusal != "" {
				t.Fatalf("CallTool(%s, %v) was refused: %s", toolFindings, tt.arguments, refusal)
			}
			if got := ids(decode[page](t, raw).Items); got != tt.want {
				t.Errorf("findings = %s, want %s", got, tt.want)
			}

			queries := w.store.Queries()
			if len(queries) != 1 {
				t.Fatalf("the store was queried %d times, want once", len(queries))
			}
			query, err := json.Marshal(&queries[0])
			if err != nil {
				t.Fatalf("Marshal() error = %v", err)
			}
			if string(query) != tt.wantQuery {
				t.Errorf("the store was asked %s, want %s", query, tt.wantQuery)
			}
		})
	}
}

// TestPagesFollowTheCursor walks the list two at a time, then shows a
// refusal that is the host's own: a cursor used with other filters.
func TestPagesFollowTheCursor(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	alice := w.connect(t, boop.Alice)

	arguments := map[string]any{keyLimit: 2}
	var seen []string
	var first string
	for range 4 {
		raw, refusal := call(t, alice, toolFindings, arguments)
		if refusal != "" {
			t.Fatalf("CallTool(%s, %v) was refused: %s", toolFindings, arguments, refusal)
		}
		got := decode[page](t, raw)
		seen = append(seen, ids(got.Items))
		if string(got.NextCursor) == jsonNull {
			break
		}
		cursor := decode[string](t, string(got.NextCursor))
		if first == "" {
			first = cursor
		}
		arguments = map[string]any{keyLimit: 2, keyCursor: cursor}
	}
	if got, want := strings.Join(seen, " | "), "1,2 | 3,4 | "+largeFinding+",5"; got != want {
		t.Errorf("pages = %s, want %s", got, want)
	}

	// The store refuses a cursor that came from other filters, and the
	// adapter passes that on as an invalid input, not as a failure.
	_, refusal := call(t, alice, toolFindings, map[string]any{keyCursor: first, keySeverity: boop.SeverityHigh})
	if want := "cursor must be the next_cursor of a page with the same filters"; !strings.Contains(refusal, want) {
		t.Errorf("a cursor with other filters = %q, want a refusal containing %q", refusal, want)
	}
	if got, want := w.store.Calls(boop.OpFindings), 4; got != want {
		t.Errorf("findings reads = %d, want %d", got, want)
	}
}

// TestRepositorySecurity checks the second tool: the nested models, the
// counts the store computed, and what is left out.
func TestRepositorySecurity(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	alice := w.connect(t, boop.Alice)

	raw, refusal := call(t, alice, toolSecurity, map[string]any{keyID: boop.WebID})
	if refusal != "" {
		t.Fatalf("CallTool(%s, %d) was refused: %s", toolSecurity, boop.WebID, refusal)
	}
	got := decode[security](t, raw)

	want := []struct {
		bucket                string
		critical, high, total int64
		top                   string
	}{
		{bucket: boop.BucketOpenPR, critical: 1, total: 1, top: "1"},
		{bucket: boop.BucketWaitingUpdate, high: 1, total: 1, top: "2"},
		{bucket: boop.BucketNotProposed},
		{bucket: boop.BucketNoFix, high: 1, total: 1, top: "3"},
	}
	if len(got.Buckets) != len(want) {
		t.Fatalf("buckets = %s, want the four in order", raw)
	}
	for i, w := range want {
		b := got.Buckets[i]
		if b.Bucket != w.bucket || b.Counts.Critical != w.critical || b.Counts.High != w.high || b.Counts.Total != w.total || ids(b.Top) != w.top {
			t.Errorf("bucket %d = %+v, want %+v", i, b, w)
		}
		if b.Top == nil {
			t.Errorf("bucket %s has a null list of findings, want an empty one", b.Bucket)
		}
	}
	if got.RepoID != boop.WebID || decode[time.Time](t, string(got.ComputedAt)).IsZero() || !strings.Contains(raw, `"db_version"`) {
		t.Errorf("result = %s, want the web repository with when and against what it was computed", raw)
	}

	// The fix of the first is a branch with a pull request, the fix of
	// the second a branch without one: no number, not a zero.
	withPR, withoutPR := got.Buckets[0].Top[0].FixedBy, got.Buckets[1].Top[0].FixedBy
	if withPR == nil || string(withPR.PrNumber) != "12" {
		t.Errorf("fixed_by of finding 1 = %+v, want pull request 12", withPR)
	}
	if withoutPR == nil || withoutPR.Branch != "renovate/yaml-2.x" || withoutPR.PrNumber != nil {
		t.Errorf("fixed_by of finding 2 = %+v, want a branch and no pr_number", withoutPR)
	}

	// A repository whose findings were never put in buckets: four empty
	// buckets, no time, and an id a float64 cannot hold, exact.
	raw, refusal = call(t, alice, toolSecurity, map[string]any{keyID: boop.LargeID})
	if refusal != "" {
		t.Fatalf("CallTool(%s, %d) was refused: %s", toolSecurity, boop.LargeID, refusal)
	}
	never := decode[security](t, raw)
	if never.RepoID != boop.LargeID || len(never.Buckets) != 4 || strings.Count(raw, `"top":[]`) != 4 {
		t.Errorf("result = %s, want four empty buckets for the large id", raw)
	}
	if strings.Contains(raw, "computed_at") || strings.Contains(raw, "db_version") {
		t.Errorf("result = %s, want computed_at and db_version left out", raw)
	}
	if got, want := w.store.Lookups(), []int64{boop.WebID, boop.LargeID}; !slices.Equal(got, want) {
		t.Errorf("the store was asked for %v, want %v", got, want)
	}
}

// TestVisibilityIsTheAdapters checks that what a caller may not see is
// answered exactly like what does not exist, by every way of naming it.
func TestVisibilityIsTheAdapters(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	alice := w.connect(t, boop.Alice)

	_, missing := call(t, alice, toolSecurity, map[string]any{keyID: 999})
	if missing == "" {
		t.Fatal("a repository that does not exist was served")
	}
	hidden := map[string]string{}
	_, hidden["a hidden repository"] = call(t, alice, toolSecurity, map[string]any{keyID: boop.ShopID})
	_, hidden["a hidden repository as a filter"] = call(t, alice, toolFindings, map[string]any{keyRepo: boop.ShopID})
	_, hidden["a hidden owner as a filter"] = call(t, alice, toolFindings, map[string]any{"owner": "globex"})
	_, hidden["an owner that does not exist"] = call(t, alice, toolFindings, map[string]any{"owner": "initech"})
	for name, refusal := range hidden {
		// The refusals differ only in the reference a log is searched by.
		if a, b := withoutReference(refusal), withoutReference(missing); a != b {
			t.Errorf("%s is answered %q and a missing repository %q, want the same", name, a, b)
		}
		if strings.Contains(refusal, "globex") || strings.Contains(refusal, "shop") {
			t.Errorf("the refusal %q names what was hidden", refusal)
		}
	}

	raw, refusal := call(t, w.connect(t, boop.Bob), toolSecurity, map[string]any{keyID: boop.ShopID})
	if refusal != "" || decode[security](t, raw).RepoID != boop.ShopID {
		t.Errorf("Bob's own repository = %s, refusal %q, want its buckets", raw, refusal)
	}
}

// withoutReference drops the trailing "(reference <id>)" of a refusal.
func withoutReference(refusal string) string {
	if i := strings.LastIndex(refusal, "(reference "); i >= 0 {
		return strings.TrimSpace(refusal[:i])
	}

	return refusal
}

// TestRefusedCallsNeverReachTheStore covers the two layers in front of
// the adapter: the permission check and the input check.
func TestRefusedCallsNeverReachTheStore(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		scopes    []string
		tool      string
		arguments map[string]any
		want      string
	}{
		{
			name:      "a caller without the permission",
			scopes:    []string{boop.ScopeFindings},
			tool:      toolSecurity,
			arguments: map[string]any{keyID: boop.WebID},
		},
		{name: "a page size of zero", tool: toolFindings, arguments: map[string]any{keyLimit: 0}, want: "limit must be at least 1"},
		{name: "a page size above the contract's", tool: toolFindings, arguments: map[string]any{keyLimit: 201}, want: "limit must be at most 200"},
		{name: "a repository filter below one", tool: toolFindings, arguments: map[string]any{keyRepo: 0}, want: "repo must be at least 1"},
		{
			name: "an owner longer than the contract allows", tool: toolFindings,
			arguments: map[string]any{"owner": strings.Repeat("a", 101)}, want: "owner must be at most 100 characters long",
		},
		{name: "a flag that is not a boolean", tool: toolFindings, arguments: map[string]any{"kev": "yes"}},
		{name: "a filter the operation does not take", tool: toolFindings, arguments: map[string]any{"org": "globex"}},
		{name: "no id", tool: toolSecurity, arguments: map[string]any{}},
		{name: "an id below the contract's minimum", tool: toolSecurity, arguments: map[string]any{keyID: 0}, want: "id must be at least 1"},
		// The contract's two mutations were not selected.
		{name: "a mutation by a tool name", tool: "recheck_repository", arguments: map[string]any{keyID: boop.WebID}},
		{name: "a mutation by its operation id", tool: "rescanRepository", arguments: map[string]any{keyID: boop.WebID}},
		{name: "an unselected read", tool: "getFinding", arguments: map[string]any{keyID: 1}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			w := newWorld(t)
			_, refusal := call(t, w.connect(t, boop.Alice, tt.scopes...), tt.tool, tt.arguments)
			if refusal == "" {
				t.Fatalf("CallTool(%s, %v) was accepted, want a refusal", tt.tool, tt.arguments)
			}
			if !strings.Contains(refusal, tt.want) {
				t.Errorf("refusal = %q, want it to contain %q", refusal, tt.want)
			}
			if got := w.reads(); got != 0 {
				t.Errorf("store reads = %d, want 0: a refused call must not reach the store", got)
			}
		})
	}
}

// TestOnlySelectedOperationsAreTools checks discovery: of the contract's
// forty operations, a client is shown the two the binding file names.
func TestOnlySelectedOperationsAreTools(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	listed, err := w.connect(t, boop.Alice).ListTools(t.Context(), nil)
	if err != nil {
		t.Fatalf("ListTools() error = %v", err)
	}

	got := make(map[string]string, len(listed.Tools))
	for _, tool := range listed.Tools {
		got[tool.Name] = tool.Description
		if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint {
			t.Errorf("tool %s is not marked read-only", tool.Name)
		}
	}
	want := map[string]string{
		toolFindings: "List security findings in visible repositories, most severe first.",
		toolSecurity: "Show one visible repository's open findings by fix bucket.",
	}
	if len(got) != len(want) {
		t.Errorf("listed tools = %v, want exactly %v", got, want)
	}
	for name, description := range want {
		if got[name] != description {
			t.Errorf("tool %s is described as %q, want %q", name, got[name], description)
		}
	}
	if w.reads() != 0 {
		t.Error("listing the tools read the store")
	}
}

// TestAMissingAdapterFailsAtStartup checks that a host with no adapter
// does not come up with tools that answer nothing.
func TestAMissingAdapterFailsAtStartup(t *testing.T) {
	t.Parallel()

	network := mcptest.NewNetwork(t)
	clock := mcptest.NewClock(epoch)
	mcptest.NewIssuer(t, network, issuerURL, clock)

	mux := http.NewServeMux()
	err := boop.Mount(mux, &boop.Options{IssuerURL: issuerURL, HTTPClient: network.Client(), Now: clock.Now}, nil)
	if err == nil {
		t.Fatal("Mount() with no store = nil, want an error")
	}
	if want := "boopmcp: a service is required"; !strings.Contains(err.Error(), want) {
		t.Errorf("Mount() error = %q, want it to contain %q", err, want)
	}

	// Nothing was mounted: the resource is not there to call.
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, httptest.NewRequestWithContext(t.Context(), http.MethodPost, boop.ResourceURL, strings.NewReader("{}")))
	if recorder.Code != http.StatusNotFound {
		t.Errorf("the resource answers %d after a failed Mount(), want %d", recorder.Code, http.StatusNotFound)
	}
}
