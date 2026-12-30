package mcpkit_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/donaldgifford/mcpkit"
	"github.com/donaldgifford/mcpkit/identity"
)

type reportOutput struct {
	Rows int `json:"rows"`
}

// splitCatalog is a registry whose operations differ by caller kind:
// get_note is for everyone, export_notes for services only and the note
// template for users only.
type splitCatalog struct {
	*harness

	exports atomic.Int64
	reads   atomic.Int64
}

func newSplitCatalog(t *testing.T, catalogTTL time.Duration) *splitCatalog {
	t.Helper()

	robot := alice()
	robot.Subject = "nightly-export"
	robot.Kind = identity.KindService

	opts := &harnessOptions{
		catalogTTL: catalogTTL,
		protector:  byCaller(map[string]*identity.Principal{"service": robot}),
	}
	registry, audit := newRegistry(t, opts)
	s := &splitCatalog{}

	countingTool(t, registry, nil)
	err := mcpkit.AddTool(registry, &mcpkit.Tool{
		Name:        "export_notes",
		Description: "Export every note.",
		Permission:  permissionRead,
		Effect:      mcpkit.EffectRead,
		Kinds:       []identity.Kind{identity.KindService},
	}, func(context.Context, struct{}) (reportOutput, error) {
		s.exports.Add(1)

		return reportOutput{Rows: 3}, nil
	})
	if err != nil {
		t.Fatalf("AddTool(export_notes) error = %v", err)
	}
	template := validTemplate()
	template.Kinds = []identity.Kind{identity.KindUser}
	err = registry.AddResourceTemplate(template, func(context.Context, string) ([]mcpkit.ResourceContent, error) {
		s.reads.Add(1)

		return []mcpkit.ResourceContent{{MIMEType: "text/plain", Text: "hello"}}, nil
	})
	if err != nil {
		t.Fatalf("AddResourceTemplate() error = %v", err)
	}
	s.harness = serve(t, registry, audit, opts)

	return s
}

func toolNames(t *testing.T, session *sdk.ClientSession) (names []string, listing *sdk.ListToolsResult) {
	t.Helper()

	listing, err := session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatalf("ListTools() error = %v", err)
	}
	for _, tool := range listing.Tools {
		names = append(names, tool.Name)
	}
	slices.Sort(names)

	return names, listing
}

func TestEachKindSeesItsOwnCatalog(t *testing.T) {
	t.Parallel()
	s := newSplitCatalog(t, 0)

	tests := []struct {
		label         string
		wantTools     []string
		wantTemplates int
	}{
		{label: "", wantTools: []string{"get_note"}, wantTemplates: 1},
		{label: "service", wantTools: []string{"export_notes", "get_note"}, wantTemplates: 0},
	}
	for _, tt := range tests {
		session := s.connectAs(t, tt.label)

		if got, _ := toolNames(t, session); !slices.Equal(got, tt.wantTools) {
			t.Errorf("caller %q: ListTools() = %v, want %v", tt.label, got, tt.wantTools)
		}
		templates, err := session.ListResourceTemplates(t.Context(), nil)
		if err != nil {
			t.Fatalf("caller %q: ListResourceTemplates() error = %v", tt.label, err)
		}
		if got := len(templates.ResourceTemplates); got != tt.wantTemplates {
			t.Errorf("caller %q: resource templates = %d, want %d", tt.label, got, tt.wantTemplates)
		}
	}
}

// TestOperationOutsideTheCatalogLooksUnregistered checks that a caller
// cannot tell an operation reserved for another kind from one that was
// never registered, and that its handler does not run.
func TestOperationOutsideTheCatalogLooksUnregistered(t *testing.T) {
	t.Parallel()
	s := newSplitCatalog(t, 0)
	user := s.connectAs(t, "")
	service := s.connectAs(t, "service")

	_, reserved := user.CallTool(t.Context(), &sdk.CallToolParams{Name: "export_notes", Arguments: map[string]any{}})
	_, unregistered := user.CallTool(t.Context(), &sdk.CallToolParams{Name: "export_nothing", Arguments: map[string]any{}})
	var gotReserved, gotUnregistered *jsonrpc.Error
	if !errors.As(reserved, &gotReserved) || !errors.As(unregistered, &gotUnregistered) {
		t.Fatalf("errors = %v and %v, want two protocol errors", reserved, unregistered)
	}
	if gotReserved.Code != gotUnregistered.Code ||
		strings.ReplaceAll(gotReserved.Message, "export_notes", "") != strings.ReplaceAll(gotUnregistered.Message, "export_nothing", "") {
		t.Errorf("reserved tool error = {%d %q}, unregistered = {%d %q}; want them equal apart from the name",
			gotReserved.Code, gotReserved.Message, gotUnregistered.Code, gotUnregistered.Message)
	}
	if got := s.exports.Load(); got != 0 {
		t.Errorf("export_notes handler calls by a user = %d, want 0", got)
	}

	// The audit trail does tell them apart: an attempt on a real
	// operation is recorded under its name as a denial.
	events := s.audit.all()
	if len(events) != 2 {
		t.Fatalf("audit events = %d, want 2", len(events))
	}
	if got := events[0]; got.Name != "export_notes" || got.Decision != mcpkit.DecisionDeny ||
		got.Reason != mcpkit.ReasonNotInCatalog || got.Outcome != mcpkit.OutcomeDenied || got.Actor.Subject != "alice" {
		t.Errorf("audit event for the reserved tool = %+v, want export_notes denied as %q for alice", got, mcpkit.ReasonNotInCatalog)
	}
	if got := events[1]; got.Name != mcpkit.UnknownName || got.Decision != mcpkit.DecisionNone {
		t.Errorf("audit event for the unregistered tool = %+v, want %q with no decision", got, mcpkit.UnknownName)
	}

	// The service the tool is for can call it.
	result, err := service.CallTool(t.Context(), &sdk.CallToolParams{Name: "export_notes", Arguments: map[string]any{}})
	if err != nil || result.IsError {
		t.Fatalf("service CallTool(export_notes) = %+v, %v; want a result", result, err)
	}
	if got := s.exports.Load(); got != 1 {
		t.Errorf("export_notes handler calls = %d, want 1", got)
	}

	// The template is for users, so a service's read finds nothing.
	if _, err := service.ReadResource(t.Context(), &sdk.ReadResourceParams{URI: "notes://n1"}); err == nil {
		t.Error("service ReadResource() error = nil, want not found")
	}
	if got := s.reads.Load(); got != 0 {
		t.Errorf("template handler calls by a service = %d, want 0", got)
	}
	if _, err := user.ReadResource(t.Context(), &sdk.ReadResourceParams{URI: "notes://n1"}); err != nil {
		t.Errorf("user ReadResource() error = %v, want the note", err)
	}
}

