package identity_test

import (
	"context"
	"testing"
	"time"

	"github.com/donaldgifford/mcpkit/identity"
	"github.com/donaldgifford/mcpkit/internal/authctx"
)

func TestFromContextWithoutPrincipal(t *testing.T) {
	t.Parallel()

	got, ok := identity.FromContext(context.Background())
	if ok {
		t.Errorf("FromContext(empty) ok = true, principal = %+v, want false", got)
	}
}

func TestFromContextReturnsACopy(t *testing.T) {
	t.Parallel()

	bound := &identity.Principal{
		Issuer:   "https://id.example.test",
		Subject:  "alice",
		Kind:     identity.KindUser,
		Scopes:   []string{"docs:read"},
		Workload: &identity.VerifiedWorkload{SPIFFEID: "spiffe://example.test/a", NotAfter: time.Unix(1, 0)},
	}
	ctx := authctx.With(context.Background(), bound)

	first, ok := identity.FromContext(ctx)
	if !ok {
		t.Fatal("FromContext(bound) ok = false, want true")
	}

	// Changing one reader's copy must not reach the next reader.
	first.Scopes[0] = "admin"
	first.Workload.SPIFFEID = "spiffe://example.test/evil"

	second, _ := identity.FromContext(ctx)
	if got := second.Scopes[0]; got != "docs:read" {
		t.Errorf("second read Scopes[0] = %q, want %q", got, "docs:read")
	}
	if got := second.Workload.SPIFFEID; got != "spiffe://example.test/a" {
		t.Errorf("second read Workload.SPIFFEID = %q, want the bound value", got)
	}
}

func TestFromContextIgnoresOtherTypes(t *testing.T) {
	t.Parallel()

	ctx := authctx.With(context.Background(), "alice")
	if got, ok := identity.FromContext(ctx); ok {
		t.Errorf("FromContext(string value) ok = true, principal = %+v, want false", got)
	}
}

func TestZeroValuesAreInvalid(t *testing.T) {
	t.Parallel()

	var kind identity.Kind
	if kind.Valid() {
		t.Error("zero Kind is valid, want invalid")
	}
	var effect identity.Effect
	if effect.Valid() {
		t.Error("zero Effect is valid, want invalid")
	}
	var decision identity.Decision
	if decision.Allowed {
		t.Error("zero Decision allows, want deny")
	}
}

func TestHasScope(t *testing.T) {
	t.Parallel()

	p := identity.Principal{Scopes: []string{"docs:read"}}
	if !p.HasScope("docs:read") {
		t.Error(`HasScope("docs:read") = false, want true`)
	}
	if p.HasScope("docs") {
		t.Error(`HasScope("docs") = true, want false: scopes match exactly`)
	}
}
