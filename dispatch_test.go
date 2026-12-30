package mcpkit_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/donaldgifford/mcpkit"
	"github.com/donaldgifford/mcpkit/identity"
)

// secret is text a handler error carries and no client may ever see.
const secret = "row 42 in table customers: password=hunter2"

type whoOutput struct {
	Subject string `json:"subject"`
	Issuer  string `json:"issuer"`
}

// stubAuthorizer returns a fixed decision and counts how often it is asked.
type stubAuthorizer struct {
	decision identity.Decision
	err      error
	calls    atomic.Int64
}

func (s *stubAuthorizer) Decide(context.Context, *identity.Request) (identity.Decision, error) {
	s.calls.Add(1)

	return s.decision, s.err
}

// countingTool registers get_note with a handler that counts its calls and
// returns err.
func countingTool(t *testing.T, registry *mcpkit.Registry, err error) *atomic.Int64 {
	t.Helper()

	var calls atomic.Int64
	addErr := mcpkit.AddTool(registry, validTool(), func(context.Context, noteInput) (noteOutput, error) {
		calls.Add(1)

		return noteOutput{Text: "hello"}, err
	})
	if addErr != nil {
		t.Fatalf("AddTool() error = %v", addErr)
	}

	return &calls
}

func callNote(t *testing.T, session *sdk.ClientSession, arguments any) *sdk.CallToolResult {
	t.Helper()

	result, err := session.CallTool(t.Context(), &sdk.CallToolParams{Name: "get_note", Arguments: arguments})
	if err != nil {
		t.Fatalf("CallTool() error = %v", err)
	}

	return result
}

func TestHandlerContextCarriesThePrincipal(t *testing.T) {
	t.Parallel()
	registry, audit := newRegistry(t, &harnessOptions{})

	err := mcpkit.AddTool(registry, validTool(), func(ctx context.Context, _ noteInput) (whoOutput, error) {
		principal, ok := identity.FromContext(ctx)
		if !ok {
			return whoOutput{}, errors.New("no principal in the handler context")
		}

		return whoOutput{Subject: principal.Subject, Issuer: principal.Issuer}, nil
	})
	if err != nil {
		t.Fatalf("AddTool() error = %v", err)
	}
	h := serve(t, registry, audit, &harnessOptions{})

	result := callNote(t, h.connect(t), map[string]any{"id": "n1"})
	if result.IsError {
		t.Fatalf("CallTool() is an error result: %s", resultText(t, result))
	}
	got, ok := result.StructuredContent.(map[string]any)
	if !ok {
		t.Fatalf("StructuredContent type = %T, want an object", result.StructuredContent)
	}
	if got["subject"] != "alice" || got["issuer"] != testIssuer {
		t.Errorf("handler saw principal %v, want subject alice from %s", got, testIssuer)
	}

	event := audit.only(t)
	want := mcpkit.AuditEvent{
		ID:         event.ID,
		Time:       testEpoch,
		Method:     mcpkit.MethodCallTool,
		Name:       "get_note",
		Permission: permissionRead,
		Effect:     mcpkit.EffectRead,
		Actor: mcpkit.Actor{
			Issuer:   testIssuer,
			Subject:  "alice",
			ClientID: "agent-app",
			Kind:     identity.KindUser,
		},
		Decision: mcpkit.DecisionAllow,
		Reason:   mcpkit.ReasonScopeGrant,
		Outcome:  mcpkit.OutcomeOK,
	}
	if event != want {
		t.Errorf("audit event = %+v, want %+v", event, want)
	}
	if event.ID == "" {
		t.Error("audit event has no ID")
	}
}

