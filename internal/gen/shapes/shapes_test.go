package shapes_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/donaldgifford/mcpkit"
	"github.com/donaldgifford/mcpkit/identity"
	"github.com/donaldgifford/mcpkit/internal/gen/shapes/shapesmcp"
	"github.com/donaldgifford/mcpkit/mcptest"
	"github.com/donaldgifford/mcpkit/oauth/resource"
)

const (
	issuerURL    = "https://id.shapes.test"
	resourceHost = "shapes.test"
	resourceURL  = "https://" + resourceHost + "/mcp"
	scope        = "widgets:read"
	caller       = "alice"

	toolList = "list_widgets"
	toolGet  = "get_widget"
)

var epoch = time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)

// recorder is the service adapter under test. It keeps every input it is
// given and who it was given for, and answers from next when a test set
// one.
type recorder struct {
	mu      sync.Mutex
	lists   []shapesmcp.ListWidgetsInput
	gets    []shapesmcp.GetWidgetInput
	callers []string
	next    *shapesmcp.Widget
}

func (r *recorder) record(ctx context.Context) {
	principal, ok := identity.FromContext(ctx)
	if !ok {
		r.callers = append(r.callers, "nobody")

		return
	}
	r.callers = append(r.callers, principal.Subject)
}

// ListWidgets takes its input by value because the generated Service
// interface says so.
//
//nolint:gocritic // hugeParam: the signature is the generated interface's
func (r *recorder) ListWidgets(ctx context.Context, input shapesmcp.ListWidgetsInput) (shapesmcp.ListWidgetsOutput, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.record(ctx)
	r.lists = append(r.lists, input)

	// The result names the call it answers, so that a result that came
	// from anywhere else is noticed.
	return shapesmcp.WidgetList{
		Items: []shapesmcp.Widget{{ID: int64(len(r.lists)), Name: "from " + input.Org, CreatedAt: epoch}},
		Total: int64(len(r.lists)),
	}, nil
}

func (r *recorder) GetWidget(ctx context.Context, input shapesmcp.GetWidgetInput) (shapesmcp.GetWidgetOutput, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.record(ctx)
	r.gets = append(r.gets, input)
	if r.next != nil {
		return *r.next, nil
	}

	return shapesmcp.Widget{ID: input.ID, Name: fmt.Sprintf("widget %d", input.ID), CreatedAt: epoch}, nil
}

func (r *recorder) calls() int {
	r.mu.Lock()
	defer r.mu.Unlock()

	return len(r.lists) + len(r.gets)
}

