package resource_test

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/donaldgifford/mcpkit/mcptest"
	"github.com/donaldgifford/mcpkit/oauth/resource"
)

// check is one observed credential check.
type check struct {
	issuer  string
	outcome resource.Outcome
}

// checkLog is an Observer that keeps every check.
type checkLog struct {
	mu     sync.Mutex
	checks []check
}

func (l *checkLog) TokenVerified(_ context.Context, issuer string, outcome resource.Outcome) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.checks = append(l.checks, check{issuer: issuer, outcome: outcome})
}

func (l *checkLog) all() []check {
	l.mu.Lock()
	defer l.mu.Unlock()

	return append([]check(nil), l.checks...)
}

func TestCredentialChecksAreObserved(t *testing.T) {
	t.Parallel()

	// The issuer a forged token claims is the caller's text. It must not
	// become a label.
	const planted = "https://evil.example.test/PLANTED-ISSUER"

	tests := []struct {
		name string
		// token returns the credential to present; empty means none.
		token func(t *testing.T, w *world) string
		want  check
	}{
		{
			name: "accepted",
			token: func(t *testing.T, w *world) string {
				t.Helper()

				return w.docsToken(t, nil)
			},
			want: check{issuer: "lab", outcome: resource.OutcomeOK},
		},
		{
			name:  "no token",
			token: func(*testing.T, *world) string { return "" },
			want:  check{issuer: resource.UnknownIssuer, outcome: resource.OutcomeMissing},
		},
		{
			name:  "not a token",
			token: func(*testing.T, *world) string { return "not-a-jwt" },
			want:  check{issuer: resource.UnknownIssuer, outcome: resource.OutcomeInvalid},
		},
		{
			name: "issuer that is not configured",
			token: func(t *testing.T, w *world) string {
				t.Helper()

				return w.docsToken(t, func(s *mcptest.TokenSpec) { s.Issuer = planted })
			},
			want: check{issuer: resource.UnknownIssuer, outcome: resource.OutcomeUnknownIssuer},
		},
		{
			name: "expired",
			token: func(t *testing.T, w *world) string {
				t.Helper()

				return w.docsToken(t, func(s *mcptest.TokenSpec) { s.TTL = -time.Minute })
			},
			want: check{issuer: "lab", outcome: resource.OutcomeExpired},
		},
		{
			name: "audience for the other resource",
			token: func(t *testing.T, w *world) string {
				t.Helper()

				return w.docsToken(t, func(s *mcptest.TokenSpec) { s.Audience = []string{guardianURL} })
			},
			want: check{issuer: "lab", outcome: resource.OutcomeInvalid},
		},
		{
			name: "ID token",
			token: func(t *testing.T, w *world) string {
				t.Helper()

				return w.issuer.IDToken(t, &mcptest.TokenSpec{
					Subject: "alice", ClientID: "agent-app", Audience: []string{docsURL}, Scopes: []string{"docs:read"},
				})
			},
			want: check{issuer: "lab", outcome: resource.OutcomeInvalid},
		},
		{
			name: "missing the required scope",
			token: func(t *testing.T, w *world) string {
				t.Helper()

				return w.docsToken(t, func(s *mcptest.TokenSpec) { s.Scopes = []string{"profile:read"} })
			},
			want: check{issuer: "lab", outcome: resource.OutcomeInsufficientScope},
		},
		{
			name: "issuer keys cannot be fetched",
			token: func(t *testing.T, w *world) string {
				t.Helper()
				w.issuer.FailJWKS(true)

				return w.docsToken(t, nil)
			},
			want: check{issuer: "lab", outcome: resource.OutcomeKeysUnavailable},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)

			call(t, w.docs, tt.token(t, w))

			got := w.checks.all()
			if len(got) != 1 || got[0] != tt.want {
				t.Errorf("observed checks = %+v, want exactly %+v", got, tt.want)
			}
			if strings.Contains(fmt.Sprintf("%+v", got), "PLANTED") {
				t.Errorf("observed checks carry the issuer the token claimed: %+v", got)
			}
		})
	}
}
