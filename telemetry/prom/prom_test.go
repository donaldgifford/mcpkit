package prom_test

import (
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/donaldgifford/mcpkit/internal/telemetrytest"
	"github.com/donaldgifford/mcpkit/telemetry/prom"
)

// samples gathers every series as "name{label=value,...}" with its counter
// value or histogram sample count.
func samples(t *testing.T, registry *prometheus.Registry) map[string]float64 {
	t.Helper()

	families, err := registry.Gather()
	if err != nil {
		t.Fatalf("Gather() error = %v", err)
	}
	out := make(map[string]float64)
	for _, family := range families {
		for _, metric := range family.GetMetric() {
			labels := make([]string, 0, len(metric.GetLabel()))
			for _, label := range metric.GetLabel() {
				labels = append(labels, label.GetName()+"="+label.GetValue())
			}
			sort.Strings(labels)
			key := family.GetName() + "{" + strings.Join(labels, ",") + "}"
			if histogram := metric.GetHistogram(); histogram != nil {
				out[key] = float64(histogram.GetSampleCount())
			} else {
				out[key] = metric.GetCounter().GetValue()
			}
		}
	}

	return out
}

func TestMetricsForTheScenario(t *testing.T) {
	t.Parallel()

	registry := prometheus.NewRegistry()
	metrics, err := prom.New(&prom.Options{Registerer: registry, Reasons: []string{telemetrytest.HostReason}})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	telemetrytest.Run(t, &telemetrytest.Options{Observer: metrics, Checks: metrics})

	want := map[string]float64{
		// Seven requests were dispatched as tool calls. Six were answered
		// 200, tool errors included; the unregistered tool was a 400.
		"mcpkit_requests_total{method=tools/call,outcome=ok}":           6,
		"mcpkit_requests_total{method=tools/call,outcome=client_error}": 1,
		// Three were refused before any method was dispatched.
		"mcpkit_requests_total{method=none,outcome=unauthorized}": 2,
		"mcpkit_requests_total{method=none,outcome=misdirected}":  1,

		"mcpkit_tool_duration_seconds{outcome=ok,tool=get_note}":          1,
		"mcpkit_tool_duration_seconds{outcome=error,tool=get_note}":       1,
		"mcpkit_tool_duration_seconds{outcome=unavailable,tool=get_note}": 1,
		"mcpkit_tool_duration_seconds{outcome=denied,tool=purge_notes}":   1,
		"mcpkit_tool_duration_seconds{outcome=denied,tool=get_note}":      2,
		"mcpkit_tool_duration_seconds{outcome=invalid,tool=unknown}":      1,

		"mcpkit_policy_decisions_total{decision=allow,effect=read,reason=scope_grant}":    3,
		"mcpkit_policy_decisions_total{decision=deny,effect=read,reason=no_grant}":        1,
		"mcpkit_policy_decisions_total{decision=deny,effect=read,reason=tenant_mismatch}": 1,
		// The free-text reason.
		"mcpkit_policy_decisions_total{decision=deny,effect=read,reason=other}": 1,

		// The request for another host never reached verification.
		"mcpkit_token_verifications_total{issuer=lab,outcome=ok}":          7,
		"mcpkit_token_verifications_total{issuer=lab,outcome=expired}":     1,
		"mcpkit_token_verifications_total{issuer=unknown,outcome=missing}": 1,
	}

	// A request is counted just after its response is sent, so the last
	// count can trail the last response.
	var got map[string]float64
	deadline := time.Now().Add(10 * time.Second)
	for {
		got = samples(t, registry)
		if maps.Equal(got, want) || time.Now().After(deadline) {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	if !maps.Equal(got, want) {
		keys := slices.Sorted(maps.Keys(got))
		for key := range want {
			if !slices.Contains(keys, key) {
				keys = append(keys, key)
			}
		}
		sort.Strings(keys)
		for _, key := range keys {
			if got[key] != want[key] {
				t.Errorf("%s = %v, want %v", key, got[key], want[key])
			}
		}
	}

	if text := fmt.Sprint(got); strings.Contains(text, telemetrytest.Planted) || strings.Contains(text, "hunter2") {
		t.Errorf("a label carries caller or error text: %s", text)
	}
}

func TestNewRegistersOnlyOnTheGivenRegisterer(t *testing.T) {
	t.Parallel()

	if _, err := prom.New(nil); err == nil {
		t.Error("New(nil) error = nil, want an error")
	}
	if _, err := prom.New(&prom.Options{}); err == nil {
		t.Error("New(no registerer) error = nil, want an error")
	}

	registry := prometheus.NewRegistry()
	if _, err := prom.New(&prom.Options{Registerer: registry}); err != nil {
		t.Fatalf("New() error = %v", err)
	}
	if _, err := prom.New(&prom.Options{Registerer: registry}); err == nil {
		t.Error("second New() on one registerer error = nil, want an error")
	}

	families, err := prometheus.DefaultGatherer.Gather()
	if err != nil {
		t.Fatalf("default Gather() error = %v", err)
	}
	for _, family := range families {
		if strings.HasPrefix(family.GetName(), "mcpkit_") {
			t.Errorf("%s is registered on the default registerer", family.GetName())
		}
	}
}