// TestCacheHints checks the freshness hints. Only a listing every caller
// shares may be reused or cached by anyone.
func TestCacheHints(t *testing.T) {
	t.Parallel()

	t.Run("fixed catalog", func(t *testing.T) {
		t.Parallel()
		opts := &harnessOptions{catalogTTL: time.Hour}
		registry, audit := newRegistry(t, opts)
		countingTool(t, registry, nil)
		if err := registry.AddResourceTemplate(validTemplate(), readResource); err != nil {
			t.Fatalf("AddResourceTemplate() error = %v", err)
		}
		session := serve(t, registry, audit, opts).connect(t)

		_, listing := toolNames(t, session)
		if listing.TTLMs != int(time.Hour.Milliseconds()) || listing.CacheScope != "public" {
			t.Errorf("tool listing hint = {%d ms, %q}, want one hour and public", listing.TTLMs, listing.CacheScope)
		}
		templates, err := session.ListResourceTemplates(t.Context(), nil)
		if err != nil {
			t.Fatalf("ListResourceTemplates() error = %v", err)
		}
		if templates.TTLMs != int(time.Hour.Milliseconds()) || templates.CacheScope != "public" {
			t.Errorf("template listing hint = {%d ms, %q}, want one hour and public", templates.TTLMs, templates.CacheScope)
		}

		// What a resource holds depends on who reads it, whatever the
		// catalog looks like.
		read, err := session.ReadResource(t.Context(), &sdk.ReadResourceParams{URI: "notes://n1"})
		if err != nil {
			t.Fatalf("ReadResource() error = %v", err)
		}
		if read.TTLMs != 0 || read.CacheScope != "private" {
			t.Errorf("resource hint = {%d ms, %q}, want immediately stale and private", read.TTLMs, read.CacheScope)
		}
	})

	t.Run("caller-dependent catalog", func(t *testing.T) {
		t.Parallel()
		// The configured hour must be ignored.
		s := newSplitCatalog(t, time.Hour)

		for _, label := range []string{"", "service"} {
			_, listing := toolNames(t, s.connectAs(t, label))
			if listing.TTLMs != 0 || listing.CacheScope != "private" {
				t.Errorf("caller %q: tool listing hint = {%d ms, %q}, want immediately stale and private",
					label, listing.TTLMs, listing.CacheScope)
			}
		}
	})
}

func TestCatalogRegistrationRules(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		kinds []identity.Kind
	}{
		{name: "undefined kind", kinds: []identity.Kind{"robot"}},
		{name: "empty kind", kinds: []identity.Kind{""}},
		{name: "kind listed twice", kinds: []identity.Kind{identity.KindUser, identity.KindUser}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			registry, _ := newRegistry(t, &harnessOptions{})

			tool := validTool()
			tool.Kinds = tt.kinds
			if err := mcpkit.AddTool(registry, tool, readNote); err == nil {
				t.Error("AddTool() error = nil, want an error")
			}
			template := validTemplate()
			template.Kinds = tt.kinds
			if err := registry.AddResourceTemplate(template, readResource); err == nil {
				t.Error("AddResourceTemplate() error = nil, want an error")
			}
		})
	}

	_, err := mcpkit.NewRegistry(&mcpkit.RegistryOptions{
		Name:       "x",
		Authorizer: mcpkit.NewScopeAuthorizer(nil),
		CatalogTTL: -time.Second,
	})
	if err == nil {
		t.Error("NewRegistry(negative CatalogTTL) error = nil, want an error")
	}
}