func TestHandlerContextIsCanceledWithTheRequest(t *testing.T) {
	t.Parallel()
	registry, audit := newRegistry(t, &harnessOptions{})

	started := make(chan struct{})
	stopped := make(chan error, 1)
	err := mcpkit.AddTool(registry, validTool(), func(ctx context.Context, _ noteInput) (noteOutput, error) {
		close(started)
		select {
		case <-ctx.Done():
			stopped <- ctx.Err()

			return noteOutput{}, ctx.Err()
		case <-time.After(30 * time.Second):
			stopped <- nil

			return noteOutput{}, nil
		}
	})
	if err != nil {
		t.Fatalf("AddTool() error = %v", err)
	}
	h := serve(t, registry, audit, &harnessOptions{})
	session := h.connect(t)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	callDone := make(chan error, 1)
	go func() {
		_, callErr := session.CallTool(ctx, &sdk.CallToolParams{Name: "get_note", Arguments: map[string]any{"id": "n1"}})
		callDone <- callErr
	}()

	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("the handler never started")
	}
	cancel()

	select {
	case got := <-stopped:
		if !errors.Is(got, context.Canceled) {
			t.Errorf("handler context error = %v, want context.Canceled", got)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the handler context was not canceled")
	}
	if callErr := <-callDone; callErr == nil {
		t.Error("CallTool() error = nil after cancellation, want an error")
	}

	// The audit event is written after the handler returns.
	deadline := time.Now().Add(10 * time.Second)
	for len(audit.all()) == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if event := audit.only(t); event.Outcome != mcpkit.OutcomeCanceled {
		t.Errorf("audit outcome = %q, want %q", event.Outcome, mcpkit.OutcomeCanceled)
	}
}

func TestDeniedCallsNeverReachTheHandler(t *testing.T) {
	t.Parallel()

	noScope := alice()
	noScope.Scopes = []string{"other:read"}

	tests := []struct {
		name         string
		opts         harnessOptions
		arguments    any
		wantReason   string
		wantRevision string
		wantSubject  string
	}{
		{
			name:       "no principal bound",
			opts:       harnessOptions{protector: fakeProtector{pick: always(nil)}},
			arguments:  map[string]any{"id": "n1"},
			wantReason: mcpkit.ReasonNoPrincipal,
		},
		{
			name:        "scope grants nothing",
			opts:        harnessOptions{protector: fakeProtector{pick: always(noScope)}},
			arguments:   map[string]any{"id": "n1"},
			wantReason:  mcpkit.ReasonNoGrant,
			wantSubject: "alice",
		},
		{
			name: "authorizer denies",
			opts: harnessOptions{authorizer: &stubAuthorizer{
				decision: identity.Decision{Reason: "tenant_mismatch", PolicyRevision: "rev-7"},
			}},
			arguments:    map[string]any{"id": "n1"},
			wantReason:   "tenant_mismatch",
			wantRevision: "rev-7",
			wantSubject:  "alice",
		},
		{
			name: "authorizer fails",
			opts: harnessOptions{authorizer: &stubAuthorizer{
				// Allowed is set to prove an error wins over the decision.
				decision: identity.Decision{Allowed: true},
				err:      errors.New(secret),
			}},
			arguments:   map[string]any{"id": "n1"},
			wantReason:  mcpkit.ReasonPolicyUnavailable,
			wantSubject: "alice",
		},
		{
			// A denied caller must not learn the input schema from
			// argument validation.
			name:        "denied with malformed arguments",
			opts:        harnessOptions{protector: fakeProtector{pick: always(noScope)}},
			arguments:   map[string]any{"id": 7, "extra": true},
			wantReason:  mcpkit.ReasonNoGrant,
			wantSubject: "alice",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			registry, audit := newRegistry(t, &tt.opts)
			calls := countingTool(t, registry, nil)
			h := serve(t, registry, audit, &tt.opts)

			result := callNote(t, h.connect(t), tt.arguments)
			event := audit.only(t)

			if !result.IsError {
				t.Fatal("CallTool() is not an error result, want permission denied")
			}
			if got, want := resultText(t, result), "permission denied (reference "+event.ID+")"; got != want {
				t.Errorf("CallTool() text = %q, want %q", got, want)
			}
			if result.StructuredContent != nil {
				t.Errorf("CallTool() structured content = %v, want none", result.StructuredContent)
			}
			if got := calls.Load(); got != 0 {
				t.Errorf("handler calls = %d, want 0", got)
			}
			if event.Decision != mcpkit.DecisionDeny || event.Outcome != mcpkit.OutcomeDenied {
				t.Errorf("audit = {Decision: %q, Outcome: %q}, want deny and denied", event.Decision, event.Outcome)
			}
			if event.Reason != tt.wantReason || event.PolicyRevision != tt.wantRevision {
				t.Errorf("audit = {Reason: %q, PolicyRevision: %q}, want {%q, %q}",
					event.Reason, event.PolicyRevision, tt.wantReason, tt.wantRevision)
			}
			if event.Actor.Subject != tt.wantSubject {
				t.Errorf("audit actor subject = %q, want %q", event.Actor.Subject, tt.wantSubject)
			}
			if event.Name != "get_note" || event.Permission != permissionRead {
				t.Errorf("audit = {Name: %q, Permission: %q}, want get_note and %s", event.Name, event.Permission, permissionRead)
			}
		})
	}
}

