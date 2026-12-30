package mcpkit_test

import (
	"context"
	"errors"
	"testing"

	"github.com/donaldgifford/mcpkit"
	"github.com/donaldgifford/mcpkit/identity"
)

type noteInput struct {
	ID string `json:"id" jsonschema:"the note to read"`
}

type noteOutput struct {
	Text string `json:"text"`
}

func readNote(context.Context, noteInput) (noteOutput, error) {
	return noteOutput{Text: "hello"}, nil
}

func readResource(context.Context, string) ([]mcpkit.ResourceContent, error) {
	return []mcpkit.ResourceContent{{MIMEType: "text/plain", Text: "hello"}}, nil
}

func validTool() *mcpkit.Tool {
	return &mcpkit.Tool{
		Name:        "get_note",
		Description: "Read one note.",
		Permission:  permissionRead,
		Effect:      mcpkit.EffectRead,
	}
}

func validTemplate() *mcpkit.ResourceTemplate {
	return &mcpkit.ResourceTemplate{
		Name:        "note",
		URITemplate: "notes://{id}",
		MIMEType:    "text/plain",
		Permission:  permissionRead,
	}
}

func TestNewRegistryRejectsBadOptions(t *testing.T) {
	t.Parallel()

	authorizer := mcpkit.NewScopeAuthorizer(nil)
	tests := []struct {
		name string
		opts mcpkit.RegistryOptions
	}{
		{name: "no name", opts: mcpkit.RegistryOptions{Authorizer: authorizer}},
		{name: "no authorizer", opts: mcpkit.RegistryOptions{Name: "x"}},
		{name: "empty permission", opts: mcpkit.RegistryOptions{Name: "x", Authorizer: authorizer, Permissions: []string{""}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if _, err := mcpkit.NewRegistry(&tt.opts); err == nil {
				t.Error("NewRegistry() error = nil, want an error")
			}
		})
	}
}

func TestAddToolRejectsBadRegistrations(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		change func(*mcpkit.Tool)
	}{
		{name: "no name", change: func(tool *mcpkit.Tool) { tool.Name = "" }},
		{name: "reserved name", change: func(tool *mcpkit.Tool) { tool.Name = mcpkit.UnknownName }},
		{name: "zero effect", change: func(tool *mcpkit.Tool) { tool.Effect = "" }},
		{name: "unsupported effect", change: func(tool *mcpkit.Tool) { tool.Effect = "write" }},
		{name: "undeclared permission", change: func(tool *mcpkit.Tool) { tool.Permission = "notes.raed" }},
		{name: "no permission", change: func(tool *mcpkit.Tool) { tool.Permission = "" }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			registry, _ := newRegistry(t, &harnessOptions{})

			tool := validTool()
			tt.change(tool)
			if err := mcpkit.AddTool(registry, tool, readNote); err == nil {
				t.Error("AddTool() error = nil, want an error")
			}
		})
	}
}

func TestRegistrationRejectsNilArguments(t *testing.T) {
	t.Parallel()
	registry, _ := newRegistry(t, &harnessOptions{})

	var handler mcpkit.ToolHandler[noteInput, noteOutput]
	if err := mcpkit.AddTool(registry, validTool(), handler); err == nil {
		t.Error("AddTool(nil handler) error = nil, want an error")
	}
	if err := mcpkit.AddTool(registry, nil, readNote); err == nil {
		t.Error("AddTool(nil tool) error = nil, want an error")
	}
	if err := mcpkit.AddTool(nil, validTool(), readNote); err == nil {
		t.Error("AddTool(nil registry) error = nil, want an error")
	}
	if err := registry.AddResourceTemplate(nil, readResource); err == nil {
		t.Error("AddResourceTemplate(nil template) error = nil, want an error")
	}
	if _, err := mcpkit.NewRegistry(nil); err == nil {
		t.Error("NewRegistry(nil) error = nil, want an error")
	}
}

