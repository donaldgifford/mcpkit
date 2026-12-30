package guardian_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/donaldgifford/mcpkit/examples/guardian"
	"github.com/donaldgifford/mcpkit/mcptest"
)

const (
	issuerURL    = "https://id.example.test/realms/lab"
	resourceHost = "guardian.example.test"

	toolSummary  = "get_compliance_summary"
	toolControls = "list_repository_controls"
)

var epoch = time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)

// world is the host on a private network with a disposable issuer.
type world struct {
	fleet  *guardian.Fleet
	issuer *mcptest.Issuer
	client *http.Client
}

func newWorld(t *testing.T) *world {
	t.Helper()

	network := mcptest.NewNetwork(t)
	clock := mcptest.NewClock(epoch)
	w := &world{
		fleet:  guardian.SyntheticFleet(issuerURL),
		issuer: mcptest.NewIssuer(t, network, issuerURL, clock),
		client: network.Client(),
	}

	mux := http.NewServeMux()
	err := guardian.Mount(mux, &guardian.Options{IssuerURL: issuerURL, HTTPClient: network.Client(), Now: clock.Now}, w.fleet)
	if err != nil {
		t.Fatalf("Mount() error = %v", err)
	}
	if err := network.Start(t.Context(), mux, resourceHost); err != nil {
		t.Fatalf("Network.Start() error = %v", err)
	}

	return w
}

