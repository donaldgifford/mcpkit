package diag_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/donaldgifford/mcpkit/internal/gen/diag"
)

func TestDiagnosticString(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		d    diag.Diagnostic
		want string
	}{
		{"a position", diag.Diagnostic{File: "api/openapi.yaml", Line: 12, Column: 7, Message: "bad"}, "api/openapi.yaml:12:7: error: bad"},
		{"a line only", diag.Diagnostic{File: "mcpkit.hcl", Line: 3, Message: "bad"}, "mcpkit.hcl:3: error: bad"},
		{"a whole file", diag.Diagnostic{File: "mcpkit.hcl", Message: "bad"}, "mcpkit.hcl: error: bad"},
		{"a column without a line is not a position", diag.Diagnostic{File: "mcpkit.hcl", Column: 4, Message: "bad"}, "mcpkit.hcl: error: bad"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := tt.d.String(); got != tt.want {
				t.Errorf("String() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestListSortedIsStableAndDistinct(t *testing.T) {
	t.Parallel()

	var list diag.List
	list.Add("b.yaml", 1, 1, "late file")
	list.Add("a.hcl", 9, 2, "second %s", "column")
	list.Add("a.hcl", 9, 1, "first column")
	list.Add("a.hcl", 2, 5, "early line")
	list.Add("a.hcl", 9, 1, "first column")
	list.Add("a.hcl", 9, 1, "another at the same place")

	got := make([]string, 0, len(list))
	for _, d := range list.Sorted() {
		got = append(got, d.String())
	}
	want := []string{
		"a.hcl:2:5: error: early line",
		"a.hcl:9:1: error: another at the same place",
		"a.hcl:9:1: error: first column",
		"a.hcl:9:2: error: second column",
		"b.yaml:1:1: error: late file",
	}
	if !slices.Equal(got, want) {
		t.Errorf("Sorted() = %v, want %v", got, want)
	}
	if len(list) != 6 {
		t.Errorf("Sorted() changed the list it was called on: %d entries, want 6", len(list))
	}
}

func TestListErr(t *testing.T) {
	t.Parallel()

	var empty diag.List
	if err := empty.Err(); err != nil {
		t.Errorf("Err() of an empty list = %v, want nil", err)
	}

	var list diag.List
	list.Add("b.hcl", 2, 1, "two")
	list.Add("a.hcl", 1, 1, "one")
	err := list.Err()
	var target *diag.Error
	if !errors.As(err, &target) {
		t.Fatalf("Err() = %T, want *diag.Error", err)
	}
	if got, want := err.Error(), "a.hcl:1:1: error: one\nb.hcl:2:1: error: two"; got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
}
