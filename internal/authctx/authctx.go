// Package authctx owns the context key under which the verified principal
// is stored. Keeping the key here, unexported and internal, means no code
// outside this module can read or replace the value except through the
// identity package.
package authctx

import "context"

type key struct{}

// With returns a copy of ctx carrying value as the verified principal.
func With(ctx context.Context, value any) context.Context {
	return context.WithValue(ctx, key{}, value)
}

// Value returns what With stored in ctx, or nil.
func Value(ctx context.Context) any {
	return ctx.Value(key{})
}