func TestAddToolRejectsUnusableInputType(t *testing.T) {
	t.Parallel()
	registry, _ := newRegistry(t, &harnessOptions{})

	// A tool's input schema must be an object, so a string input cannot be
	// registered. The SDK panics; the registry reports an error.
	err := mcpkit.AddTool(registry, validTool(), func(context.Context, string) (noteOutput, error) {
		return noteOutput{}, nil
	})
	if err == nil {
		t.Error("AddTool(string input) error = nil, want an error")
	}
}

func TestNamesAreUniqueAcrossToolsAndTemplates(t *testing.T) {
	t.Parallel()
	registry, _ := newRegistry(t, &harnessOptions{})

	if err := mcpkit.AddTool(registry, validTool(), readNote); err != nil {
		t.Fatalf("AddTool() error = %v", err)
	}
	if err := mcpkit.AddTool(registry, validTool(), readNote); err == nil {
		t.Error("AddTool(duplicate) error = nil, want an error")
	}

	template := validTemplate()
	template.Name = validTool().Name
	if err := registry.AddResourceTemplate(template, readResource); err == nil {
		t.Error("AddResourceTemplate(name of a tool) error = nil, want an error")
	}
}

func TestAddResourceTemplateRejectsBadRegistrations(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		change  func(*mcpkit.ResourceTemplate)
		handler mcpkit.ResourceHandler
	}{
		{name: "no name", change: func(rt *mcpkit.ResourceTemplate) { rt.Name = "" }, handler: readResource},
		{name: "no URI template", change: func(rt *mcpkit.ResourceTemplate) { rt.URITemplate = "" }, handler: readResource},
		{name: "relative URI template", change: func(rt *mcpkit.ResourceTemplate) { rt.URITemplate = "notes/{id}" }, handler: readResource},
		{name: "malformed URI template", change: func(rt *mcpkit.ResourceTemplate) { rt.URITemplate = "notes://{id" }, handler: readResource},
		{name: "undeclared permission", change: func(rt *mcpkit.ResourceTemplate) { rt.Permission = "other" }, handler: readResource},
		{name: "nil handler", change: func(*mcpkit.ResourceTemplate) {}, handler: nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			registry, _ := newRegistry(t, &harnessOptions{})

			template := validTemplate()
			tt.change(template)
			if err := registry.AddResourceTemplate(template, tt.handler); err == nil {
				t.Error("AddResourceTemplate() error = nil, want an error")
			}
		})
	}
}

func TestRegistrationFailsAfterFreeze(t *testing.T) {
	t.Parallel()
	registry, audit := newRegistry(t, &harnessOptions{})
	serve(t, registry, audit, &harnessOptions{})

	if err := mcpkit.AddTool(registry, validTool(), readNote); !errors.Is(err, mcpkit.ErrFrozen) {
		t.Errorf("AddTool() after NewHTTP error = %v, want ErrFrozen", err)
	}
	if err := registry.AddResourceTemplate(validTemplate(), readResource); !errors.Is(err, mcpkit.ErrFrozen) {
		t.Errorf("AddResourceTemplate() after NewHTTP error = %v, want ErrFrozen", err)
	}
}

func TestNewHTTPRejectsBadConfig(t *testing.T) {
	t.Parallel()

	protector := fakeProtector{pick: always(alice())}
	tests := []struct {
		name string
		cfg  mcpkit.HTTPConfig
	}{
		{name: "no protector", cfg: mcpkit.HTTPConfig{AllowedHosts: []string{"docs.example.test"}}},
		{name: "no hosts", cfg: mcpkit.HTTPConfig{Protector: protector}},
		{name: "host with a path", cfg: mcpkit.HTTPConfig{Protector: protector, AllowedHosts: []string{"docs.example.test/mcp"}}},
		{name: "empty origin", cfg: mcpkit.HTTPConfig{Protector: protector, AllowedHosts: []string{"a"}, AllowedOrigins: []string{""}}},
		{name: "negative body limit", cfg: mcpkit.HTTPConfig{Protector: protector, AllowedHosts: []string{"a"}, MaxBodyBytes: -1}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			registry, _ := newRegistry(t, &harnessOptions{})

			if _, err := mcpkit.NewHTTP(registry, &tt.cfg); err == nil {
				t.Error("NewHTTP() error = nil, want an error")
			}
			// A rejected config must not freeze the registry.
			if err := mcpkit.AddTool(registry, validTool(), readNote); err != nil {
				t.Errorf("AddTool() after a rejected NewHTTP error = %v, want nil", err)
			}
		})
	}

	if _, err := mcpkit.NewHTTP(nil, &mcpkit.HTTPConfig{Protector: protector, AllowedHosts: []string{"a"}}); err == nil {
		t.Error("NewHTTP(nil registry) error = nil, want an error")
	}
	registry, _ := newRegistry(t, &harnessOptions{})
	if _, err := mcpkit.NewHTTP(registry, nil); err == nil {
		t.Error("NewHTTP(nil config) error = nil, want an error")
	}
}

