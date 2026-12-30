package mcpkit_test

import (
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/donaldgifford/mcpkit"
	"github.com/donaldgifford/mcpkit/identity"
)

// refuse is a limiter that turns every request away.
func refuse(retryAfter time.Duration) mcpkit.Limiter {
	return mcpkit.LimiterFunc(func(*http.Request) (bool, time.Duration) { return false, retryAfter })
}

func TestPreAuthLimiterRunsBeforeTheProtector(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		retryAfter     time.Duration
		wantRetryAfter string
	}{
		{name: "rounds the wait up to whole seconds", retryAfter: 1500 * time.Millisecond, wantRetryAfter: "2"},
		{name: "a short wait is still one second", retryAfter: time.Millisecond, wantRetryAfter: "1"},
		{name: "no wait known", retryAfter: 0, wantRetryAfter: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var verified atomic.Bool
			opts := &harnessOptions{
				preAuth: refuse(tt.retryAfter),
				protector: fakeProtector{pick: func(*http.Request) *identity.Principal {
					verified.Store(true)

					return alice()
				}},
			}
			registry, audit := newRegistry(t, opts)
			h := serve(t, registry, audit, opts)

			status, header := h.doHeader(t, http.MethodPost, listBody, nil)
			if status != http.StatusTooManyRequests {
				t.Errorf("status = %d, want 429", status)
			}
			if got := header.Get("Retry-After"); got != tt.wantRetryAfter {
				t.Errorf("Retry-After = %q, want %q", got, tt.wantRetryAfter)
			}
			if verified.Load() {
				t.Error("the protector ran for a request the pre-authentication limiter refused")
			}
		})
	}
}

func TestHostCheckRunsBeforeTheLimiter(t *testing.T) {
	t.Parallel()

	var asked atomic.Int64
	opts := &harnessOptions{preAuth: mcpkit.LimiterFunc(func(*http.Request) (bool, time.Duration) {
		asked.Add(1)

		return true, 0
	})}
	registry, audit := newRegistry(t, opts)
	h := serve(t, registry, audit, opts)

	if got := h.do(t, http.MethodPost, listBody, func(r *http.Request) { r.Host = "other.example.test" }); got != http.StatusMisdirectedRequest {
		t.Errorf("status = %d, want 421", got)
	}
	if got := asked.Load(); got != 0 {
		t.Errorf("limiter calls for a misdirected request = %d, want 0", got)
	}
	if got := h.do(t, http.MethodPost, listBody, nil); got != http.StatusOK {
		t.Errorf("status = %d, want 200", got)
	}
	if got := asked.Load(); got != 1 {
		t.Errorf("limiter calls = %d, want 1", got)
	}
}

// TestPrincipalLimiterChargesTheVerifiedCaller checks that the budget is
// keyed by the principal the protector verified, and that a refused call
// is never dispatched.
func TestPrincipalLimiterChargesTheVerifiedCaller(t *testing.T) {
	t.Parallel()

	mallory := alice()
	mallory.Subject = "mallory"

	// Mallory's budget is spent; everyone else has allowance.
	budget := mcpkit.LimiterFunc(func(r *http.Request) (bool, time.Duration) {
		principal, ok := identity.FromContext(r.Context())
		if !ok {
			return false, 0
		}

		return principal.Subject != "mallory", 30 * time.Second
	})
	opts := &harnessOptions{
		perPrincipal: budget,
		protector:    byCaller(map[string]*identity.Principal{"mallory": mallory}),
	}
	registry, audit := newRegistry(t, opts)
	calls := countingTool(t, registry, nil)
	h := serve(t, registry, audit, opts)

	status, header := h.doHeader(t, http.MethodPost, noteCallBody, func(r *http.Request) {
		r.Header.Set(callerHeader, "mallory")
		r.Header.Set("Mcp-Method", "tools/call")
		r.Header.Set("Mcp-Name", "get_note")
	})
	if status != http.StatusTooManyRequests || header.Get("Retry-After") != "30" {
		t.Errorf("mallory: status = %d, Retry-After = %q; want 429 and 30", status, header.Get("Retry-After"))
	}
	if got := calls.Load(); got != 0 {
		t.Errorf("handler calls after a refused request = %d, want 0", got)
	}
	if events := audit.all(); len(events) != 0 {
		t.Errorf("audit events after a refused request = %+v, want none", events)
	}

	result := callNote(t, h.connect(t), map[string]any{"id": "n1"})
	if result.IsError {
		t.Errorf("alice: CallTool() is an error result: %s", resultText(t, result))
	}
	if got := calls.Load(); got != 1 {
		t.Errorf("handler calls = %d, want 1", got)
	}
}
