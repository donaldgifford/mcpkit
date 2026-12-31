package mcpkit

import (
	"context"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/donaldgifford/mcpkit/identity"
)

// Messages a client may see. They are fixed so that no handler error text,
// policy detail or object name can leak through them.
const (
	messageDenied      = "permission denied"
	messageNotFound    = "not found"
	messageInvalid     = "invalid request"
	messageUnavailable = "temporarily unavailable"
	messageFailed      = "the request could not be completed"
)

// call is the state of one audited call. The SDK middleware creates it,
// the handler wrappers fill it in, and the middleware emits it as the
// terminal audit event.
type call struct {
	mu    sync.Mutex
	event AuditEvent
}

type callKey struct{}

func callFrom(ctx context.Context) *call {
	c, _ := ctx.Value(callKey{}).(*call) //nolint:errcheck // absent means nil, which every use checks

	return c
}

// recordOutcome sets how the call ended, unless an outcome is already set.
func recordOutcome(ctx context.Context, outcome Outcome) {
	c := callFrom(ctx)
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.event.Outcome == "" {
		c.event.Outcome = outcome
	}
}

// eventID returns the audit event ID for the call in ctx.
func eventID(ctx context.Context) string {
	if c := callFrom(ctx); c != nil {
		return c.event.ID
	}

	return ""
}

// observe is SDK receiving middleware. It runs for every method, so it
// sees calls the SDK later rejects without invoking a handler.
func (r *Registry) observe(next sdk.MethodHandler) sdk.MethodHandler {
	return func(ctx context.Context, method string, req sdk.Request) (sdk.Result, error) {
		noteMethod(ctx, method)

		switch method {
		case MethodCallTool:
			return r.observeTool(ctx, method, req, next)
		case MethodReadResource:
			return r.observeResource(ctx, method, req, next)
		default:
			return next(ctx, method, req)
		}
	}
}

func (r *Registry) observeTool(ctx context.Context, method string, req sdk.Request, next sdk.MethodHandler) (sdk.Result, error) {
	// The stage starts first so that the audit sink's context carries
	// whatever the observer attached, such as a trace span.
	ctx, end := r.start(ctx, StageDispatch)
	c := &call{event: AuditEvent{ID: newEventID(), Method: method, Name: UnknownName, Decision: DecisionNone}}
	ctx = context.WithValue(ctx, callKey{}, c)
	defer r.finish(ctx, c, end)

	params, ok := req.GetParams().(*sdk.CallToolParamsRaw)
	if !ok || params == nil {
		return next(ctx, method, req)
	}
	op, known := r.lookupTool(params.Name)
	if !known {
		// The SDK answers with its protocol error for an unknown tool.
		return next(ctx, method, req)
	}

	if principal, bound := identity.FromContext(ctx); bound && !op.visibleTo(principal.Kind) {
		// The tool is not in this caller's catalog. The SDK server for the
		// caller's kind does not have it, so the caller gets the same
		// protocol error as for a name nobody registered, while the audit
		// trail records what was attempted.
		r.denyOutsideCatalog(ctx, c, &op, &principal)

		return next(ctx, method, req)
	}

	// Policy runs before the SDK reads the arguments, so a caller with no
	// grant learns nothing from argument validation.
	if !r.authorize(ctx, c, &op, "") {
		return toolError(failure{message: messageDenied, reference: true}.text(c.event.ID)), nil
	}

	result, err := next(ctx, method, req)
	if err != nil {
		// The handler was allowed to run and the SDK still failed, for
		// example because the output does not satisfy its schema. The SDK's
		// error text can quote the output, so it is replaced.
		failed := classify(err, ctx.Err() != nil)
		c.mu.Lock()
		c.event.Outcome = failed.outcome
		c.mu.Unlock()

		return nil, &jsonrpc.Error{Code: jsonrpc.CodeInternalError, Message: failed.text(c.event.ID)}
	}
	if toolResult, isTool := result.(*sdk.CallToolResult); isTool && toolResult.IsError {
		// Still unset means the SDK refused the arguments itself.
		recordOutcome(ctx, OutcomeInvalid)
	}

	return result, nil
}

