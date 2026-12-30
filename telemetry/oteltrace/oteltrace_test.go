package oteltrace_test

import (
	"context"
	"encoding/binary"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"

	"github.com/donaldgifford/mcpkit"
	"github.com/donaldgifford/mcpkit/internal/telemetrytest"
	"github.com/donaldgifford/mcpkit/telemetry/oteltrace"
)

// recorder is a TracerProvider that keeps every ended span. It stands in
// for the OpenTelemetry SDK, which this module does not depend on.
type recorder struct {
	noop.TracerProvider

	mu    sync.Mutex
	next  uint64
	scope string
	ended []*span
}

func (r *recorder) Tracer(name string, _ ...trace.TracerOption) trace.Tracer {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.scope = name

	return &tracer{recorder: r}
}

func (r *recorder) spans() []*span {
	r.mu.Lock()
	defer r.mu.Unlock()

	return slices.Clone(r.ended)
}

type tracer struct {
	noop.Tracer

	recorder *recorder
}

func (t *tracer) Start(ctx context.Context, name string, _ ...trace.SpanStartOption) (context.Context, trace.Span) {
	t.recorder.mu.Lock()
	t.recorder.next++
	id := t.recorder.next
	t.recorder.mu.Unlock()

	var (
		traceID trace.TraceID
		spanID  trace.SpanID
	)
	parent := trace.SpanContextFromContext(ctx)
	if parent.IsValid() {
		traceID = parent.TraceID()
	} else {
		binary.BigEndian.PutUint64(traceID[8:], id)
	}
	binary.BigEndian.PutUint64(spanID[:], id)

	s := &span{
		recorder: t.recorder,
		name:     name,
		parent:   parent.SpanID(),
		context:  trace.NewSpanContext(trace.SpanContextConfig{TraceID: traceID, SpanID: spanID}),
	}

	return trace.ContextWithSpan(ctx, s), s
}

type span struct {
	noop.Span

	recorder *recorder
	name     string
	parent   trace.SpanID
	context  trace.SpanContext

	mu         sync.Mutex
	attributes map[attribute.Key]string
	status     codes.Code
	statusText string
	events     int
}

func (s *span) SpanContext() trace.SpanContext { return s.context }

func (s *span) SetAttributes(attrs ...attribute.KeyValue) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.attributes == nil {
		s.attributes = make(map[attribute.Key]string)
	}
	for _, attr := range attrs {
		s.attributes[attr.Key] = attr.Value.String()
	}
}

func (s *span) SetStatus(code codes.Code, description string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.status, s.statusText = code, description
}

func (s *span) RecordError(error, ...trace.EventOption) { s.addEvent() }

func (s *span) AddEvent(string, ...trace.EventOption) { s.addEvent() }

func (s *span) addEvent() {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.events++
}

func (s *span) End(...trace.SpanEndOption) {
	s.recorder.mu.Lock()
	defer s.recorder.mu.Unlock()

	s.recorder.ended = append(s.recorder.ended, s)
}

func (s *span) attr(key attribute.Key) string {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.attributes[key]
}

// describe renders a span as "name key=value ..." with sorted keys.
func (s *span) describe() string {
	s.mu.Lock()
	defer s.mu.Unlock()

	parts := make([]string, 0, len(s.attributes))
	for key, value := range s.attributes {
		parts = append(parts, string(key)+"="+value)
	}
	slices.Sort(parts)
	status := ""
	if s.status == codes.Error {
		status = " ERROR"
	}

	return s.name + " " + strings.Join(parts, " ") + status
}

// traceAudit is an AuditSink that keeps the trace and span each event
// arrived with.
type traceAudit struct {
	mu    sync.Mutex
	spans map[string]trace.SpanContext
}

func (a *traceAudit) Record(ctx context.Context, event *mcpkit.AuditEvent) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if a.spans == nil {
		a.spans = make(map[string]trace.SpanContext)
	}
	a.spans[event.Name+"/"+string(event.Outcome)] = trace.SpanContextFromContext(ctx)
}