// serve mounts the generated tools behind real token verification and
// returns an official client session for the caller.
func serve(t *testing.T, service shapesmcp.Service) *sdk.ClientSession {
	t.Helper()

	network := mcptest.NewNetwork(t)
	clock := mcptest.NewClock(epoch)
	issuer := mcptest.NewIssuer(t, network, issuerURL, clock)

	authorizer := mcpkit.NewScopeAuthorizer(mcpkit.ScopeGrants{issuerURL: {scope: shapesmcp.Permissions()}})
	registry, err := mcpkit.NewRegistry(&mcpkit.RegistryOptions{
		Name:        "shapes",
		Version:     "v0.0.0",
		Permissions: authorizer.Permissions(),
		Authorizer:  authorizer,
		Now:         clock.Now,
	})
	if err != nil {
		t.Fatalf("NewRegistry() error = %v", err)
	}
	if err := shapesmcp.Register(registry, service); err != nil {
		t.Fatalf("Register() error = %v", err)
	}

	protection, err := resource.New(&resource.Config{
		Resource:     resourceURL,
		ResourceName: "Shapes",
		Issuers: []resource.Issuer{{
			URL:        issuerURL,
			Algorithms: []string{"ES256"},
			Profile:    resource.ProfileRFC9068,
		}},
		RequiredScopes: []string{scope},
		Now:            clock.Now,
		HTTPClient:     network.Client(),
	})
	if err != nil {
		t.Fatalf("resource.New() error = %v", err)
	}
	endpoints, err := mcpkit.NewHTTP(registry, &mcpkit.HTTPConfig{Protector: protection, AllowedHosts: []string{resourceHost}})
	if err != nil {
		t.Fatalf("NewHTTP() error = %v", err)
	}

	mux := http.NewServeMux()
	mux.Handle(resourceHost+"/mcp", endpoints.MCP)
	for path, handler := range endpoints.Metadata {
		mux.Handle(resourceHost+path, handler)
	}
	if err := network.Start(t.Context(), mux, resourceHost); err != nil {
		t.Fatalf("Network.Start() error = %v", err)
	}

	token := issuer.AccessToken(t, &mcptest.TokenSpec{
		Subject:  caller,
		ClientID: "agent-app",
		Audience: []string{resourceURL},
		Scopes:   []string{scope},
	})
	client := sdk.NewClient(&sdk.Implementation{Name: "shapes-test", Version: "v0.0.0"}, nil)
	session, err := client.Connect(t.Context(), &sdk.StreamableClientTransport{
		Endpoint:             resourceURL,
		HTTPClient:           mcptest.WithBearer(network.Client(), token),
		DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	t.Cleanup(func() {
		// Closing after the server has stopped returns an error that says
		// nothing about the test.
		_ = session.Close()
	})

	return session
}

// call calls a tool and returns its result, or the reason it was refused.
// A refusal arrives either as a protocol error or as an error result,
// depending on which layer refused, and a test here does not care which.
func call(t *testing.T, session *sdk.ClientSession, tool string, arguments map[string]any) (result *sdk.CallToolResult, refusal string) {
	t.Helper()

	result, err := session.CallTool(t.Context(), &sdk.CallToolParams{Name: tool, Arguments: arguments})
	if err != nil {
		return nil, err.Error()
	}
	if result.IsError {
		return nil, text(t, result)
	}

	return result, ""
}

// text returns the text block of a result, which is the output's JSON.
func text(t *testing.T, result *sdk.CallToolResult) string {
	t.Helper()

	if len(result.Content) == 0 {
		t.Fatal("the result has no content")
	}
	block, ok := result.Content[0].(*sdk.TextContent)
	if !ok {
		t.Fatalf("content type = %T, want *sdk.TextContent", result.Content[0])
	}

	return block.Text
}

func ptr[T any](v T) *T { return &v }

func TestCatalogIsTheSelectedOperations(t *testing.T) {
	t.Parallel()

	session := serve(t, &recorder{})
	listed, err := session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatalf("ListTools() error = %v", err)
	}

	names := make([]string, 0, len(listed.Tools))
	for _, tool := range listed.Tools {
		names = append(names, tool.Name)
	}
	slices.Sort(names)
	if want := []string{toolGet, toolList}; !slices.Equal(names, want) {
		t.Errorf("listed tools = %v, want %v: the contract's mutations must stay out", names, want)
	}

	for _, tool := range listed.Tools {
		if tool.Name != toolList {
			continue
		}
		raw, err := json.Marshal(tool.InputSchema)
		if err != nil {
			t.Fatalf("encoding the input schema: %v", err)
		}
		var schema struct {
			Required   []string `json:"required"`
			Properties map[string]struct {
				Description string `json:"description"`
			} `json:"properties"`
		}
		if err := json.Unmarshal(raw, &schema); err != nil {
			t.Fatalf("decoding the input schema %s: %v", raw, err)
		}
		if want := []string{"org"}; !slices.Equal(schema.Required, want) {
			t.Errorf("required inputs of %s = %v, want %v", toolList, schema.Required, want)
		}
		// The schema cannot carry a bound, so the description must.
		if got, want := schema.Properties["limit"].Description, "The page size. At least 1. At most 200. Default: 50."; got != want {
			t.Errorf("description of limit = %q, want %q", got, want)
		}
	}
}

// TestInputsReachTheAdapterTyped is the input half of the generator's
// test matrix: what a client sends is what the adapter is given, with an
// absent value, a false and a zero all told apart.
func TestInputsReachTheAdapterTyped(t *testing.T) {
	t.Parallel()

	const beyondFloat64 = int64(1)<<53 + 1

	tests := []struct {
		name      string
		arguments map[string]any
		want      shapesmcp.ListWidgetsInput
	}{
		{
			name:      "only the required input",
			arguments: map[string]any{"org": "acme"},
			want:      shapesmcp.ListWidgetsInput{Org: "acme"},
		},
		{
			name:      "an optional false and explicit zeros are not absent",
			arguments: map[string]any{"org": "acme", "archived": false, "min_size": 0, "after_id": 0, "ratio": 0},
			want: shapesmcp.ListWidgetsInput{
				Org: "acme", Archived: ptr(false), MinSize: ptr(int32(0)), AfterID: ptr(int64(0)), Ratio: ptr(0.0),
			},
		},
		{
			name:      "an explicit null is an absent value",
			arguments: map[string]any{"org": "acme", "archived": nil, "limit": nil},
			want:      shapesmcp.ListWidgetsInput{Org: "acme"},
		},
		{
			name:      "arrays and enums",
			arguments: map[string]any{"org": "acme", "tag": []string{"red", "round"}, "state": []string{"active", "retired"}, "sort": "name_desc"},
			want: shapesmcp.ListWidgetsInput{
				Org:   "acme",
				Tag:   []string{"red", "round"},
				State: []shapesmcp.WidgetState{shapesmcp.WidgetStateActive, shapesmcp.WidgetStateRetired},
				Sort:  ptr(shapesmcp.ListWidgetsInputSortNameDesc),
			},
		},
		{
			name:      "an empty array is not an absent one",
			arguments: map[string]any{"org": "acme", "tag": []string{}},
			want:      shapesmcp.ListWidgetsInput{Org: "acme", Tag: []string{}},
		},
		{
			name:      "a 64-bit id a float cannot hold",
			arguments: map[string]any{"org": "acme", "after_id": beyondFloat64},
			want:      shapesmcp.ListWidgetsInput{Org: "acme", AfterID: ptr(beyondFloat64)},
		},
		{
			name:      "the bounds themselves are allowed",
			arguments: map[string]any{"org": "a", "limit": 200, "min_size": 1000, "ratio": 1},
			want:      shapesmcp.ListWidgetsInput{Org: "a", Limit: ptr(int32(200)), MinSize: ptr(int32(1000)), Ratio: ptr(1.0)},
		},
		{
			name:      "a time",
			arguments: map[string]any{"org": "acme", "since": "2026-01-02T03:04:05Z"},
			want:      shapesmcp.ListWidgetsInput{Org: "acme", Since: ptr(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			adapter := &recorder{}
			result, refusal := call(t, serve(t, adapter), toolList, tt.arguments)
			if refusal != "" {
				t.Fatalf("CallTool(%v) was refused: %s", tt.arguments, refusal)
			}

			if len(adapter.lists) != 1 || len(adapter.gets) != 0 {
				t.Fatalf("adapter calls = %d list, %d get, want exactly one list", len(adapter.lists), len(adapter.gets))
			}
			if got := adapter.lists[0]; !reflect.DeepEqual(got, tt.want) {
				t.Errorf("adapter input = %+v, want %+v", got, tt.want)
			}
			if want := []string{caller}; !slices.Equal(adapter.callers, want) {
				t.Errorf("adapter was called for %v, want %v", adapter.callers, want)
			}
			if got, want := text(t, result), `"name":"from `+tt.want.Org+`"`; !strings.Contains(got, want) {
				t.Errorf("result = %s, want it to contain the adapter's answer %s", got, want)
			}
		})
	}
}

// TestRejectedInputsNeverReachTheAdapter covers a missing required input
// and every constraint the generated code enforces.
func TestRejectedInputsNeverReachTheAdapter(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		tool      string
		arguments map[string]any
		// want is in the refusal. It is empty where the SDK words the
		// refusal and only the fact of it matters.
		want string
	}{
		{name: "a missing required input", tool: toolList, arguments: map[string]any{}},
		{name: "a missing required input beside others", tool: toolList, arguments: map[string]any{"limit": 5}},
		{name: "an input of the wrong type", tool: toolList, arguments: map[string]any{"org": 5}},
		{name: "a fractional integer", tool: toolList, arguments: map[string]any{"org": "acme", "limit": 1.5}},
		{name: "an input the contract does not have", tool: toolList, arguments: map[string]any{"org": "acme", "owner": "bob"}},
		{name: "a time that is not one", tool: toolList, arguments: map[string]any{"org": "acme", "since": "yesterday"}},
		{name: "below a minimum", tool: toolList, arguments: map[string]any{"org": "acme", "limit": 0}, want: "limit must be at least 1"},
		{name: "above a maximum", tool: toolList, arguments: map[string]any{"org": "acme", "limit": 201}, want: "limit must be at most 200"},
		{name: "a negative size", tool: toolList, arguments: map[string]any{"org": "acme", "min_size": -1}, want: "min_size must be at least 0"},
		{name: "a ratio above one", tool: toolList, arguments: map[string]any{"org": "acme", "ratio": 1.5}, want: "ratio must be at most 1"},
		{name: "a pattern", tool: toolList, arguments: map[string]any{"org": "Not_An_Org"}, want: "org must match the pattern"},
		{name: "too long", tool: toolList, arguments: map[string]any{"org": strings.Repeat("a", 41)}, want: "org must be at most 40 characters long"},
		{
			name: "too many items", tool: toolList,
			arguments: map[string]any{"org": "acme", "tag": []string{"a", "b", "c", "d"}}, want: "tag must have at most 3 items",
		},
		{
			name: "an empty item", tool: toolList,
			arguments: map[string]any{"org": "acme", "tag": []string{"a", ""}}, want: "every tag must be at least 1 character long",
		},
		{
			name: "an enum value in a list", tool: toolList,
			arguments: map[string]any{"org": "acme", "state": []string{"active", "gone"}}, want: "every state must be one of active, retired",
		},
		{
			name:      "an enum value",
			tool:      toolList,
			arguments: map[string]any{"org": "acme", "sort": "newest"},
			want:      "sort must be one of name_asc, name_desc",
		},
		{name: "an id of zero", tool: toolGet, arguments: map[string]any{"id": 0}, want: "id must be at least 1"},
		{name: "a tool for a mutation", tool: "create_widget", arguments: map[string]any{"org": "acme"}},
		{name: "a mutation by its operation id", tool: "deleteWidget", arguments: map[string]any{"id": 1}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			adapter := &recorder{}
			_, refusal := call(t, serve(t, adapter), tt.tool, tt.arguments)
			if refusal == "" {
				t.Fatalf("CallTool(%s, %v) was accepted, want a refusal", tt.tool, tt.arguments)
			}
			if !strings.Contains(refusal, tt.want) {
				t.Errorf("refusal = %q, want it to contain %q", refusal, tt.want)
			}
			if got := adapter.calls(); got != 0 {
				t.Errorf("adapter calls = %d, want 0: a refused input must not reach the service", got)
			}
		})
	}
}