func (r *Registry) observeResource(ctx context.Context, method string, req sdk.Request, next sdk.MethodHandler) (sdk.Result, error) {
	ctx, end := r.start(ctx, StageDispatch)
	c := &call{event: AuditEvent{ID: newEventID(), Method: method, Name: UnknownName, Decision: DecisionNone}}
	if params, ok := req.GetParams().(*sdk.ReadResourceParams); ok && params != nil {
		c.event.Target = params.URI
	}
	ctx = context.WithValue(ctx, callKey{}, c)
	defer r.finish(ctx, c, end)

	if _, bound := identity.FromContext(ctx); !bound {
		// No catalog is served without a principal, so the SDK answers not
		// found and no handler wrapper runs. Record why.
		r.decided(ctx, c, func() {
			c.event.Decision = DecisionDeny
			c.event.Reason = ReasonNoPrincipal
			c.event.Outcome = OutcomeDenied
		})
	}

	return next(ctx, method, req)
}

// readResource authorizes and runs a resource read. Which template matched
// is known only here, after the SDK has routed the URI.
func (r *Registry) readResource(ctx context.Context, op *operation, uri string, fn ResourceHandler) (*sdk.ReadResourceResult, error) {
	c := callFrom(ctx)
	if c == nil {
		// Unreachable through the SDK, which always runs observe first.
		// Refuse rather than serve an unaudited read.
		return nil, sdk.ResourceNotFoundError(uri)
	}

	if !r.authorize(ctx, c, op, uri) {
		// A caller with no grant sees the same answer as for a missing
		// resource, so it cannot probe which URIs exist.
		return nil, sdk.ResourceNotFoundError(uri)
	}

	contents, err := runHandler(ctx, r, MethodReadResource, op.name, func(ctx context.Context) ([]ResourceContent, error) {
		return fn(ctx, uri)
	})
	if err != nil {
		failed := classify(err, ctx.Err() != nil)
		recordOutcome(ctx, failed.outcome)

		switch failed.outcome {
		case OutcomeInvalid:
			return nil, &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: failed.text(c.event.ID)}
		case OutcomeUnavailable:
			return nil, &jsonrpc.Error{Code: jsonrpc.CodeInternalError, Message: failed.text(c.event.ID)}
		default:
			// A resource read has no tool-error channel, and an internal
			// error must not be told apart from a hidden object. The
			// handler has to say so explicitly, with a typed error, for
			// the client to hear anything other than not found.
			return nil, sdk.ResourceNotFoundError(uri)
		}
	}
	recordOutcome(ctx, OutcomeOK)

	result := &sdk.ReadResourceResult{Contents: make([]*sdk.ResourceContents, 0, len(contents))}
	for _, content := range contents {
		result.Contents = append(result.Contents, &sdk.ResourceContents{
			URI:      uri,
			MIMEType: content.MIMEType,
			Text:     content.Text,
		})
	}

	return result, nil
}

// decided runs set, which records a policy decision on c, as the authorize
// stage, so every decision is observed however it was reached.
func (r *Registry) decided(ctx context.Context, c *call, set func()) {
	_, end := r.start(ctx, StageAuthorize)

	c.mu.Lock()
	set()
	result := &StageResult{
		Method:   c.event.Method,
		Name:     c.event.Name,
		Effect:   c.event.Effect,
		Decision: c.event.Decision,
		Reason:   c.event.Reason,
	}
	c.mu.Unlock()

	end(result)
}

// authorize runs the policy check for op as the authorize stage. It
// returns true only when the call may proceed.
func (r *Registry) authorize(ctx context.Context, c *call, op *operation, target string) bool {
	ctx, end := r.start(ctx, StageAuthorize)
	allowed := r.decide(ctx, c, op, target)

	c.mu.Lock()
	result := &StageResult{
		Method:   c.event.Method,
		Name:     op.name,
		Effect:   op.effect,
		Decision: c.event.Decision,
		Reason:   c.event.Reason,
	}
	c.mu.Unlock()
	end(result)

	return allowed
}