func TestMalformedArgumentsAreAuditedAndNeverReachTheHandler(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		arguments any
	}{
		{name: "wrong type", arguments: map[string]any{"id": 7}},
		{name: "missing required field", arguments: map[string]any{}},
		{name: "unknown field", arguments: map[string]any{"id": "n1", "extra": true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			registry, audit := newRegistry(t, &harnessOptions{})
			calls := countingTool(t, registry, nil)
			h := serve(t, registry, audit, &harnessOptions{})

			result := callNote(t, h.connect(t), tt.arguments)
			if !result.IsError {
				t.Error("CallTool() is not an error result, want a validation error")
			}
			if got := calls.Load(); got != 0 {
				t.Errorf("handler calls = %d, want 0", got)
			}
			event := audit.only(t)
			if event.Decision != mcpkit.DecisionAllow || event.Outcome != mcpkit.OutcomeInvalid {
				t.Errorf("audit = {Decision: %q, Outcome: %q}, want allow and invalid", event.Decision, event.Outcome)
			}
		})
	}
}

func TestUnknownToolIsAuditedUnderAFixedName(t *testing.T) {
	t.Parallel()
	registry, audit := newRegistry(t, &harnessOptions{})
	calls := countingTool(t, registry, nil)
	h := serve(t, registry, audit, &harnessOptions{})

	// The requested name is caller-chosen text, so it must not become an
	// audit or metric label.
	_, err := h.connect(t).CallTool(t.Context(), &sdk.CallToolParams{Name: "drop_all_" + secret})
	if err == nil {
		t.Fatal("CallTool(unknown) error = nil, want a protocol error")
	}

	event := audit.only(t)
	if event.Name != mcpkit.UnknownName {
		t.Errorf("audit name = %q, want %q", event.Name, mcpkit.UnknownName)
	}
	if event.Decision != mcpkit.DecisionNone || event.Outcome != mcpkit.OutcomeInvalid {
		t.Errorf("audit = {Decision: %q, Outcome: %q}, want none and invalid", event.Decision, event.Outcome)
	}
	if got := calls.Load(); got != 0 {
		t.Errorf("handler calls = %d, want 0", got)
	}
}

func TestHandlerErrorsAreRedacted(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		err         error
		wantText    func(eventID string) string
		wantOutcome mcpkit.Outcome
	}{
		{
			name:        "internal error",
			err:         errors.New(secret),
			wantText:    func(id string) string { return "the request could not be completed (reference " + id + ")" },
			wantOutcome: mcpkit.OutcomeError,
		},
		{
			name:        "not found",
			err:         mcpkit.ErrNotFound,
			wantText:    func(string) string { return "not found" },
			wantOutcome: mcpkit.OutcomeNotFound,
		},
		{
			name:        "wrapped not found",
			err:         errors.Join(mcpkit.ErrNotFound, errors.New(secret)),
			wantText:    func(string) string { return "not found" },
			wantOutcome: mcpkit.OutcomeNotFound,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			registry, audit := newRegistry(t, &harnessOptions{})
			calls := countingTool(t, registry, tt.err)
			h := serve(t, registry, audit, &harnessOptions{})

			result := callNote(t, h.connect(t), map[string]any{"id": "n1"})
			event := audit.only(t)

			if !result.IsError {
				t.Fatal("CallTool() is not an error result")
			}
			if got, want := resultText(t, result), tt.wantText(event.ID); got != want {
				t.Errorf("CallTool() text = %q, want %q", got, want)
			}
			if result.StructuredContent != nil {
				t.Errorf("CallTool() structured content = %v, want none", result.StructuredContent)
			}
			if got := calls.Load(); got != 1 {
				t.Errorf("handler calls = %d, want 1", got)
			}
			if event.Outcome != tt.wantOutcome || event.Decision != mcpkit.DecisionAllow {
				t.Errorf("audit = {Decision: %q, Outcome: %q}, want allow and %q", event.Decision, event.Outcome, tt.wantOutcome)
			}
			if strings.Contains(event.Reason+event.Target+event.Name, "hunter2") {
				t.Errorf("audit event carries handler error text: %+v", event)
			}
		})
	}
}

