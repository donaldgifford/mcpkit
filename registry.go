package mcpkit

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/donaldgifford/mcpkit/identity"
)

// ProtocolVersion is the one MCP revision the runtime speaks.
const ProtocolVersion = "2026-07-28"

// Effect is what an operation does to the host's data. It is an alias so
// that generated code and hosts need to import only this package.
type Effect = identity.Effect

// EffectRead is an operation that changes nothing. It is the only effect
// in this release.
const EffectRead = identity.EffectRead

// Registration and construction errors.
var (
	// ErrFrozen is returned when a tool or resource is registered after an
	// endpoint has been built from the registry.
	ErrFrozen = errors.New("registry is frozen")
	// ErrNotFound is what a handler returns for an object that does not
	// exist or that the caller may not see. The two cases must be
	// indistinguishable to the client, so a handler must return this same
	// error for both.
	ErrNotFound = errors.New("not found")
)

// Tool describes a tool to register.
type Tool struct {
	// Name is the tool name clients call. It must be unique in a registry.
	Name string
	// Description tells a model what the tool does.
	Description string
	// Permission is the permission a caller needs. It must be one of the
	// registry's declared permissions.
	Permission string
	// Effect is what the tool does. The zero value is rejected.
	Effect Effect
}

// ToolHandler is the host's implementation of a tool. The context carries
// the verified principal, readable with identity.FromContext, and is
// canceled when the request is. The handler must enforce object visibility
// itself and return [ErrNotFound] for anything the caller may not see.
type ToolHandler[I, O any] func(ctx context.Context, input I) (O, error)

// ResourceTemplate describes a family of readable resources.
type ResourceTemplate struct {
	// Name is the template name. It must be unique in a registry.
	Name string
	// Title is a short human-readable name.
	Title string
	// Description tells a model what the resources are.
	Description string
	// URITemplate is an absolute RFC 6570 template, such as
	// "docs://{repo}/{id}".
	URITemplate string
	// MIMEType is the type of the primary content.
	MIMEType string
	// Permission is the permission a caller needs to read.
	Permission string
}

// ResourceContent is one representation of a resource.
type ResourceContent struct {
	MIMEType string
	Text     string
}

// ResourceHandler is the host's implementation of a resource read. It
// follows the same rules as a [ToolHandler].
type ResourceHandler func(ctx context.Context, uri string) ([]ResourceContent, error)

// RegistryOptions configures a [Registry].
type RegistryOptions struct {
	// Name and Version identify the server to clients. Name is required.
	Name    string
	Version string
	// Permissions declares every permission an operation may be registered
	// with. Registering with any other permission fails, which catches a
	// misspelled permission at startup instead of as a silent denial.
	Permissions []string
	// Authorizer decides every call. It is required.
	Authorizer identity.Authorizer
	// Audit receives one event per call. When nil, events are discarded.
	Audit AuditSink
	// Now returns the current time for audit events. It defaults to
	// time.Now.
	Now func() time.Time
}

// Registry holds the tools and resource templates a host exposes. Build it
// at startup, register everything, then pass it to [NewHTTP]. Registration
// is safe for concurrent use; after the registry is frozen it fails.
type Registry struct {
	server      *sdk.Server
	authorizer  identity.Authorizer
	audit       AuditSink
	now         func() time.Time
	permissions []string

	mu     sync.Mutex
	frozen bool
	tools  map[string]operation
	names  map[string]struct{}
}

// operation is the policy-relevant part of a registered tool or template.
type operation struct {
	name       string
	permission string
	effect     Effect
}

// NewRegistry returns an empty registry.
func NewRegistry(opts *RegistryOptions) (*Registry, error) {
	if opts == nil {
		return nil, errors.New("registry: options are required")
	}
	if opts.Name == "" {
		return nil, errors.New("registry: a name is required")
	}
	if opts.Authorizer == nil {
		return nil, errors.New("registry: an authorizer is required")
	}
	if slices.Contains(opts.Permissions, "") {
		return nil, errors.New("registry: a permission must not be empty")
	}

	r := &Registry{
		authorizer:  opts.Authorizer,
		audit:       opts.Audit,
		now:         opts.Now,
		permissions: slices.Clone(opts.Permissions),
		tools:       make(map[string]operation),
		names:       make(map[string]struct{}),
	}
	if r.audit == nil {
		r.audit = discardAudit{}
	}
	if r.now == nil {
		r.now = time.Now
	}

	r.server = sdk.NewServer(
		&sdk.Implementation{Name: opts.Name, Version: opts.Version},
		&sdk.ServerOptions{SupportedProtocolVersions: []string{ProtocolVersion}},
	)
	r.server.AddReceivingMiddleware(r.observe)

	return r, nil
}

