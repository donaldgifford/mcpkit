package oteltrace

import (
	"context"
	"errors"
	"net/http"
	"runtime/debug"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/donaldgifford/mcpkit"
	"github.com/donaldgifford/mcpkit/internal/bounded"
)

// ScopeName is the instrumentation scope of every span this package
// starts.
const ScopeName = "github.com/donaldgifford/mcpkit"

// Span attribute keys.
const (
	// AttrMethod is the MCP method, or "other" or "none".
	AttrMethod = attribute.Key("mcp.method.name")
	// AttrProtocol is the MCP protocol revision served.
	AttrProtocol = attribute.Key("mcp.protocol.version")
	// AttrOperation is the registered tool or template name, or "unknown".
	AttrOperation = attribute.Key("mcpkit.operation")
	// AttrOutcome is how the call ended.
	AttrOutcome = attribute.Key("mcpkit.outcome")
	// AttrEffect, AttrDecision and AttrReason describe the policy
	// decision.
	AttrEffect   = attribute.Key("mcpkit.policy.effect")
	AttrDecision = attribute.Key("mcpkit.policy.decision")
	AttrReason   = attribute.Key("mcpkit.policy.reason")
	// AttrStatus is the HTTP status code of the response.
	AttrStatus = attribute.Key("http.response.status_code")
)

// Options configures [New].
type Options struct {
	// TracerProvider creates the spans. It is required; the global
	// provider is never used.
	TracerProvider trace.TracerProvider
	// Reasons lists the decision reasons the host's own authorizer
	// returns. A reason that is neither listed here nor one of the
	// runtime's is recorded as "other".
	Reasons []string
}

// Tracer is an mcpkit.Observer that starts a span for each stage.
type Tracer struct {
	tracer  trace.Tracer
	reasons bounded.Reasons
}

var _ mcpkit.Observer = (*Tracer)(nil)

// New returns a tracer that creates spans with opts.TracerProvider.
func New(opts *Options) (*Tracer, error) {
	if opts == nil || opts.TracerProvider == nil {
		return nil, errors.New("oteltrace: a tracer provider is required")
	}

	return &Tracer{
		tracer:  opts.TracerProvider.Tracer(ScopeName, trace.WithInstrumentationVersion(moduleVersion())),
		reasons: bounded.NewReasons(opts.Reasons),
	}, nil
}

// Start implements mcpkit.Observer. The returned context carries the new
// span.
func (t *Tracer) Start(ctx context.Context, stage mcpkit.Stage) (context.Context, func(*mcpkit.StageResult)) {
	ctx, span := t.tracer.Start(ctx, "mcpkit."+string(stage), trace.WithSpanKind(trace.SpanKindInternal))

	return ctx, func(result *mcpkit.StageResult) {
		span.SetAttributes(t.attributes(stage, result)...)
		if failed(result) {
			// No description: the only text available is error text,
			// which stays out of telemetry.
			span.SetStatus(codes.Error, "")
		}
		span.End()
	}
}

func (t *Tracer) attributes(stage mcpkit.Stage, result *mcpkit.StageResult) []attribute.KeyValue {
	attrs := []attribute.KeyValue{AttrMethod.String(bounded.OrNone(result.Method))}

	switch stage {
	case mcpkit.StageHTTP:
		attrs = append(attrs,
			AttrStatus.Int(result.Status),
			AttrProtocol.String(mcpkit.ProtocolVersion),
		)
	case mcpkit.StageAuthorize:
		attrs = append(attrs, AttrOperation.String(bounded.OrNone(result.Name)))
		attrs = append(attrs, t.decision(result)...)
	case mcpkit.StageDispatch:
		attrs = append(attrs,
			AttrOperation.String(bounded.OrNone(result.Name)),
			AttrOutcome.String(bounded.OrNone(string(result.Outcome))),
		)
		attrs = append(attrs, t.decision(result)...)
	case mcpkit.StageHandler:
		attrs = append(attrs,
			AttrOperation.String(bounded.OrNone(result.Name)),
			AttrOutcome.String(bounded.OrNone(string(result.Outcome))),
		)
	}

	return attrs
}

func (t *Tracer) decision(result *mcpkit.StageResult) []attribute.KeyValue {
	return []attribute.KeyValue{
		AttrEffect.String(bounded.OrNone(string(result.Effect))),
		AttrDecision.String(bounded.OrNone(string(result.Decision))),
		// The reason is the authorizer's text until it has been mapped
		// to a known set.
		AttrReason.String(t.reasons.Label(result.Reason)),
	}
}

// failed reports whether a stage ended in a fault of the server's, as
// opposed to a refusal or a caller mistake.
func failed(result *mcpkit.StageResult) bool {
	switch result.Outcome {
	case mcpkit.OutcomeError, mcpkit.OutcomeUnavailable:
		return true
	default:
		return result.Status >= http.StatusInternalServerError
	}
}

// moduleVersion returns the version of this module in the running binary,
// or "" when it is not known, as in a test binary.
func moduleVersion() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	if info.Main.Path == ScopeName {
		return info.Main.Version
	}
	for _, dep := range info.Deps {
		if dep.Path == ScopeName {
			return dep.Version
		}
	}

	return ""
}
