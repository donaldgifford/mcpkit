package mcpkit_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/donaldgifford/mcpkit"
	"github.com/donaldgifford/mcpkit/identity"
)

// ended is one finished stage.
type ended struct {
	stage  mcpkit.Stage
	result mcpkit.StageResult
}

type stageKey struct{}

// stageLog is an Observer that keeps every finished stage and marks each
// stage's context with the stages it is nested in.
type stageLog struct {
	mu     sync.Mutex
	stages []ended
}

func (l *stageLog) Start(ctx context.Context, stage mcpkit.Stage) (context.Context, func(*mcpkit.StageResult)) {
	path, _ := ctx.Value(stageKey{}).(string)
	ctx = context.WithValue(ctx, stageKey{}, path+"/"+string(stage))

	return ctx, func(result *mcpkit.StageResult) {
		l.mu.Lock()
		defer l.mu.Unlock()

		l.stages = append(l.stages, ended{stage: stage, result: *result})
	}
}

// wait returns the finished stages once the HTTP stage, which ends last,
// has been recorded n times.
func (l *stageLog) wait(t *testing.T, n int) []ended {
	t.Helper()

	deadline := time.Now().Add(10 * time.Second)
	for {
		l.mu.Lock()
		stages := slices.Clone(l.stages)
		l.mu.Unlock()

		done := 0
		for _, s := range stages {
			if s.stage == mcpkit.StageHTTP {
				done++
			}
		}
		if done >= n {
			return stages
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %d HTTP stages, have %d", n, done)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// only returns the single finished stage of one kind for one method.
func only(t *testing.T, stages []ended, stage mcpkit.Stage, method string) mcpkit.StageResult {
	t.Helper()

	var found []mcpkit.StageResult
	for _, s := range stages {
		if s.stage == stage && s.result.Method == method {
			found = append(found, s.result)
		}
	}
	if len(found) != 1 {
		t.Fatalf("%s stages for %s = %d, want 1: %+v", stage, method, len(found), stages)
	}

	return found[0]
}

// contextAudit is an AuditSink that keeps the stage path of the context
// each event arrived with.
type contextAudit struct {
	mu    sync.Mutex
	paths []string
}

func (c *contextAudit) Record(ctx context.Context, _ *mcpkit.AuditEvent) {
	path, _ := ctx.Value(stageKey{}).(string)

	c.mu.Lock()
	defer c.mu.Unlock()

	c.paths = append(c.paths, path)
}

func TestObserverSeesEachStageOfACall(t *testing.T) {
	t.Parallel()

	log := &stageLog{}
	sink := &contextAudit{}
	registry, err := mcpkit.NewRegistry(&mcpkit.RegistryOptions{
		Name:        "observed",
		Permissions: []string{permissionRead},
		Authorizer:  mcpkit.NewScopeAuthorizer(defaultGrants()),
		Audit:       sink,
		Observer:    log,
	})
	if err != nil {
		t.Fatalf("NewRegistry() error = %v", err)
	}
	var handlerPath string
	err = mcpkit.AddTool(registry, validTool(), func(ctx context.Context, _ noteInput) (noteOutput, error) {
		handlerPath, _ = ctx.Value(stageKey{}).(string)

		return noteOutput{Text: "hello"}, nil
	})
	if err != nil {
		t.Fatalf("AddTool() error = %v", err)
	}
	h := serve(t, registry, &auditLog{}, &harnessOptions{})

	if got := h.do(t, http.MethodPost, noteCallBody, func(r *http.Request) {
		r.Header.Set("Mcp-Method", "tools/call")
		r.Header.Set("Mcp-Name", "get_note")
	}); got != http.StatusOK {
		t.Fatalf("status = %d, want 200", got)
	}
	stages := log.wait(t, 1)

	order := make([]mcpkit.Stage, 0, len(stages))
	for _, s := range stages {
		order = append(order, s.stage)
	}
	wantOrder := []mcpkit.Stage{mcpkit.StageAuthorize, mcpkit.StageHandler, mcpkit.StageDispatch, mcpkit.StageHTTP}
	if !slices.Equal(order, wantOrder) {
		t.Fatalf("stages ended in order %v, want %v", order, wantOrder)
	}

	want := map[mcpkit.Stage]mcpkit.StageResult{
		mcpkit.StageAuthorize: {
			Method: mcpkit.MethodCallTool, Name: "get_note",
			Effect: mcpkit.EffectRead, Decision: mcpkit.DecisionAllow, Reason: mcpkit.ReasonScopeGrant,
		},
		mcpkit.StageHandler: {Method: mcpkit.MethodCallTool, Name: "get_note", Outcome: mcpkit.OutcomeOK},
		mcpkit.StageDispatch: {
			Method: mcpkit.MethodCallTool, Name: "get_note", Outcome: mcpkit.OutcomeOK,
			Effect: mcpkit.EffectRead, Decision: mcpkit.DecisionAllow, Reason: mcpkit.ReasonScopeGrant,
		},
		mcpkit.StageHTTP: {Method: mcpkit.MethodCallTool, Status: http.StatusOK},
	}
	for _, s := range stages {
		if s.result != want[s.stage] {
			t.Errorf("%s result = %+v, want %+v", s.stage, s.result, want[s.stage])
		}
	}

	// The handler runs inside the handler stage, and the audit sink inside
	// the dispatch stage, so both see a span the observer attached.
	if want := "/http/dispatch/handler"; handlerPath != want {
		t.Errorf("handler context stage path = %q, want %q", handlerPath, want)
	}
	sink.mu.Lock()
	defer sink.mu.Unlock()
	if want := []string{"/http/dispatch"}; !slices.Equal(sink.paths, want) {
		t.Errorf("audit context stage paths = %q, want %q", sink.paths, want)
	}
}

// TestObserverLabelsAreBounded sends caller-chosen text everywhere a label
// could pick it up and checks that none arrives.
func TestObserverLabelsAreBounded(t *testing.T) {
	t.Parallel()

	const planted = "PLANTED-BY-CALLER"

	mallory := alice()
	mallory.Subject = planted + "-subject"
	mallory.Scopes = nil
	log := &stageLog{}
	opts := &harnessOptions{observer: log, protector: byCaller(map[string]*identity.Principal{"mallory": mallory})}
	registry, audit := newRegistry(t, opts)
	countingTool(t, registry, errors.New(planted+"-error"))
	h := serve(t, registry, audit, opts)

	requests := 0
	raw := func(body string, change func(*http.Request)) {
		t.Helper()
		h.do(t, http.MethodPost, body, change)
		requests++
	}
	// A method name nobody registered.
	raw(listBody, func(r *http.Request) { r.Header.Set("Mcp-Method", planted+"/method") })
	// A request refused before dispatch, for the wrong host.
	raw(listBody, func(r *http.Request) { r.Host = planted + ".example.test" })
	// A tool name nobody registered, a denied call and a failing one.
	session := h.connect(t)
	if _, err := session.CallTool(t.Context(), &sdk.CallToolParams{Name: planted + "_tool"}); err == nil {
		t.Error("CallTool(unknown) error = nil, want a protocol error")
	}
	callNote(t, session, map[string]any{"id": planted + "-argument"})
	callNote(t, h.connectAs(t, "mallory"), map[string]any{"id": "n1"})

	// What replaced it. A stage ends just after its response is sent, so
	// the last ones may still be arriving.
	checks := []struct {
		what  string
		stage mcpkit.Stage
		match func(*mcpkit.StageResult) bool
	}{
		{"a misdirected request counted with no method", mcpkit.StageHTTP, func(r *mcpkit.StageResult) bool {
			return r.Method == mcpkit.MethodNone && r.Status == http.StatusMisdirectedRequest
		}},
		{"an unknown tool under the fixed name", mcpkit.StageDispatch, func(r *mcpkit.StageResult) bool {
			return r.Name == mcpkit.UnknownName && r.Outcome == mcpkit.OutcomeInvalid
		}},
		{"a handler failure", mcpkit.StageHandler, func(r *mcpkit.StageResult) bool {
			return r.Name == "get_note" && r.Outcome == mcpkit.OutcomeError
		}},
		{"a denial with its reason", mcpkit.StageAuthorize, func(r *mcpkit.StageResult) bool {
			return r.Decision == mcpkit.DecisionDeny && r.Reason == mcpkit.ReasonNoGrant
		}},
	}
	var stages []ended
	for _, check := range checks {
		deadline := time.Now().Add(10 * time.Second)
		for {
			stages = log.wait(t, requests)
			if slices.ContainsFunc(stages, func(s ended) bool { return s.stage == check.stage && check.match(&s.result) }) {
				break
			}
			if time.Now().After(deadline) {
				t.Errorf("no %s stage shows %s: %+v", check.stage, check.what, stages)

				break
			}
			time.Sleep(2 * time.Millisecond)
		}
	}

	if text := fmt.Sprintf("%+v", stages); strings.Contains(text, planted) {
		t.Errorf("a stage result carries caller text: %s", text)
	}
	for _, s := range stages {
		if s.stage == mcpkit.StageHTTP && !slices.Contains(
			[]string{mcpkit.MethodNone, mcpkit.MethodOther, mcpkit.MethodCallTool, "tools/list", "server/discover", "initialize"},
			s.result.Method) {
			t.Errorf("HTTP stage method = %q, want one of the fixed labels", s.result.Method)
		}
	}
}

func TestObserversReportsToEach(t *testing.T) {
	t.Parallel()

	first, second := &stageLog{}, &stageLog{}
	opts := &harnessOptions{observer: mcpkit.Observers(first, nil, second)}
	registry, audit := newRegistry(t, opts)
	countingTool(t, registry, nil)
	h := serve(t, registry, audit, opts)

	h.do(t, http.MethodPost, listBody, nil)

	for name, log := range map[string]*stageLog{"first": first, "second": second} {
		stages := log.wait(t, 1)
		if got := only(t, stages, mcpkit.StageHTTP, "tools/list"); got.Status != http.StatusOK {
			t.Errorf("%s observer: HTTP stage = %+v, want status 200", name, got)
		}
	}
}
