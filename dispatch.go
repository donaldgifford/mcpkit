package mcpkit

import (
	"context"
	"errors"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/donaldgifford/mcpkit/identity"
)

// Messages a client may see. They are fixed so that no handler error text,
// policy detail or object name can leak through them.
const (
	messageDenied   = "permission denied"
	messageNotFound = "not found"
	messageFailed   = "the request could not be completed"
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
	c := &call{event: AuditEvent{ID: newEventID(), Method: method, Name: UnknownName, Decision: DecisionNone}}
	ctx = context.WithValue(ctx, callKey{}, c)
	defer r.finish(ctx, c)

	params, ok := req.GetParams().(*sdk.CallToolParamsRaw)
	if !ok || params == nil {
		return next(ctx, method, req)
	}
	op, known := r.lookupTool(params.Name)
	if !known {
		// The SDK answers with its protocol error for an unknown tool.
		return next(ctx, method, req)
	}

	// Policy runs before the SDK reads the arguments, so a caller with no
	// grant learns nothing from argument validation.
	if !r.authorize(ctx, c, op, "") {
		return toolError(messageDenied, c.event.ID), nil
	}

	result, err := next(ctx, method, req)
	if err != nil {
		// The handler was allowed to run and the SDK still failed, for
		// example because the output does not satisfy its schema. The SDK's
		// error text can quote the output, so it is replaced.
		c.mu.Lock()
		c.event.Outcome = failureOutcome(ctx)
		c.mu.Unlock()

		return nil, &jsonrpc.Error{
			Code:    jsonrpc.CodeInternalError,
			Message: messageFailed + " (reference " + c.event.ID + ")",
		}
	}
	if toolResult, isTool := result.(*sdk.CallToolResult); isTool && toolResult.IsError {
		// Still unset means the SDK refused the arguments itself.
		recordOutcome(ctx, OutcomeInvalid)
	}

	return result, nil
}

func (r *Registry) observeResource(ctx context.Context, method string, req sdk.Request, next sdk.MethodHandler) (sdk.Result, error) {
	c := &call{event: AuditEvent{ID: newEventID(), Method: method, Name: UnknownName, Decision: DecisionNone}}
	if params, ok := req.GetParams().(*sdk.ReadResourceParams); ok && params != nil {
		c.event.Target = params.URI
	}
	ctx = context.WithValue(ctx, callKey{}, c)
	defer r.finish(ctx, c)

	return next(ctx, method, req)
}

// readResource authorizes and runs a resource read. Which template matched
// is known only here, after the SDK has routed the URI.
func (r *Registry) readResource(ctx context.Context, op operation, uri string, fn ResourceHandler) (*sdk.ReadResourceResult, error) {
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

	contents, err := fn(ctx, uri)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			recordOutcome(ctx, OutcomeNotFound)
		} else {
			recordOutcome(ctx, failureOutcome(ctx))
		}

		// Every failure is reported as not found: a resource read has no
		// tool-error channel, and an internal error must not be told apart
		// from a hidden object.
		return nil, sdk.ResourceNotFoundError(uri)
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

// authorize runs the policy check for op and records the decision. It
// returns true only when the call may proceed.
func (r *Registry) authorize(ctx context.Context, c *call, op operation, target string) bool {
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

	actor := Actor{
		Issuer:   principal.Issuer,
		Subject:  principal.Subject,
		ClientID: principal.ClientID,
		Kind:     principal.Kind,
	}
	if principal.Workload != nil {
		actor.WorkloadID = principal.Workload.SPIFFEID
	}
	c.mu.Lock()
	c.event.Actor = actor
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

// finish emits the terminal audit event for c.
func (r *Registry) finish(ctx context.Context, c *call) {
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
}

// failedCall maps a tool handler's error to the result the client sees and
// records the outcome. The error text never reaches the client.
func failedCall(ctx context.Context, err error) *sdk.CallToolResult {
	if errors.Is(err, ErrNotFound) {
		recordOutcome(ctx, OutcomeNotFound)

		return toolError(messageNotFound, "")
	}
	recordOutcome(ctx, failureOutcome(ctx))

	return toolError(messageFailed, eventID(ctx))
}

// failureOutcome tells a canceled request apart from a handler failure.
func failureOutcome(ctx context.Context) Outcome {
	if ctx.Err() != nil {
		return OutcomeCanceled
	}

	return OutcomeError
}

// toolError builds a tool error result with a fixed message and, when
// given, the audit event ID as a reference for the operator.
func toolError(message, reference string) *sdk.CallToolResult {
	text := message
	if reference != "" {
		text += " (reference " + reference + ")"
	}

	return &sdk.CallToolResult{
		IsError: true,
		Content: []sdk.Content{&sdk.TextContent{Text: text}},
	}
}
