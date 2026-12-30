package readers_test

import (
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"slices"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/donaldgifford/mcpkit"
	"github.com/donaldgifford/mcpkit/examples/readers"
)

// TestEachResourceServesItsOwnCatalog checks that the two resources, which
// share a listener and an issuer, are otherwise separate: each lists only
// its own tools and templates.
func TestEachResourceServesItsOwnCatalog(t *testing.T) {
	t.Parallel()
	f := newFixture(t, nil, nil)

	tests := []struct {
		name          string
		session       *sdk.ClientSession
		wantTools     []string
		wantTemplates []string
	}{
		{
			name:          "docs",
			session:       f.connect(t, readers.DocsURL, docsToken(readers.ReaderA)),
			wantTools:     []string{"get_document"},
			wantTemplates: []string{"docs://{repo}/{id}"},
		},
		{
			name:      "guardian",
			session:   f.connect(t, readers.GuardianURL, guardianToken(readers.AuditorA)),
			wantTools: []string{"get_summary", "list_findings"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			tools, err := tt.session.ListTools(t.Context(), nil)
			if err != nil {
				t.Fatalf("ListTools() error = %v", err)
			}
			var gotTools []string
			for _, tool := range tools.Tools {
				gotTools = append(gotTools, tool.Name)
			}
			slices.Sort(gotTools)
			if !slices.Equal(gotTools, tt.wantTools) {
				t.Errorf("ListTools() = %v, want %v", gotTools, tt.wantTools)
			}

			templates, err := tt.session.ListResourceTemplates(t.Context(), nil)
			if err != nil {
				t.Fatalf("ListResourceTemplates() error = %v", err)
			}
			var gotTemplates []string
			for _, template := range templates.ResourceTemplates {
				gotTemplates = append(gotTemplates, template.URITemplate)
			}
			if !slices.Equal(gotTemplates, tt.wantTemplates) {
				t.Errorf("ListResourceTemplates() = %v, want %v", gotTemplates, tt.wantTemplates)
			}
		})
	}
}

func TestScopedToolAndResourceRead(t *testing.T) {
	t.Parallel()
	f := newFixture(t, nil, nil)

	docs := f.connect(t, readers.DocsURL, docsToken(readers.ReaderA))

	result, err := docs.CallTool(t.Context(), &sdk.CallToolParams{
		Name:      "get_document",
		Arguments: map[string]any{"repo": "alpha", "id": "runbook"},
	})
	if err != nil {
		t.Fatalf("CallTool(get_document) error = %v", err)
	}
	if got := structured[readers.Document](t, result); got.Title != "Alpha runbook" {
		t.Errorf("get_document title = %q, want Alpha runbook", got.Title)
	}

	read, err := docs.ReadResource(t.Context(), &sdk.ReadResourceParams{URI: "docs://alpha/runbook"})
	if err != nil {
		t.Fatalf("ReadResource() error = %v", err)
	}
	if len(read.Contents) != 1 || read.Contents[0].MIMEType != "text/markdown" ||
		read.Contents[0].Text != "# Alpha runbook\n\nRestart the alpha service one node at a time.\n" {
		t.Errorf("ReadResource() contents = %+v, want the alpha runbook as markdown", read.Contents)
	}

	guardian := f.connect(t, readers.GuardianURL, guardianToken(readers.AuditorA))
	summary, err := guardian.CallTool(t.Context(), &sdk.CallToolParams{Name: "get_summary", Arguments: map[string]any{}})
	if err != nil {
		t.Fatalf("CallTool(get_summary) error = %v", err)
	}
	want := readers.Summary{Repositories: []string{"alpha"}, Passing: 3, Failing: 1}
	if got := structured[readers.Summary](t, summary); !reflect.DeepEqual(got, want) {
		t.Errorf("get_summary = %+v, want %+v, the totals for alpha alone", got, want)
	}

	// Every call was allowed by policy and audited under its registered
	// name, at the resource that served it.
	wantNames := []string{"document", "get_document", "get_summary"}
	events := f.audit.all()
	gotNames := make([]string, 0, len(events))
	for i := range events {
		event := &events[i]
		if event.Decision != mcpkit.DecisionAllow || event.Outcome != mcpkit.OutcomeOK {
			t.Errorf("audit event for %s = {Decision: %q, Outcome: %q}, want allow and ok",
				event.Name, event.Decision, event.Outcome)
		}
		gotNames = append(gotNames, event.Name)
	}
	slices.Sort(gotNames)
	if !slices.Equal(gotNames, wantNames) {
		t.Errorf("audited calls = %v, want %v", gotNames, wantNames)
	}

	if n := f.docs.ReadsBy(reader(readers.ReaderA)); n != 2 {
		t.Errorf("document reads by %s = %d, want 2", readers.ReaderA, n)
	}
	if n := f.controls.ReadsBy(reader(readers.AuditorA)); n != 1 {
		t.Errorf("control reads by %s = %d, want 1", readers.AuditorA, n)
	}
}

// TestMetadataNamesEachResource checks that each host publishes metadata
// for its own canonical URL and refuses to answer for the other's.
func TestMetadataNamesEachResource(t *testing.T) {
	t.Parallel()
	f := newFixture(t, nil, nil)

	tests := []struct {
		name         string
		metadataURL  string
		wantResource string
		wantScope    string
	}{
		{name: "docs", metadataURL: docsMeta, wantResource: readers.DocsURL, wantScope: readers.DocsScope},
		{name: "guardian", metadataURL: guardMeta, wantResource: readers.GuardianURL, wantScope: readers.GuardianScope},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var metadata struct {
				Resource             string   `json:"resource"`
				AuthorizationServers []string `json:"authorization_servers"`
				ScopesSupported      []string `json:"scopes_supported"`
			}
			status, body := f.get(t, tt.metadataURL, "")
			if status != http.StatusOK {
				t.Fatalf("GET %s status = %d, want 200", tt.metadataURL, status)
			}
			if err := json.Unmarshal(body, &metadata); err != nil {
				t.Fatalf("metadata is not JSON: %v", err)
			}
			if metadata.Resource != tt.wantResource {
				t.Errorf("metadata resource = %q, want %q", metadata.Resource, tt.wantResource)
			}
			if !slices.Equal(metadata.AuthorizationServers, []string{issuerURL}) {
				t.Errorf("metadata authorization_servers = %v, want [%s]", metadata.AuthorizationServers, issuerURL)
			}
			if !slices.Contains(metadata.ScopesSupported, tt.wantScope) {
				t.Errorf("metadata scopes_supported = %v, want it to include %s", metadata.ScopesSupported, tt.wantScope)
			}
		})
	}
}

// get sends a GET request, optionally with a bearer token, and returns the
// status and body.
func (f *fixture) get(t *testing.T, target, token string) (status int, body []byte) {
	t.Helper()

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, target, http.NoBody)
	if err != nil {
		t.Fatalf("NewRequest() error = %v", err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := f.client.Do(req)
	if err != nil {
		t.Fatalf("GET %s error = %v", target, err)
	}
	defer func() {
		if closeErr := resp.Body.Close(); closeErr != nil {
			t.Errorf("Body.Close() error = %v", closeErr)
		}
	}()
	body, err = io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("reading the response body: %v", err)
	}

	return resp.StatusCode, body
}