func TestScopeAuthorizer(t *testing.T) {
	t.Parallel()

	authorizer := mcpkit.NewScopeAuthorizer(mcpkit.ScopeGrants{
		testIssuer:                   {"notes:read": {permissionRead}},
		"https://other.example.test": {"notes:read": {"other.read"}},
	})

	tests := []struct {
		name       string
		change     func(*identity.Request)
		wantAllow  bool
		wantReason string
	}{
		{name: "scope grants the permission", change: func(*identity.Request) {}, wantAllow: true, wantReason: mcpkit.ReasonScopeGrant},
		{
			name:       "no scopes",
			change:     func(r *identity.Request) { r.Principal.Scopes = nil },
			wantReason: mcpkit.ReasonNoGrant,
		},
		{
			name:       "scope grants another permission",
			change:     func(r *identity.Request) { r.Permission = "notes.write" },
			wantReason: mcpkit.ReasonNoGrant,
		},
		{
			name:       "same scope string from another issuer",
			change:     func(r *identity.Request) { r.Principal.Issuer = "https://other.example.test" },
			wantReason: mcpkit.ReasonNoGrant,
		},
		{
			name:       "issuer with no grants",
			change:     func(r *identity.Request) { r.Principal.Issuer = "https://unknown.example.test" },
			wantReason: mcpkit.ReasonNoGrant,
		},
		{
			name:       "effect other than read",
			change:     func(r *identity.Request) { r.Effect = "write" },
			wantReason: mcpkit.ReasonEffectNotAllowed,
		},
		{
			name:       "principal with no kind",
			change:     func(r *identity.Request) { r.Principal.Kind = "" },
			wantReason: mcpkit.ReasonInvalidPrincipal,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			req := &identity.Request{Principal: *alice(), Tool: "get_note", Permission: permissionRead, Effect: mcpkit.EffectRead}
			tt.change(req)

			got, err := authorizer.Decide(context.Background(), req)
			if err != nil {
				t.Fatalf("Decide() error = %v", err)
			}
			if got.Allowed != tt.wantAllow || got.Reason != tt.wantReason {
				t.Errorf("Decide() = {Allowed: %v, Reason: %q}, want {Allowed: %v, Reason: %q}",
					got.Allowed, got.Reason, tt.wantAllow, tt.wantReason)
			}
		})
	}
}

func TestScopeAuthorizerCopiesGrants(t *testing.T) {
	t.Parallel()

	grants := defaultGrants()
	authorizer := mcpkit.NewScopeAuthorizer(grants)
	grants[testIssuer]["notes:read"][0] = "changed"
	delete(grants, testIssuer)

	req := &identity.Request{Principal: *alice(), Permission: permissionRead, Effect: mcpkit.EffectRead}
	got, err := authorizer.Decide(context.Background(), req)
	if err != nil || !got.Allowed {
		t.Errorf("Decide() after the caller changed its map = %+v, %v; want allowed", got, err)
	}
	if perms := authorizer.Permissions(); len(perms) != 1 || perms[0] != permissionRead {
		t.Errorf("Permissions() = %v, want [%s]", perms, permissionRead)
	}
}