// AddTool registers a typed tool. The input and output JSON Schemas are
// inferred from I and O; the SDK validates arguments against the input
// schema before fn runs.
//
// AddTool is a function, not a method, because Go methods cannot have type
// parameters.
func AddTool[I, O any](r *Registry, t *Tool, fn ToolHandler[I, O]) error {
	if r == nil || t == nil {
		return errors.New("tool: a registry and a tool are required")
	}
	if fn == nil {
		return fmt.Errorf("tool %q: a handler is required", t.Name)
	}
	op := operation{name: t.Name, permission: t.Permission, effect: t.Effect}

	r.mu.Lock()
	defer r.mu.Unlock()

	if err := r.checkOperation("tool", op); err != nil {
		return err
	}

	// The SDK fixes the signature. The error is always nil because a
	// failure is reported as a redacted tool error result.
	//nolint:unparam // see above
	handler := func(ctx context.Context, _ *sdk.CallToolRequest, input I) (*sdk.CallToolResult, O, error) {
		output, err := fn(ctx, input)
		if err != nil {
			var zero O

			return failedCall(ctx, err), zero, nil
		}
		recordOutcome(ctx, OutcomeOK)

		return nil, output, nil
	}
	// The SDK panics when it cannot infer a schema from I or O. That is a
	// registration mistake, so it is reported as one.
	err := registerSafely(func() {
		sdk.AddTool(r.server, &sdk.Tool{Name: t.Name, Description: t.Description}, handler)
	})
	if err != nil {
		return fmt.Errorf("tool %q: %w", t.Name, err)
	}

	r.tools[t.Name] = op
	r.names[t.Name] = struct{}{}

	return nil
}

// AddResourceTemplate registers a family of readable resources.
func (r *Registry) AddResourceTemplate(t *ResourceTemplate, fn ResourceHandler) error {
	if t == nil {
		return errors.New("resource template: a template is required")
	}
	if fn == nil {
		return fmt.Errorf("resource template %q: a handler is required", t.Name)
	}
	if !hasScheme(t.URITemplate) {
		return fmt.Errorf("resource template %q: URI template %q must start with a scheme", t.Name, t.URITemplate)
	}
	op := operation{name: t.Name, permission: t.Permission, effect: EffectRead}

	r.mu.Lock()
	defer r.mu.Unlock()

	if err := r.checkOperation("resource template", op); err != nil {
		return err
	}

	handler := func(ctx context.Context, req *sdk.ReadResourceRequest) (*sdk.ReadResourceResult, error) {
		return r.readResource(ctx, op, req.Params.URI, fn)
	}
	err := registerSafely(func() {
		r.server.AddResourceTemplate(&sdk.ResourceTemplate{
			Name:        t.Name,
			Title:       t.Title,
			Description: t.Description,
			URITemplate: t.URITemplate,
			MIMEType:    t.MIMEType,
		}, handler)
	})
	if err != nil {
		return fmt.Errorf("resource template %q: %w", t.Name, err)
	}

	r.names[t.Name] = struct{}{}

	return nil
}

// checkOperation validates a registration. The caller holds r.mu.
func (r *Registry) checkOperation(kind string, op operation) error {
	switch {
	case r.frozen:
		return fmt.Errorf("%s %q: %w", kind, op.name, ErrFrozen)
	case op.name == "":
		return fmt.Errorf("%s: a name is required", kind)
	case op.name == UnknownName:
		return fmt.Errorf("%s %q: the name is reserved", kind, op.name)
	case !op.effect.Valid():
		return fmt.Errorf("%s %q: effect %q is not supported", kind, op.name, op.effect)
	case !slices.Contains(r.permissions, op.permission):
		return fmt.Errorf("%s %q: permission %q is not declared", kind, op.name, op.permission)
	}
	if _, taken := r.names[op.name]; taken {
		return fmt.Errorf("%s %q: the name is already registered", kind, op.name)
	}

	return nil
}

// freeze stops further registration.
func (r *Registry) freeze() {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.frozen = true
}

// lookupTool returns the registered tool called name.
func (r *Registry) lookupTool(name string) (operation, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	op, ok := r.tools[name]

	return op, ok
}

// hasScheme reports whether a URI template starts with a literal URI scheme,
// which makes every URI it expands to absolute.
func hasScheme(template string) bool {
	scheme, _, found := strings.Cut(template, ":")
	if !found || scheme == "" {
		return false
	}
	for i, c := range scheme {
		letter := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		other := (c >= '0' && c <= '9') || c == '+' || c == '-' || c == '.'
		if !letter && (i == 0 || !other) {
			return false
		}
	}

	return true
}

// registerSafely runs an SDK registration call and turns its panic into an
// error.
func registerSafely(register func()) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("the SDK rejected the registration: %v", recovered)
		}
	}()
	register()

	return nil
}

// newEventID returns a random audit event ID.
func newEventID() string {
	return rand.Text()
}