// connect opens an official client session as subject. With no scopes
// named, the caller holds both.
func (w *world) connect(t *testing.T, subject string, scopes ...string) *sdk.ClientSession {
	t.Helper()

	if len(scopes) == 0 {
		scopes = []string{guardian.ScopeCompliance, guardian.ScopeRepositories}
	}
	token := w.issuer.AccessToken(t, &mcptest.TokenSpec{
		Subject:  subject,
		ClientID: "agent-app",
		Audience: []string{guardian.ResourceURL},
		Scopes:   scopes,
	})
	client := sdk.NewClient(&sdk.Implementation{Name: "guardian-test", Version: "v0.0.0"}, nil)
	session, err := client.Connect(t.Context(), &sdk.StreamableClientTransport{
		Endpoint:             guardian.ResourceURL,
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

	// The structured content must be the same object as the text.
	structured, err := json.Marshal(got.StructuredContent)
	if err != nil {
		t.Fatalf("encoding the structured content: %v", err)
	}
	var fromText, fromStructured any
	if err := json.Unmarshal([]byte(block.Text), &fromText); err != nil {
		t.Fatalf("the result text %s is not JSON: %v", block.Text, err)
	}
	if err := json.Unmarshal(structured, &fromStructured); err != nil {
		t.Fatalf("the structured content %s is not JSON: %v", structured, err)
	}
	if a, b := mustJSON(t, fromText), mustJSON(t, fromStructured); a != b {
		t.Errorf("structured content = %s, want the same object as the text %s", b, a)
	}

	return block.Text, ""
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()

	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}

	return string(raw)
}

// summary is the part of the contract's Summary the tests read. It is
// declared here, not taken from the generated package, so that the test
// reads the wire and not the generator's idea of it.
type summary struct {
	Tracked    *int64 `json:"tracked"`
	Parked     *int64 `json:"parked"`
	Compliance struct {
		Compliant    *int64          `json:"compliant"`
		NonCompliant *int64          `json:"non_compliant"`
		Percent      json.RawMessage `json:"percent"`
		Coverage     json.RawMessage `json:"coverage"`
	} `json:"compliance"`
	ControlsFailing *int64 `json:"controls_failing"`
	ParkedByReason  []struct {
		Reason string `json:"reason"`
		Count  int64  `json:"count"`
	} `json:"parked_by_reason"`
	FindingAge      json.RawMessage `json:"finding_age"`
	LastEvaluatedAt *time.Time      `json:"last_evaluated_at"`
	PolicyVersion   *string         `json:"policy_version"`
}

func value(p *int64) int64 {
	if p == nil {
		return -1
	}

	return *p
}

// TestTheClientReceivesTheAdaptersData is the phase's first criterion:
// what the official client is given is what the adapter computed for that
// caller, and the adapter ran once, for that caller.
func TestTheClientReceivesTheAdaptersData(t *testing.T) {
	t.Parallel()

	tests := []struct {
		subject                                  string
		tracked, parked, compliant, nonCompliant int64
		controlsFailing                          int64
		percent, coverage                        string
		parkedBy                                 string
		evaluated                                bool
	}{
		{subject: guardian.Alice, tracked: 2, compliant: 2, nonCompliant: 1, controlsFailing: 1, percent: "66.6", coverage: "100", evaluated: true},
		{
			subject: guardian.Bob, tracked: 1, parked: 1, nonCompliant: 1, controlsFailing: 1,
			percent: "0", coverage: "100", parkedBy: "archived", evaluated: true,
		},
		// Carol was granted nothing. She gets a summary of nothing, with
		// null where the contract says null, not a zero.
		{subject: guardian.Carol, percent: "null", coverage: "null"},
	}
	for _, tt := range tests {
		t.Run(tt.subject, func(t *testing.T) {
			t.Parallel()

			w := newWorld(t)
			raw, refusal := call(t, w.connect(t, tt.subject), toolSummary, nil)
			if refusal != "" {
				t.Fatalf("CallTool(%s) was refused: %s", toolSummary, refusal)
			}
			var got summary
			if err := json.Unmarshal([]byte(raw), &got); err != nil {
				t.Fatalf("result %s does not decode: %v", raw, err)
			}

			for name, pair := range map[string][2]int64{
				"tracked":          {value(got.Tracked), tt.tracked},
				"parked":           {value(got.Parked), tt.parked},
				"compliant":        {value(got.Compliance.Compliant), tt.compliant},
				"non_compliant":    {value(got.Compliance.NonCompliant), tt.nonCompliant},
				"controls_failing": {value(got.ControlsFailing), tt.controlsFailing},
			} {
				if pair[0] != pair[1] {
					t.Errorf("%s = %d, want %d (in %s)", name, pair[0], pair[1], raw)
				}
			}
			if string(got.Compliance.Percent) != tt.percent || string(got.Compliance.Coverage) != tt.coverage {
				t.Errorf("percent, coverage = %s, %s, want %s, %s", got.Compliance.Percent, got.Compliance.Coverage, tt.percent, tt.coverage)
			}

			parkedBy := make([]string, 0, len(got.ParkedByReason))
			for _, p := range got.ParkedByReason {
				parkedBy = append(parkedBy, p.Reason)
			}
			if strings.Join(parkedBy, ",") != tt.parkedBy {
				t.Errorf("parked_by_reason = %v, want %q", parkedBy, tt.parkedBy)
			}
			// A required list with nothing in it is an empty list, and an
			// optional value with nothing to say is left out.
			if string(got.FindingAge) != "[]" {
				t.Errorf("finding_age = %s, want []", got.FindingAge)
			}
			if (got.LastEvaluatedAt != nil) != tt.evaluated || strings.Contains(raw, "last_evaluated_at") != tt.evaluated {
				t.Errorf("last_evaluated_at present = %t, want %t (in %s)", got.LastEvaluatedAt != nil, tt.evaluated, raw)
			}
			if strings.Contains(raw, "policy_version") {
				t.Errorf("policy_version is in %s, want it left out", raw)
			}

			if got, want := w.fleet.Calls(guardian.OpSummary), 1; got != want {
				t.Errorf("summary reads = %d, want %d", got, want)
			}
			if got, want := w.fleet.Callers(), []guardian.Caller{{Issuer: issuerURL, Subject: tt.subject}}; !slices.Equal(got, want) {
				t.Errorf("the fleet was read for %v, want %v", got, want)
			}
		})
	}
}

// control is the part of a RepositoryControl the tests read.
type control struct {
	ControlID string `json:"control_id"`
	Bucket    string `json:"bucket"`
	Rules     []struct {
		RuleID   string         `json:"rule_id"`
		Status   string         `json:"status"`
		Evidence map[string]any `json:"evidence"`
	} `json:"rules"`
	Remediation *struct {
		RepositoryID int64  `json:"repository_id"`
		Repository   string `json:"repository"`
		Proposal     []struct {
			Key    string          `json:"key"`
			Before json.RawMessage `json:"before"`
			After  json.RawMessage `json:"after"`
		} `json:"proposal"`
		Steps json.RawMessage `json:"steps"`
	} `json:"remediation"`
}

func controls(t *testing.T, raw string) []control {
	t.Helper()

	var got struct {
		Items []control `json:"items"`
	}
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatalf("result %s does not decode: %v", raw, err)
	}

	return got.Items
}