// resourceRegistry registers one template whose handler serves a single
// note and reports every other URI as fn decides.
func resourceRegistry(t *testing.T, opts *harnessOptions, fn mcpkit.ResourceHandler) (*harness, *atomic.Int64) {
	t.Helper()

	registry, audit := newRegistry(t, opts)
	var calls atomic.Int64
	err := registry.AddResourceTemplate(validTemplate(), func(ctx context.Context, uri string) ([]mcpkit.ResourceContent, error) {
		calls.Add(1)

		return fn(ctx, uri)
	})
	if err != nil {
		t.Fatalf("AddResourceTemplate() error = %v", err)
	}

	return serve(t, registry, audit, opts), &calls
}

func noteStore(_ context.Context, uri string) ([]mcpkit.ResourceContent, error) {
	switch uri {
	case "notes://n1":
		return []mcpkit.ResourceContent{{MIMEType: "text/plain", Text: "hello"}}, nil
	case "notes://broken":
		return nil, errors.New(secret)
	default:
		return nil, mcpkit.ErrNotFound
	}
}

func TestReadResource(t *testing.T) {
	t.Parallel()
	h, calls := resourceRegistry(t, &harnessOptions{}, noteStore)

	result, err := h.connect(t).ReadResource(t.Context(), &sdk.ReadResourceParams{URI: "notes://n1"})
	if err != nil {
		t.Fatalf("ReadResource() error = %v", err)
	}
	if len(result.Contents) != 1 {
		t.Fatalf("ReadResource() contents = %d, want 1", len(result.Contents))
	}
	got := result.Contents[0]
	if got.URI != "notes://n1" || got.MIMEType != "text/plain" || got.Text != "hello" {
		t.Errorf("ReadResource() content = %+v, want notes://n1 text/plain hello", got)
	}
	if n := calls.Load(); n != 1 {
		t.Errorf("handler calls = %d, want 1", n)
	}

	event := h.audit.only(t)
	if event.Method != mcpkit.MethodReadResource || event.Name != "note" || event.Target != "notes://n1" {
		t.Errorf("audit = {Method: %q, Name: %q, Target: %q}, want resources/read note notes://n1",
			event.Method, event.Name, event.Target)
	}
	if event.Decision != mcpkit.DecisionAllow || event.Outcome != mcpkit.OutcomeOK {
		t.Errorf("audit = {Decision: %q, Outcome: %q}, want allow and ok", event.Decision, event.Outcome)
	}
}

// TestResourceFailuresAreIndistinguishable checks that a caller cannot tell
// a hidden resource from a missing one, a failing one, or one it may not
// read.
func TestResourceFailuresAreIndistinguishable(t *testing.T) {
	t.Parallel()

	noScope := alice()
	noScope.Scopes = nil

	tests := []struct {
		name         string
		opts         harnessOptions
		uri          string
		wantCalls    int64
		wantName     string
		wantDecision mcpkit.AuditDecision
		wantOutcome  mcpkit.Outcome
	}{
		{
			name: "missing", uri: "notes://absent", wantCalls: 1,
			wantName: "note", wantDecision: mcpkit.DecisionAllow, wantOutcome: mcpkit.OutcomeNotFound,
		},
		{
			name: "handler failure", uri: "notes://broken", wantCalls: 1,
			wantName: "note", wantDecision: mcpkit.DecisionAllow, wantOutcome: mcpkit.OutcomeError,
		},
		{
			name: "denied", uri: "notes://n1", opts: harnessOptions{protector: fakeProtector{pick: always(noScope)}},
			wantName: "note", wantDecision: mcpkit.DecisionDeny, wantOutcome: mcpkit.OutcomeDenied,
		},
		{
			// Without a principal there is no catalog to match the URI
			// against, so the template is never identified.
			name: "no principal", uri: "notes://n1", opts: harnessOptions{protector: fakeProtector{pick: always(nil)}},
			wantName: mcpkit.UnknownName, wantDecision: mcpkit.DecisionDeny, wantOutcome: mcpkit.OutcomeDenied,
		},
		{
			name: "no matching template", uri: "other://n1",
			wantName: mcpkit.UnknownName, wantDecision: mcpkit.DecisionNone, wantOutcome: mcpkit.OutcomeInvalid,
		},
	}

	// Every case must produce this error, with only the URI differing.
	wantError := func(uri string) (code int64, message string) {
		var wire *jsonrpc.Error
		if !errors.As(sdk.ResourceNotFoundError(uri), &wire) {
			t.Fatal("ResourceNotFoundError is not a *jsonrpc.Error")
		}

		return wire.Code, wire.Message
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h, calls := resourceRegistry(t, &tt.opts, noteStore)

			_, err := h.connect(t).ReadResource(t.Context(), &sdk.ReadResourceParams{URI: tt.uri})
			var wire *jsonrpc.Error
			if !errors.As(err, &wire) {
				t.Fatalf("ReadResource() error = %v (%T), want a *jsonrpc.Error", err, err)
			}
			wantCode, wantMessage := wantError(tt.uri)
			if wire.Code != wantCode || wire.Message != wantMessage {
				t.Errorf("ReadResource() error = {%d, %q}, want {%d, %q}", wire.Code, wire.Message, wantCode, wantMessage)
			}
			if strings.Contains(err.Error(), "hunter2") {
				t.Errorf("ReadResource() error leaks handler text: %v", err)
			}
			if got := calls.Load(); got != tt.wantCalls {
				t.Errorf("handler calls = %d, want %d", got, tt.wantCalls)
			}

			event := h.audit.only(t)
			if event.Name != tt.wantName || event.Decision != tt.wantDecision || event.Outcome != tt.wantOutcome {
				t.Errorf("audit = {Name: %q, Decision: %q, Outcome: %q}, want {%q, %q, %q}",
					event.Name, event.Decision, event.Outcome, tt.wantName, tt.wantDecision, tt.wantOutcome)
			}
			if event.Target != tt.uri {
				t.Errorf("audit target = %q, want %q", event.Target, tt.uri)
			}
		})
	}
}

