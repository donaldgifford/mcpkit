package mcpkit_test

import (
	"context"
	"testing"

	"github.com/donaldgifford/mcpkit"
)

// pageOutput is a tool output whose readable form is not its JSON.
type pageOutput struct {
	Title    string `json:"title"`
	Markdown string `json:"markdown"`
}

func (p pageOutput) ResultText() string { return p.Markdown }

func TestToolDescriptionReachesTheClient(t *testing.T) {
	t.Parallel()

	registry, audit := newRegistry(t, &harnessOptions{instructions: "Start with get_note."})
	described := validTool()
	described.Title = "Read a note"
	described.ClosedWorld = true
	if err := mcpkit.AddTool(registry, described, readNote); err != nil {
		t.Fatalf("AddTool() error = %v", err)
	}
	plain := validTool()
	plain.Name = "get_other"
	if err := mcpkit.AddTool(registry, plain, readNote); err != nil {
		t.Fatalf("AddTool() error = %v", err)
	}
	session := serve(t, registry, audit, &harnessOptions{}).connect(t)

	if got := session.InitializeResult().Instructions; got != "Start with get_note." {
		t.Errorf("instructions = %q, want the registry's", got)
	}

	listed, err := session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatalf("ListTools() error = %v", err)
	}
	if len(listed.Tools) != 2 {
		t.Fatalf("listed %d tools, want 2", len(listed.Tools))
	}
	for _, tool := range listed.Tools {
		hints := tool.Annotations
		if hints == nil || !hints.ReadOnlyHint || !hints.IdempotentHint {
			t.Errorf("%s annotations = %+v, want a read-only, idempotent read", tool.Name, hints)

			continue
		}
		switch tool.Name {
		case "get_note":
			if tool.Title != "Read a note" || hints.Title != "Read a note" {
				t.Errorf("get_note title = %q and %q, want it in both places", tool.Title, hints.Title)
			}
			if hints.OpenWorldHint == nil || *hints.OpenWorldHint {
				t.Errorf("get_note open-world hint = %v, want false", hints.OpenWorldHint)
			}
		case "get_other":
			if hints.OpenWorldHint != nil {
				t.Errorf("get_other open-world hint = %v, want it omitted", *hints.OpenWorldHint)
			}
		}
	}
}

func TestOutputSuppliesItsOwnText(t *testing.T) {
	t.Parallel()

	registry, audit := newRegistry(t, &harnessOptions{})
	tool := validTool()
	err := mcpkit.AddTool(registry, tool, func(context.Context, noteInput) (pageOutput, error) {
		return pageOutput{Title: "Home", Markdown: "# Home\n"}, nil
	})
	if err != nil {
		t.Fatalf("AddTool() error = %v", err)
	}
	session := serve(t, registry, audit, &harnessOptions{}).connect(t)

	result := callNote(t, session, map[string]any{"id": "home"})

	if got := resultText(t, result); got != "# Home\n" {
		t.Errorf("text = %q, want the output's own text", got)
	}
	if len(result.Content) != 1 {
		t.Errorf("content blocks = %d, want exactly the one supplied", len(result.Content))
	}
	got, ok := result.StructuredContent.(map[string]any)
	if !ok || got["title"] != "Home" || got["markdown"] != "# Home\n" {
		t.Errorf("structured content = %v, want the whole output beside the text", result.StructuredContent)
	}
}