func TestRepositoryControls(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	alice := w.connect(t, guardian.Alice)

	raw, refusal := call(t, alice, toolControls, map[string]any{"id": guardian.HandbookID})
	if refusal != "" {
		t.Fatalf("CallTool(%s) was refused: %s", toolControls, refusal)
	}
	items := controls(t, raw)
	if len(items) != 2 || items[0].ControlID != "branch-protection" || items[1].ControlID != "codeowners" {
		t.Fatalf("controls = %s, want branch-protection then codeowners", raw)
	}
	if items[0].Bucket != guardian.BucketCompliant || items[0].Remediation != nil || strings.Count(raw, `"remediation"`) != 1 {
		t.Errorf("branch-protection = %+v, want it compliant with no remediation key at all", items[0])
	}

	// The evidence is a choice between two objects in the contract. The
	// adapter's map arrives whole.
	failing := items[1]
	if len(failing.Rules) != 1 || failing.Rules[0].Status != "fail" {
		t.Fatalf("codeowners rules = %+v, want one failing rule", failing.Rules)
	}
	evidence := failing.Rules[0].Evidence
	if evidence["evidence_kind"] != "file.exists" || evidence["path"] != "CODEOWNERS" || evidence["found"] != false {
		t.Errorf("evidence = %v, want the adapter's file.exists evidence", evidence)
	}

	// before and after are any JSON value in the contract.
	if failing.Remediation == nil || len(failing.Remediation.Proposal) != 1 {
		t.Fatalf("remediation = %+v, want one proposed change", failing.Remediation)
	}
	change := failing.Remediation.Proposal[0]
	if change.Key != "file:CODEOWNERS" || string(change.After) != `"* @acme/docs"` || change.Before != nil {
		t.Errorf("proposed change = %s before %s after %s, want the adapter's, with no before", change.Key, change.Before, change.After)
	}
	if failing.Remediation.RepositoryID != guardian.HandbookID || failing.Remediation.Repository != "handbook" ||
		string(failing.Remediation.Steps) != "[]" {
		t.Errorf("remediation = %+v, want it for the handbook with an empty list of steps", failing.Remediation)
	}

	// An id that a float64 cannot hold reaches the adapter exactly.
	raw, refusal = call(t, alice, toolControls, map[string]any{"id": guardian.LargeID})
	if refusal != "" {
		t.Fatalf("CallTool(%s, %d) was refused: %s", toolControls, guardian.LargeID, refusal)
	}
	if items := controls(t, raw); len(items) != 1 || items[0].Rules[0].Evidence["branch"] != "trunk" {
		t.Errorf("controls of the large id = %s, want the api repository's one control", raw)
	}
	if got, want := w.fleet.Lookups(), []int64{guardian.HandbookID, guardian.LargeID}; !slices.Equal(got, want) {
		t.Errorf("the fleet was asked for %v, want %v", got, want)
	}
}

// TestVisibilityIsTheAdapters checks that a repository a caller may not
// see is answered exactly like one that does not exist.
func TestVisibilityIsTheAdapters(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	bob := w.connect(t, guardian.Bob)

	_, hidden := call(t, bob, toolControls, map[string]any{"id": guardian.HandbookID})
	_, missing := call(t, bob, toolControls, map[string]any{"id": 999})
	if hidden == "" || missing == "" {
		t.Fatalf("refusals = %q and %q, want both calls refused", hidden, missing)
	}
	// The refusals differ only in the reference a log is searched by.
	if a, b := withoutReference(hidden), withoutReference(missing); a != b {
		t.Errorf("a hidden repository is answered %q and a missing one %q, want the same", a, b)
	}
	if strings.Contains(hidden, "handbook") || strings.Contains(hidden, "acme") {
		t.Errorf("the refusal %q names what was hidden", hidden)
	}

	if raw, refusal := call(t, bob, toolControls, map[string]any{"id": guardian.ShopID}); refusal != "" || len(controls(t, raw)) != 1 {
		t.Errorf("Bob's own repository = %s, refusal %q, want its one control", raw, refusal)
	}
}