func TestSpansForTheScenario(t *testing.T) {
	t.Parallel()

	provider := &recorder{}
	tracer, err := oteltrace.New(&oteltrace.Options{TracerProvider: provider, Reasons: []string{telemetrytest.HostReason}})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	audit := &traceAudit{}
	telemetrytest.Run(t, &telemetrytest.Options{Observer: tracer, Audit: audit})

	// Ten requests, so ten HTTP spans. A span ends just after its response
	// is sent, so the last can trail the last response.
	var spans []*span
	deadline := time.Now().Add(10 * time.Second)
	for {
		spans = provider.spans()
		done := 0
		for _, s := range spans {
			if s.name == "mcpkit.http" {
				done++
			}
		}
		if done == 10 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("HTTP spans = %d, want 10", done)
		}
		time.Sleep(2 * time.Millisecond)
	}
	if provider.scope != oteltrace.ScopeName {
		t.Errorf("instrumentation scope = %q, want %q", provider.scope, oteltrace.ScopeName)
	}

	got := make([]string, 0, len(spans))
	byID := make(map[trace.SpanID]*span, len(spans))
	for _, s := range spans {
		got = append(got, s.describe())
		byID[s.context.SpanID()] = s
	}
	slices.Sort(got)

	const (
		call    = "mcp.method.name=tools/call"
		allowed = "mcpkit.policy.decision=allow mcpkit.policy.effect=read mcpkit.policy.reason=scope_grant"
		denied  = "mcpkit.policy.decision=deny mcpkit.policy.effect=read mcpkit.policy.reason="
		none    = "mcpkit.policy.decision=none mcpkit.policy.effect=none mcpkit.policy.reason=none"
		http200 = "mcpkit.http http.response.status_code=200 " + call + " mcp.protocol.version=" + mcpkit.ProtocolVersion
	)
	want := []string{
		// 1: served.
		http200,
		"mcpkit.dispatch " + call + " mcpkit.operation=get_note mcpkit.outcome=ok " + allowed,
		"mcpkit.authorize " + call + " mcpkit.operation=get_note " + allowed,
		"mcpkit.handler " + call + " mcpkit.operation=get_note mcpkit.outcome=ok",
		// 2: the handler failed.
		http200,
		"mcpkit.dispatch " + call + " mcpkit.operation=get_note mcpkit.outcome=error " + allowed + " ERROR",
		"mcpkit.authorize " + call + " mcpkit.operation=get_note " + allowed,
		"mcpkit.handler " + call + " mcpkit.operation=get_note mcpkit.outcome=error ERROR",
		// 3: a dependency was unavailable.
		http200,
		"mcpkit.dispatch " + call + " mcpkit.operation=get_note mcpkit.outcome=unavailable " + allowed + " ERROR",
		"mcpkit.authorize " + call + " mcpkit.operation=get_note " + allowed,
		"mcpkit.handler " + call + " mcpkit.operation=get_note mcpkit.outcome=unavailable ERROR",
		// 4 to 6: denied, so no handler span.
		http200,
		"mcpkit.dispatch " + call + " mcpkit.operation=purge_notes mcpkit.outcome=denied " + denied + "no_grant",
		"mcpkit.authorize " + call + " mcpkit.operation=purge_notes " + denied + "no_grant",
		http200,
		"mcpkit.dispatch " + call + " mcpkit.operation=get_note mcpkit.outcome=denied " + denied + "tenant_mismatch",
		"mcpkit.authorize " + call + " mcpkit.operation=get_note " + denied + "tenant_mismatch",
		http200,
		"mcpkit.dispatch " + call + " mcpkit.operation=get_note mcpkit.outcome=denied " + denied + "other",
		"mcpkit.authorize " + call + " mcpkit.operation=get_note " + denied + "other",
		// 7: an unregistered tool, under the fixed name.
		"mcpkit.http http.response.status_code=400 " + call + " mcp.protocol.version=" + mcpkit.ProtocolVersion,
		"mcpkit.dispatch " + call + " mcpkit.operation=unknown mcpkit.outcome=invalid " + none,
		// 8 to 10: refused before dispatch.
		"mcpkit.http http.response.status_code=401 mcp.method.name=none mcp.protocol.version=" + mcpkit.ProtocolVersion,
		"mcpkit.http http.response.status_code=401 mcp.method.name=none mcp.protocol.version=" + mcpkit.ProtocolVersion,
		"mcpkit.http http.response.status_code=421 mcp.method.name=none mcp.protocol.version=" + mcpkit.ProtocolVersion,
	}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("spans:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	// Nesting: the HTTP span is the root, a dispatch span is its child,
	// and the policy and handler spans are children of the dispatch span.
	wantParent := map[string]string{
		"mcpkit.http":      "",
		"mcpkit.dispatch":  "mcpkit.http",
		"mcpkit.authorize": "mcpkit.dispatch",
		"mcpkit.handler":   "mcpkit.dispatch",
	}
	for _, s := range spans {
		parent := ""
		if p, ok := byID[s.parent]; ok {
			parent = p.name
		}
		if parent != wantParent[s.name] {
			t.Errorf("parent of %s = %q, want %q", s.name, parent, wantParent[s.name])
		}
		if s.statusText != "" || s.events != 0 {
			t.Errorf("%s has status text %q and %d events, want neither: error text stays out of spans",
				s.name, s.statusText, s.events)
		}
	}

	if text := fmt.Sprint(got); strings.Contains(text, telemetrytest.Planted) || strings.Contains(text, "hunter2") {
		t.Errorf("a span carries caller or error text: %s", text)
	}

	// The audit sink can record the trace: each event arrives with the
	// dispatch span of its own call.
	audit.mu.Lock()
	defer audit.mu.Unlock()
	if len(audit.spans) == 0 {
		t.Fatal("no audit events were recorded")
	}
	for event, sc := range audit.spans {
		owner, ok := byID[sc.SpanID()]
		if !ok || owner.name != "mcpkit.dispatch" {
			t.Errorf("audit event %s arrived without its dispatch span", event)

			continue
		}
		if wantOutcome := event[strings.LastIndex(event, "/")+1:]; owner.attr(oteltrace.AttrOutcome) != wantOutcome {
			t.Errorf("audit event %s arrived with the span of a call that ended %q", event, owner.attr(oteltrace.AttrOutcome))
		}
	}
}

func TestNewRequiresAProvider(t *testing.T) {
	t.Parallel()

	if _, err := oteltrace.New(nil); err == nil {
		t.Error("New(nil) error = nil, want an error")
	}
	if _, err := oteltrace.New(&oteltrace.Options{}); err == nil {
		t.Error("New(no provider) error = nil, want an error")
	}
}