// decide asks the authorizer about op and records the decision on c.
func (r *Registry) decide(ctx context.Context, c *call, op *operation, target string) bool {
	c.mu.Lock()
	c.event.Name = op.name
	c.event.Permission = op.permission
	c.event.Effect = op.effect
	c.mu.Unlock()

	deny := func(reason, revision string) bool {
		c.mu.Lock()
		defer c.mu.Unlock()

		c.event.Decision = DecisionDeny
		c.event.Reason = reason
		c.event.PolicyRevision = revision
		c.event.Outcome = OutcomeDenied

		return false
	}

	principal, ok := identity.FromContext(ctx)
	if !ok {
		return deny(ReasonNoPrincipal, "")
	}

	c.mu.Lock()
	c.event.Actor = actorOf(&principal)
	c.mu.Unlock()

	decision, err := r.authorizer.Decide(ctx, &identity.Request{
		Principal:  principal,
		Tool:       op.name,
		Permission: op.permission,
		Resource:   target,
		Effect:     op.effect,
	})
	if err != nil {
		// The authorizer's error may hold caller data, so only the fact
		// of the outage is recorded.
		return deny(ReasonPolicyUnavailable, "")
	}
	if !decision.Allowed {
		return deny(decision.Reason, decision.PolicyRevision)
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	c.event.Decision = DecisionAllow
	c.event.Reason = decision.Reason
	c.event.PolicyRevision = decision.PolicyRevision

	return true
}

// finish emits the terminal audit event for c and ends its dispatch stage.
func (r *Registry) finish(ctx context.Context, c *call, end func(*StageResult)) {
	c.mu.Lock()
	if c.event.Outcome == "" {
		// No handler wrapper ran and the SDK returned a protocol error.
		c.event.Outcome = OutcomeInvalid
		if ctx.Err() != nil {
			c.event.Outcome = OutcomeCanceled
		}
	}
	c.event.Time = r.now()
	event := c.event
	c.mu.Unlock()

	// The request context may already be canceled; the sink still needs
	// the values it carries, such as a trace.
	r.audit.Record(context.WithoutCancel(ctx), &event)

	end(&StageResult{
		Method:   event.Method,
		Name:     event.Name,
		Outcome:  event.Outcome,
		Effect:   event.Effect,
		Decision: event.Decision,
		Reason:   event.Reason,
	})
}

// denyOutsideCatalog records a call to an operation that exists but is
// not offered to callers of the principal's kind.
func (r *Registry) denyOutsideCatalog(ctx context.Context, c *call, op *operation, principal *identity.Principal) {
	r.decided(ctx, c, func() {
		c.event.Name = op.name
		c.event.Permission = op.permission
		c.event.Effect = op.effect
		c.event.Actor = actorOf(principal)
		c.event.Decision = DecisionDeny
		c.event.Reason = ReasonNotInCatalog
		c.event.Outcome = OutcomeDenied
	})
}

// actorOf returns the audit reference for a principal.
func actorOf(principal *identity.Principal) Actor {
	actor := Actor{
		Issuer:   principal.Issuer,
		Subject:  principal.Subject,
		ClientID: principal.ClientID,
		Kind:     principal.Kind,
	}
	if principal.Workload != nil {
		actor.WorkloadID = principal.Workload.SPIFFEID
	}

	return actor
}

// failedCall maps a tool handler's error to the result the client sees and
// records the outcome. The error text never reaches the client.
func failedCall(ctx context.Context, err error) *sdk.CallToolResult {
	failed := classify(err, ctx.Err() != nil)
	recordOutcome(ctx, failed.outcome)

	return toolError(failed.text(eventID(ctx)))
}

// toolError builds a tool error result.
func toolError(text string) *sdk.CallToolResult {
	return &sdk.CallToolResult{
		IsError: true,
		Content: []sdk.Content{&sdk.TextContent{Text: text}},
	}
}
