package mcpkit

import (
	"context"
	"net/http"
	"sync"
)

// Stage is one part of handling a request that is timed on its own, so a
// slow request can be traced to the part that was slow.
type Stage string

// The stages, from the outside in.
const (
	// StageHTTP is a whole request to the MCP endpoint, including one
	// refused before it was dispatched.
	StageHTTP Stage = "http"
	// StageDispatch is one tool call or resource read, from the SDK
	// accepting it to its result.
	StageDispatch Stage = "dispatch"
	// StageAuthorize is the policy decision for one call.
	StageAuthorize Stage = "authorize"
	// StageHandler is the host's handler for one call.
	StageHandler Stage = "handler"
)

// Method labels for a request that names no known method.
const (
	// MethodNone means the request was refused before any method was
	// dispatched.
	MethodNone = "none"
	// MethodOther means the method is not one the runtime knows by name.
	MethodOther = "other"
)

// StageResult describes how a stage ended. Every string in it comes from a
// fixed set or from the registry, never from the caller, with one
// exception: Reason is the authorizer's, so an observer must map it to a
// set it knows before using it as a label.
type StageResult struct {
	// Method is an MCP method name, [MethodOther] or [MethodNone].
	Method string
	// Name is the registered tool or template name, or [UnknownName]. It
	// is empty for [StageHTTP].
	Name string
	// Status is the HTTP status code. It is set only for [StageHTTP].
	Status int
	// Outcome is how the call ended. It is empty for [StageHTTP] and
	// [StageAuthorize].
	Outcome Outcome
	// Effect, Decision and Reason describe the policy decision. They are
	// set for [StageAuthorize] and [StageDispatch].
	Effect   Effect
	Decision AuditDecision
	Reason   string
}

// Observer receives the runtime's measurements. The telemetry packages
// implement it for Prometheus and OpenTelemetry; a host can supply its own.
//
// An observer sees no request, header, argument, subject or error text.
// Implementations must be safe for concurrent use and must not block.
type Observer interface {
	// Start is called when a stage begins. The context it returns is the
	// one the stage runs with, which lets an implementation attach a trace
	// span that the host's handler and audit sink then see. The function
	// it returns is called once, when the stage ends.
	Start(ctx context.Context, stage Stage) (context.Context, func(*StageResult))
}

// Observers returns an observer that reports to each of observers in
// order. Nil entries are skipped.
func Observers(observers ...Observer) Observer {
	var list multiObserver
	for _, observer := range observers {
		if observer != nil {
			list = append(list, observer)
		}
	}

	return list
}

type multiObserver []Observer

func (m multiObserver) Start(ctx context.Context, stage Stage) (context.Context, func(*StageResult)) {
	ends := make([]func(*StageResult), 0, len(m))
	for _, observer := range m {
		var end func(*StageResult)
		ctx, end = observer.Start(ctx, stage)
		ends = append(ends, end)
	}

	return ctx, func(result *StageResult) {
		// Innermost first, as nested spans must end.
		for i := len(ends) - 1; i >= 0; i-- {
			ends[i](result)
		}
	}
}

// start begins a stage on the registry's observer, if it has one.
func (r *Registry) start(ctx context.Context, stage Stage) (context.Context, func(*StageResult)) {
	if r.observer == nil {
		return ctx, func(*StageResult) {}
	}

	return r.observer.Start(ctx, stage)
}

// knownMethods are the MCP methods reported by name. A method label must
// come from a fixed set, and the SDK's own filtering is not relied on.
var knownMethods = map[string]struct{}{
	MethodCallTool:             {},
	MethodReadResource:         {},
	"tools/list":               {},
	"resources/list":           {},
	"resources/templates/list": {},
	"prompts/list":             {},
	"prompts/get":              {},
	"completion/complete":      {},
	"server/discover":          {},
	"initialize":               {},
	"ping":                     {},
}

func boundedMethod(method string) string {
	if _, known := knownMethods[method]; known {
		return method
	}

	return MethodOther
}

// requestRecord carries what dispatch learns about a request back out to
// the HTTP stage, which is where the request is counted.
type requestRecord struct {
	mu     sync.Mutex
	method string
}

type requestKey struct{}

// noteMethod records the method being dispatched for the request in ctx.
func noteMethod(ctx context.Context, method string) {
	record, ok := ctx.Value(requestKey{}).(*requestRecord)
	if !ok {
		return
	}
	record.mu.Lock()
	defer record.mu.Unlock()

	record.method = boundedMethod(method)
}

// observeHTTP reports each request to the observer. It wraps every check,
// so refusals are counted too.
func (r *Registry) observeHTTP(next http.Handler) http.Handler {
	if r.observer == nil {
		return next
	}

	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		record := &requestRecord{method: MethodNone}
		ctx := context.WithValue(req.Context(), requestKey{}, record)
		ctx, end := r.observer.Start(ctx, StageHTTP)
		recorder := &statusRecorder{ResponseWriter: w}

		next.ServeHTTP(recorder, req.WithContext(ctx))

		record.mu.Lock()
		method := record.method
		record.mu.Unlock()
		end(&StageResult{Method: method, Status: recorder.code()})
	})
}

// statusRecorder remembers the status code a handler wrote.
type statusRecorder struct {
	http.ResponseWriter

	mu     sync.Mutex
	status int
}

func (s *statusRecorder) WriteHeader(status int) {
	s.mu.Lock()
	if s.status == 0 {
		s.status = status
	}
	s.mu.Unlock()

	s.ResponseWriter.WriteHeader(status)
}

func (s *statusRecorder) Write(p []byte) (int, error) {
	s.mu.Lock()
	if s.status == 0 {
		s.status = http.StatusOK
	}
	s.mu.Unlock()

	return s.ResponseWriter.Write(p)
}

// Unwrap lets http.ResponseController reach the real writer, which the
// SDK needs to flush a streamed response.
func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }

func (s *statusRecorder) code() int {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.status == 0 {
		// A handler that writes nothing has sent an empty 200.
		return http.StatusOK
	}

	return s.status
}