// TestOutputsKeepAbsentNullAndZeroApart is the output half of the matrix:
// what the adapter returns reaches the client as the contract describes
// it.
func TestOutputsKeepAbsentNullAndZeroApart(t *testing.T) {
	t.Parallel()

	const largest = int64(1<<63 - 1)

	adapter := &recorder{next: &shapesmcp.Widget{
		ID:         largest,
		Name:       "gauge",
		State:      shapesmcp.WidgetStateRetired,
		Age:        "7d+",
		CreatedAt:  epoch,
		Dimensions: shapesmcp.WidgetDimensions{Width: 3},
		// Required and nullable: sent as null.
		Weight: nil,
		// Optional: left out.
		RetiredAt: nil,
		Owner:     nil,
		Tags:      nil,
		// Optional and empty on purpose: sent as [].
		Parts: []shapesmcp.Part{},
		// A choice between objects and an untyped value pass through.
		Detail: map[string]any{"kind": "tube", "bore": 2.5},
		Extra:  []any{"any", "value"},
	}}
	result, refusal := call(t, serve(t, adapter), toolGet, map[string]any{"id": largest})
	if refusal != "" {
		t.Fatalf("CallTool() was refused: %s", refusal)
	}
	if want := []shapesmcp.GetWidgetInput{{ID: largest}}; !reflect.DeepEqual(adapter.gets, want) {
		t.Errorf("adapter inputs = %+v, want %+v", adapter.gets, want)
	}

	raw := text(t, result)
	// The largest int64 does not survive a float64, so look at the text.
	if want := `"id":9223372036854775807`; !strings.Contains(raw, want) {
		t.Errorf("result = %s, want it to contain %s", raw, want)
	}

	var got map[string]any
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatalf("the result text %s is not JSON: %v", raw, err)
	}
	for _, absent := range []string{"retired_at", "owner", "tags", "note", "labels"} {
		if _, present := got[absent]; present {
			t.Errorf("%s is present in %s, want it left out", absent, raw)
		}
	}
	for key, want := range map[string]any{
		"weight": nil,
		"size":   0.0,
		"parts":  []any{},
		"state":  "retired",
		"age":    "7d+",
		"detail": map[string]any{"kind": "tube", "bore": 2.5},
		"extra":  []any{"any", "value"},
	} {
		value, present := got[key]
		if !present {
			t.Errorf("%s is missing from %s", key, raw)

			continue
		}
		if !reflect.DeepEqual(value, want) {
			t.Errorf("%s = %#v, want %#v", key, value, want)
		}
	}

	// The structured content a client reads carries the same object.
	structured, err := json.Marshal(result.StructuredContent)
	if err != nil {
		t.Fatalf("encoding the structured content: %v", err)
	}
	var again map[string]any
	if err := json.Unmarshal(structured, &again); err != nil {
		t.Fatalf("the structured content %s is not a JSON object: %v", structured, err)
	}
	if again["name"] != "gauge" || again["weight"] != nil {
		t.Errorf("structured content = %s, want the adapter's widget", structured)
	}
}
