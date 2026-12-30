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

// Tool describes a tool to register.
type Tool struct {
	// Name is the tool name clients call. It must be unique in a registry.
	Name string
	// Title is a short human-readable name for the tool. It is optional.
	Title string
	// Description tells a model what the tool does.
	Description string
	// ClosedWorld says the tool reads only the host's own data and reaches
	// nothing outside it, such as the web. Clients are told so with the
	// open-world hint set to false. Left false, the hint is omitted and a
	// client assumes an open world.
	ClosedWorld bool
	// Permission is the permission a caller needs. It must be one of the
	// registry's declared permissions.
	Permission string
	// Effect is what the tool does. The zero value is rejected.
	Effect Effect
	// Kinds limits the tool to callers of these kinds. Empty means every
	// caller. A caller of another kind does not see the tool listed and is
	// answered as if it did not exist. See [RegistryOptions.CatalogTTL]
	// for what this does to caching.
	Kinds []identity.Kind
}

// ToolHandler is the host's implementation of a tool. The context carries
// the verified principal, readable with identity.FromContext, and is
// canceled when the request is. The handler must enforce object visibility
// itself and return [ErrNotFound] for anything the caller may not see.
//
// The client receives the output as structured content, and beside it one
// text block: the output's JSON, or what the output's ResultText method
// returns when it implements [ResultTexter].
type ToolHandler[I, O any] func(ctx context.Context, input I) (O, error)

// ResultTexter is implemented by a tool output that supplies the text block
// sent beside its structured content. Without it the text is the output's
// JSON. Use it when the readable form of a result is not its JSON, for
// example a document whose text is markdown.
type ResultTexter interface {
	ResultText() string
}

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
	// Kinds limits the template to callers of these kinds, as
	// [Tool.Kinds] does.
	Kinds []identity.Kind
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
	// Instructions tells a client's model how to use the server. It is
	// optional.
	Instructions string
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
	// Observer receives timings and counts. When nil, nothing is measured.
	// Use [Observers] to report to more than one.
	Observer Observer
	// CatalogTTL is how long a client may reuse the tool and template
	// listings before asking again. It applies only to a fixed catalog,
	// one where no operation sets Kinds: every caller then sees the same
	// listing, and any cache may hold it. As soon as one operation is
	// limited to a kind, listings differ by caller, and they are marked
	// private and immediately stale whatever this says. Resource contents
	// are always private and immediately stale.
	CatalogTTL time.Duration
}

// Registry holds the tools and resource templates a host exposes. Build it
// at startup, register everything, then pass it to [NewHTTP]. Registration
// is safe for concurrent use; after the registry is frozen it fails.
type Registry struct {
	// servers holds one immutable SDK server per caller kind, each with
	// the operations that kind may see. A request is routed to the server
	// for its verified principal, so no listing is ever filtered per
	// request and no server is changed after startup.
	servers map[identity.Kind]*sdk.Server
	// anonymous has no operations. It answers a request that reaches the
	// SDK without a principal, which a correct Protector never allows.
	anonymous   *sdk.Server
	catalogTTL  time.Duration
	observer    Observer
	authorizer  identity.Authorizer
	audit       AuditSink
	now         func() time.Time
	permissions []string

	mu     sync.Mutex
	frozen bool
	// callerDependent is set once any operation is limited to a kind.
	callerDependent bool
	tools           map[string]operation
	names           map[string]struct{}
}

// callerKinds are the kinds a principal can have.
var callerKinds = []identity.Kind{identity.KindUser, identity.KindService}

// operation is the policy-relevant part of a registered tool or template.
type operation struct {
	name       string
	permission string
	effect     Effect
	// kinds is empty when every caller may see the operation.
	kinds []identity.Kind
}

// visibleTo reports whether a caller of kind has the operation in its
// catalog.
func (o *operation) visibleTo(kind identity.Kind) bool {
	return len(o.kinds) == 0 || slices.Contains(o.kinds, kind)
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
	if opts.CatalogTTL < 0 {
		return nil, errors.New("registry: the catalog TTL must not be negative")
	}

	r := &Registry{
		authorizer:  opts.Authorizer,
		audit:       opts.Audit,
		now:         opts.Now,
		permissions: slices.Clone(opts.Permissions),
		catalogTTL:  opts.CatalogTTL,
		observer:    opts.Observer,
		servers:     make(map[identity.Kind]*sdk.Server, len(callerKinds)),
		tools:       make(map[string]operation),
		names:       make(map[string]struct{}),
	}
	if r.audit == nil {
		r.audit = discardAudit{}
	}
	if r.now == nil {
		r.now = time.Now
	}

	newServer := func() *sdk.Server {
		server := sdk.NewServer(
			&sdk.Implementation{Name: opts.Name, Version: opts.Version},
			&sdk.ServerOptions{
				Instructions:              opts.Instructions,
				SupportedProtocolVersions: []string{ProtocolVersion},
				SetCacheable:              r.setCacheable,
			},
		)
		server.AddReceivingMiddleware(r.observe)

		return server
	}
	for _, kind := range callerKinds {
		r.servers[kind] = newServer()
	}
	r.anonymous = newServer()

	return r, nil
}

