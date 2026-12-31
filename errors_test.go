package mcpkit_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/donaldgifford/mcpkit"
)

func TestTypedToolErrors(t *testing.T) {
	t.Parallel()

	withReference := func(message string) func(string) string {
		return func(id string) string { return message + " (reference " + id + ")" }
	}
	plain := func(message string) func(string) string {
		return func(string) string { return message }
	}

	tests := []struct {
		name        string
		err         error
		wantText    func(eventID string) string
		wantOutcome mcpkit.Outcome
	}{
		{
			name:        "invalid with a message",
			err:         mcpkit.Invalid("the sort field is not one of: title, updated"),
			wantText:    plain("the sort field is not one of: title, updated"),
			wantOutcome: mcpkit.OutcomeInvalid,
		},
		{
			name:        "invalid without a message",
			err:         &mcpkit.Error{Kind: mcpkit.KindInvalid, Err: errors.New(secret)},
			wantText:    plain("invalid request"),
			wantOutcome: mcpkit.OutcomeInvalid,
		},
		{
			name:        "unavailable with a message",
			err:         mcpkit.Unavailable("search is unavailable", errors.New(secret)),
			wantText:    withReference("search is unavailable"),
			wantOutcome: mcpkit.OutcomeUnavailable,
		},
		{
			name:        "unavailable without a message",
			err:         mcpkit.Unavailable("", errors.New(secret)),
			wantText:    withReference("temporarily unavailable"),
			wantOutcome: mcpkit.OutcomeUnavailable,
		},
		{
			name:        "wrapped by the handler",
			err:         fmt.Errorf("search index: %w", mcpkit.Unavailable("search is unavailable", errors.New(secret))),
			wantText:    withReference("search is unavailable"),
			wantOutcome: mcpkit.OutcomeUnavailable,
		},
		{
			name:        "not found with a cause",
			err:         mcpkit.NotFound(errors.New(secret)),
			wantText:    plain("not found"),
			wantOutcome: mcpkit.OutcomeNotFound,
		},
		{
			// A hidden object must read exactly like a missing one, so a
			// message on a not-found error is never sent.
			name:        "not found with a message",
			err:         &mcpkit.Error{Kind: mcpkit.KindNotFound, Message: "the note exists in another tenant"},
			wantText:    plain("not found"),
			wantOutcome: mcpkit.OutcomeNotFound,
		},
		{
			name:        "a kind the runtime does not define",
			err:         &mcpkit.Error{Kind: "quota", Message: secret},
			wantText:    withReference("the request could not be completed"),
			wantOutcome: mcpkit.OutcomeError,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			registry, audit := newRegistry(t, &harnessOptions{})
			countingTool(t, registry, tt.err)
			h := serve(t, registry, audit, &harnessOptions{})

			result := callNote(t, h.connect(t), map[string]any{"id": "n1"})
			event := audit.only(t)

			if !result.IsError {
				t.Fatal("CallTool() is not an error result")
			}
			if got, want := resultText(t, result), tt.wantText(event.ID); got != want {
				t.Errorf("CallTool() text = %q, want %q", got, want)
			}
			if strings.Contains(resultText(t, result), "hunter2") {
				t.Errorf("CallTool() text carries the cause: %q", resultText(t, result))
			}
			if event.Outcome != tt.wantOutcome {
				t.Errorf("audit outcome = %q, want %q", event.Outcome, tt.wantOutcome)
			}
		})
	}
}

func TestNotFoundErrorMatchesTheSentinel(t *testing.T) {
	t.Parallel()

	cause := errors.New("row not visible")
	err := mcpkit.NotFound(cause)
	if !errors.Is(err, mcpkit.ErrNotFound) {
		t.Error("errors.Is(NotFound(cause), ErrNotFound) = false, want true")
	}
	if !errors.Is(err, cause) {
		t.Error("errors.Is(NotFound(cause), cause) = false, want true")
	}
	if errors.Is(mcpkit.Invalid("bad"), mcpkit.ErrNotFound) {
		t.Error("errors.Is(Invalid(...), ErrNotFound) = true, want false")
	}
	if got, want := mcpkit.Unavailable("search is unavailable", cause).Error(), "unavailable: search is unavailable: row not visible"; got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
}

// TestTypedResourceErrors checks the two failures a resource handler can
// choose to distinguish from not found, and that not found stays the
// default.
func TestTypedResourceErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		err         error
		wantCode    int64
		wantMessage func(eventID, uri string) string
		wantOutcome mcpkit.Outcome
	}{
		{
			name:        "invalid",
			err:         mcpkit.Invalid("the revision must be a number"),
			wantCode:    jsonrpc.CodeInvalidParams,
			wantMessage: func(string, string) string { return "the revision must be a number" },
			wantOutcome: mcpkit.OutcomeInvalid,
		},
		{
			name:     "unavailable",
			err:      mcpkit.Unavailable("the document store is unavailable", errors.New(secret)),
			wantCode: jsonrpc.CodeInternalError,
			wantMessage: func(id, _ string) string {
				return "the document store is unavailable (reference " + id + ")"
			},
			wantOutcome: mcpkit.OutcomeUnavailable,
		},
		{
			name: "not found with a cause",
			err:  mcpkit.NotFound(errors.New(secret)),
			wantMessage: func(_, uri string) string {
				var wire *jsonrpc.Error
				errors.As(sdk.ResourceNotFoundError(uri), &wire)

				return wire.Message
			},
			wantCode: func() int64 {
				var wire *jsonrpc.Error
				errors.As(sdk.ResourceNotFoundError("notes://n1"), &wire)

				return wire.Code
			}(),
			wantOutcome: mcpkit.OutcomeNotFound,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h, _ := resourceRegistry(t, &harnessOptions{}, func(context.Context, string) ([]mcpkit.ResourceContent, error) {
				return nil, tt.err
			})

			const uri = "notes://n1"
			_, err := h.connect(t).ReadResource(t.Context(), &sdk.ReadResourceParams{URI: uri})
			var wire *jsonrpc.Error
			if !errors.As(err, &wire) {
				t.Fatalf("ReadResource() error = %v (%T), want a *jsonrpc.Error", err, err)
			}
			event := h.audit.only(t)
			if want := tt.wantMessage(event.ID, uri); wire.Code != tt.wantCode || wire.Message != want {
				t.Errorf("ReadResource() error = {%d, %q}, want {%d, %q}", wire.Code, wire.Message, tt.wantCode, want)
			}
			if strings.Contains(err.Error(), "hunter2") {
				t.Errorf("ReadResource() error carries the cause: %v", err)
			}
			if event.Outcome != tt.wantOutcome {
				t.Errorf("audit outcome = %q, want %q", event.Outcome, tt.wantOutcome)
			}
		})
	}
}
