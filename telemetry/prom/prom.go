package prom

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/donaldgifford/mcpkit"
	"github.com/donaldgifford/mcpkit/internal/bounded"
	"github.com/donaldgifford/mcpkit/oauth/resource"
)

// Request outcomes, the values of the outcome label on
// mcpkit_requests_total. They are classes of HTTP status.
const (
	RequestOK           = "ok"
	RequestUnauthorized = "unauthorized"
	RequestForbidden    = "forbidden"
	RequestMisdirected  = "misdirected"
	RequestTooLarge     = "too_large"
	RequestRateLimited  = "rate_limited"
	RequestClientError  = "client_error"
	RequestServerError  = "server_error"
)

const labelOutcome = "outcome"

// Options configures [New].
type Options struct {
	// Registerer receives the collectors. It is required.
	Registerer prometheus.Registerer
	// Reasons lists the decision reasons the host's own authorizer
	// returns. A reason that is neither listed here nor one of the
	// runtime's is reported as "other", which keeps the label bounded.
	Reasons []string
	// DurationBuckets are the histogram buckets, in seconds, for tool
	// durations. They default to prometheus.DefBuckets.
	DurationBuckets []float64
}

// Metrics is an mcpkit.Observer and a resource.Observer that records:
//
//   - mcpkit_requests_total{method, outcome}: requests to the MCP
//     endpoint, including those refused before dispatch.
//   - mcpkit_tool_duration_seconds{tool, outcome}: time from a tool call
//     being accepted to its result.
//   - mcpkit_policy_decisions_total{effect, decision, reason}: policy
//     decisions, whoever made them.
//   - mcpkit_token_verifications_total{issuer, outcome}: credential
//     checks, by configured issuer alias.
type Metrics struct {
	requests      *prometheus.CounterVec
	toolDuration  *prometheus.HistogramVec
	decisions     *prometheus.CounterVec
	verifications *prometheus.CounterVec
	reasons       bounded.Reasons
	now           func() time.Time
}

var (
	_ mcpkit.Observer   = (*Metrics)(nil)
	_ resource.Observer = (*Metrics)(nil)
)

// New creates the collectors and registers them on opts.Registerer. It
// fails if any is already registered there, which happens when New is
// called twice with one registerer: share one [Metrics] between resources
// instead.
func New(opts *Options) (*Metrics, error) {
	if opts == nil || opts.Registerer == nil {
		return nil, errors.New("prom: a registerer is required")
	}
	buckets := opts.DurationBuckets
	if len(buckets) == 0 {
		buckets = prometheus.DefBuckets
	}

	m := &Metrics{
		requests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "mcpkit_requests_total",
			Help: "Requests to the MCP endpoint, by MCP method and outcome.",
		}, []string{"method", labelOutcome}),
		toolDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "mcpkit_tool_duration_seconds",
			Help:    "Time to serve a tool call, by registered tool and outcome.",
			Buckets: buckets,
		}, []string{"tool", labelOutcome}),
		decisions: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "mcpkit_policy_decisions_total",
			Help: "Policy decisions, by effect, decision and reason.",
		}, []string{"effect", "decision", "reason"}),
		verifications: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "mcpkit_token_verifications_total",
			Help: "Credential checks, by issuer alias and outcome.",
		}, []string{"issuer", labelOutcome}),
		reasons: bounded.NewReasons(opts.Reasons),
		now:     time.Now,
	}
	for _, collector := range []prometheus.Collector{m.requests, m.toolDuration, m.decisions, m.verifications} {
		if err := opts.Registerer.Register(collector); err != nil {
			return nil, fmt.Errorf("prom: register collector: %w", err)
		}
	}

	return m, nil
}

// Start implements mcpkit.Observer. It adds nothing to the context.
func (m *Metrics) Start(ctx context.Context, stage mcpkit.Stage) (context.Context, func(*mcpkit.StageResult)) {
	switch stage {
	case mcpkit.StageHTTP:
		return ctx, func(result *mcpkit.StageResult) {
			m.requests.WithLabelValues(bounded.OrNone(result.Method), requestOutcome(result.Status)).Inc()
		}
	case mcpkit.StageDispatch:
		started := m.now()

		return ctx, func(result *mcpkit.StageResult) {
			if result.Method != mcpkit.MethodCallTool {
				return
			}
			m.toolDuration.
				WithLabelValues(bounded.OrNone(result.Name), bounded.OrNone(string(result.Outcome))).
				Observe(m.now().Sub(started).Seconds())
		}
	case mcpkit.StageAuthorize:
		return ctx, func(result *mcpkit.StageResult) {
			m.decisions.WithLabelValues(
				bounded.OrNone(string(result.Effect)),
				bounded.OrNone(string(result.Decision)),
				m.reasons.Label(result.Reason),
			).Inc()
		}
	default:
		return ctx, func(*mcpkit.StageResult) {}
	}
}

// TokenVerified implements resource.Observer.
func (m *Metrics) TokenVerified(_ context.Context, issuer string, outcome resource.Outcome) {
	m.verifications.WithLabelValues(bounded.OrNone(issuer), bounded.OrNone(string(outcome))).Inc()
}

// requestOutcome maps an HTTP status to the outcome label.
func requestOutcome(status int) string {
	switch {
	case status == http.StatusUnauthorized:
		return RequestUnauthorized
	case status == http.StatusForbidden:
		return RequestForbidden
	case status == http.StatusMisdirectedRequest:
		return RequestMisdirected
	case status == http.StatusRequestEntityTooLarge:
		return RequestTooLarge
	case status == http.StatusTooManyRequests:
		return RequestRateLimited
	case status >= http.StatusInternalServerError:
		return RequestServerError
	case status >= http.StatusBadRequest:
		return RequestClientError
	default:
		return RequestOK
	}
}