func TestCatalogListsRegisteredOperations(t *testing.T) {
	t.Parallel()
	registry, audit := newRegistry(t, &harnessOptions{})
	countingTool(t, registry, nil)
	if err := registry.AddResourceTemplate(validTemplate(), readResource); err != nil {
		t.Fatalf("AddResourceTemplate() error = %v", err)
	}
	h := serve(t, registry, audit, &harnessOptions{})
	session := h.connect(t)

	tools, err := session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatalf("ListTools() error = %v", err)
	}
	if len(tools.Tools) != 1 || tools.Tools[0].Name != "get_note" {
		t.Errorf("ListTools() = %+v, want only get_note", tools.Tools)
	}

	templates, err := session.ListResourceTemplates(t.Context(), nil)
	if err != nil {
		t.Fatalf("ListResourceTemplates() error = %v", err)
	}
	if len(templates.ResourceTemplates) != 1 || templates.ResourceTemplates[0].URITemplate != "notes://{id}" {
		t.Errorf("ListResourceTemplates() = %+v, want only notes://{id}", templates.ResourceTemplates)
	}

	// Listing is not a call, so it leaves no call audit event.
	if events := audit.all(); len(events) != 0 {
		t.Errorf("audit events after listing = %+v, want none", events)
	}
}

func TestConcurrentCallsAreAuditedSeparately(t *testing.T) {
	t.Parallel()

	const callers = 24

	noScope := alice()
	noScope.Subject = "mallory"
	noScope.Scopes = nil
	// Odd-numbered callers present a principal with no grant.
	protector := fakeProtector{pick: func(r *http.Request) *identity.Principal {
		if r.Header.Get(callerHeader) == "denied" {
			return noScope
		}

		return alice()
	}}
	opts := &harnessOptions{protector: protector}
	registry, audit := newRegistry(t, opts)
	calls := countingTool(t, registry, nil)
	h := serve(t, registry, audit, opts)

	errs := make(chan error, callers)
	for i := range callers {
		go func() {
			denied := i%2 == 1
			errs <- h.callAs(t.Context(), denied)
		}()
	}
	for range callers {
		if err := <-errs; err != nil {
			t.Error(err)
		}
	}

	if got := calls.Load(); got != callers/2 {
		t.Errorf("handler calls = %d, want %d", got, callers/2)
	}
	seen := make(map[string]bool)
	for _, event := range audit.all() {
		if seen[event.ID] {
			t.Errorf("audit event ID %q was used twice", event.ID)
		}
		seen[event.ID] = true

		wantOutcome := mcpkit.OutcomeOK
		if event.Actor.Subject == "mallory" {
			wantOutcome = mcpkit.OutcomeDenied
		}
		if event.Outcome != wantOutcome {
			t.Errorf("audit outcome for %s = %q, want %q", event.Actor.Subject, event.Outcome, wantOutcome)
		}
	}
	if len(seen) != callers {
		t.Errorf("audit events = %d, want %d", len(seen), callers)
	}
}