// withoutReference drops the trailing "(reference <id>)" of a refusal.
func withoutReference(refusal string) string {
	if i := strings.LastIndex(refusal, "(reference "); i >= 0 {
		return strings.TrimSpace(refusal[:i])
	}

	return refusal
}

// TestRefusedCallsNeverReachTheFleet covers the two layers in front of
// the adapter: the permission check and the input check.
func TestRefusedCallsNeverReachTheFleet(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		scopes    []string
		tool      string
		arguments map[string]any
		want      string
	}{
		{
			name:   "a caller without the permission",
			scopes: []string{guardian.ScopeCompliance},
			tool:   toolControls, arguments: map[string]any{"id": guardian.HandbookID},
		},
		{name: "an id below the contract's minimum", tool: toolControls, arguments: map[string]any{"id": 0}, want: "id must be at least 1"},
		{name: "a negative id", tool: toolControls, arguments: map[string]any{"id": -5}, want: "id must be at least 1"},
		{name: "no id", tool: toolControls, arguments: map[string]any{}},
		{name: "an id that is not a number", tool: toolControls, arguments: map[string]any{"id": "handbook"}},
		{name: "an input the summary does not take", tool: toolSummary, arguments: map[string]any{"org": "globex"}},
		// The contract's one mutation was not selected.
		{name: "the mutation by a tool name", tool: "evaluate_repository", arguments: map[string]any{"id": guardian.HandbookID}},
		{name: "the mutation by its operation id", tool: "evaluateRepository", arguments: map[string]any{"id": guardian.HandbookID}},
		{name: "an unselected read", tool: "listResults", arguments: map[string]any{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			w := newWorld(t)
			_, refusal := call(t, w.connect(t, guardian.Alice, tt.scopes...), tt.tool, tt.arguments)
			if refusal == "" {
				t.Fatalf("CallTool(%s, %v) was accepted, want a refusal", tt.tool, tt.arguments)
			}
			if !strings.Contains(refusal, tt.want) {
				t.Errorf("refusal = %q, want it to contain %q", refusal, tt.want)
			}
			if got := w.fleet.Calls(guardian.OpSummary) + w.fleet.Calls(guardian.OpControls); got != 0 {
				t.Errorf("fleet reads = %d, want 0: a refused call must not reach the store", got)
			}
		})
	}
}

// TestOnlySelectedOperationsAreTools checks discovery: of the contract's
// nineteen operations, a client is shown the two the binding file names.
func TestOnlySelectedOperationsAreTools(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	listed, err := w.connect(t, guardian.Alice).ListTools(t.Context(), nil)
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
		toolSummary:  "Summarize compliance across visible repositories.",
		toolControls: "List controls for one visible repository.",
	}
	if len(got) != len(want) {
		t.Errorf("listed tools = %v, want exactly %v", got, want)
	}
	for name, description := range want {
		if got[name] != description {
			t.Errorf("tool %s is described as %q, want %q", name, got[name], description)
		}
	}
	if w.fleet.Calls(guardian.OpSummary)+w.fleet.Calls(guardian.OpControls) != 0 {
		t.Error("listing the tools read the fleet")
	}
}

// TestAMissingAdapterFailsAtStartup is the phase's second criterion: a
// host that has no adapter does not come up with tools that answer
// nothing.
func TestAMissingAdapterFailsAtStartup(t *testing.T) {
	t.Parallel()

	network := mcptest.NewNetwork(t)
	clock := mcptest.NewClock(epoch)
	mcptest.NewIssuer(t, network, issuerURL, clock)

	mux := http.NewServeMux()
	err := guardian.Mount(mux, &guardian.Options{IssuerURL: issuerURL, HTTPClient: network.Client(), Now: clock.Now}, nil)
	if err == nil {
		t.Fatal("Mount() with no fleet = nil, want an error")
	}
	if want := "guardianmcp: a service is required"; !strings.Contains(err.Error(), want) {
		t.Errorf("Mount() error = %q, want it to contain %q", err, want)
	}

	// Nothing was mounted: the resource is not there to call.
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, httptest.NewRequestWithContext(t.Context(), http.MethodPost, guardian.ResourceURL, strings.NewReader("{}")))
	if recorder.Code != http.StatusNotFound {
		t.Errorf("the resource answers %d after a failed Mount(), want %d", recorder.Code, http.StatusNotFound)
	}
}