// serverFor returns the SDK server holding the catalog of the request's
// verified principal.
func (r *Registry) serverFor(ctx context.Context) *sdk.Server {
	principal, ok := identity.FromContext(ctx)
	if !ok {
		return r.anonymous
	}
	if server, known := r.servers[principal.Kind]; known {
		return server
	}

	return r.anonymous
}

// setCacheable decides how long a client may reuse a result and who may
// cache it. The SDK calls it for listings and for resource contents.
func (r *Registry) setCacheable(_ context.Context, req sdk.Request, c *sdk.Cacheable) {
	_, isRead := req.GetParams().(*sdk.ReadResourceParams)

	r.mu.Lock()
	callerDependent := r.callerDependent
	r.mu.Unlock()

	if isRead || callerDependent {
		// The result depends on who asked. Until cache isolation between
		// callers is proven, it is never reused.
		c.TTLMs = 0
		c.CacheScope = cacheScopePrivate

		return
	}
	c.TTLMs = int(r.catalogTTL.Milliseconds())
	c.CacheScope = cacheScopePublic
}

// The MCP cache scopes, which mirror HTTP's Cache-Control public and
// private.
const (
	cacheScopePublic  = "public"
	cacheScopePrivate = "private"
)

// register adds an operation to the server of every kind that may see it.
// The caller holds r.mu.
func (r *Registry) register(op *operation, add func(*sdk.Server)) error {
	for _, kind := range callerKinds {
		if !op.visibleTo(kind) {
			continue
		}
		if err := registerSafely(func() { add(r.servers[kind]) }); err != nil {
			return err
		}
	}
	if len(op.kinds) > 0 {
		r.callerDependent = true
	}

	return nil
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
	op := operation{name: t.Name, permission: t.Permission, effect: t.Effect, kinds: slices.Clone(t.Kinds)}

	r.mu.Lock()
	defer r.mu.Unlock()

	if err := r.checkOperation("tool", &op); err != nil {
		return err
	}

	// The SDK fixes the signature. The error is always nil because a
	// failure is reported as a redacted tool error result.
	//nolint:unparam // see above
	handler := func(ctx context.Context, _ *sdk.CallToolRequest, input I) (*sdk.CallToolResult, O, error) {
		output, err := runHandler(ctx, r, MethodCallTool, op.name, func(ctx context.Context) (O, error) {
			return fn(ctx, input)
		})
		if err != nil {
			var zero O

			return failedCall(ctx, err), zero, nil
		}
		recordOutcome(ctx, OutcomeOK)

		if texter, ok := any(output).(ResultTexter); ok {
			// The SDK keeps supplied content and adds the structured
			// output beside it.
			return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: texter.ResultText()}}}, output, nil
		}

		return nil, output, nil
	}
	// The SDK panics when it cannot infer a schema from I or O. That is a
	// registration mistake, so it is reported as one.
	err := r.register(&op, func(server *sdk.Server) {
		sdk.AddTool(server, describe(t), handler)
	})
	if err != nil {
		return fmt.Errorf("tool %q: %w", t.Name, err)
	}

	r.tools[t.Name] = op
	r.names[t.Name] = struct{}{}

	return nil
}

// describe returns the SDK description of t, with the behavior hints its
// effect implies.
func describe(t *Tool) *sdk.Tool {
	annotations := &sdk.ToolAnnotations{Title: t.Title}
	if t.Effect == EffectRead {
		// A read changes nothing, so repeating it changes nothing either.
		annotations.ReadOnlyHint = true
		annotations.IdempotentHint = true
	}
	if t.ClosedWorld {
		closed := false
		annotations.OpenWorldHint = &closed
	}

	return &sdk.Tool{Name: t.Name, Title: t.Title, Description: t.Description, Annotations: annotations}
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
	op := operation{name: t.Name, permission: t.Permission, effect: EffectRead, kinds: slices.Clone(t.Kinds)}

	r.mu.Lock()
	defer r.mu.Unlock()

	if err := r.checkOperation("resource template", &op); err != nil {
		return err
	}

	handler := func(ctx context.Context, req *sdk.ReadResourceRequest) (*sdk.ReadResourceResult, error) {
		return r.readResource(ctx, &op, req.Params.URI, fn)
	}
	err := r.register(&op, func(server *sdk.Server) {
		server.AddResourceTemplate(&sdk.ResourceTemplate{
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
func (r *Registry) checkOperation(kind string, op *operation) error {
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
	for i, callerKind := range op.kinds {
		if !callerKind.Valid() {
			return fmt.Errorf("%s %q: caller kind %q is not a defined kind", kind, op.name, callerKind)
		}
		if slices.Contains(op.kinds[:i], callerKind) {
			return fmt.Errorf("%s %q: caller kind %q is listed twice", kind, op.name, callerKind)
		}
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

// runHandler runs a host handler as its own stage. The handler gets the
// stage's context, so a span the observer starts is the parent of
// whatever the handler calls.
func runHandler[T any](ctx context.Context, r *Registry, method, name string, run func(context.Context) (T, error)) (T, error) {
	ctx, end := r.start(ctx, StageHandler)

	out, err := run(ctx)

	outcome := OutcomeOK
	if err != nil {
		outcome = classify(err, ctx.Err() != nil).outcome
	}
	end(&StageResult{Method: method, Name: name, Outcome: outcome})

	return out, err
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
