// Package diag carries the generator's findings with the place each one
// was found, so the CLI can print them the way a compiler does.
package diag

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
)

// Diagnostic is one finding in an input file.
type Diagnostic struct {
	// File is the input file, relative to the project root. It is never
	// an absolute path, so output is the same on every machine.
	File string
	// Line and Column are 1-based. Zero means the place is unknown.
	Line   int
	Column int
	// Message says what is wrong and, where it helps, what to do.
	Message string
}

// String formats the finding as file:line:column: error: message.
func (d Diagnostic) String() string {
	var b strings.Builder
	b.WriteString(d.File)
	if d.Line > 0 {
		fmt.Fprintf(&b, ":%d", d.Line)
		if d.Column > 0 {
			fmt.Fprintf(&b, ":%d", d.Column)
		}
	}
	b.WriteString(": error: ")
	b.WriteString(d.Message)

	return b.String()
}

// List is a set of findings. The zero value is empty and ready to use.
type List []Diagnostic

// Add appends a finding.
func (l *List) Add(file string, line, column int, format string, args ...any) {
	*l = append(*l, Diagnostic{File: file, Line: line, Column: column, Message: fmt.Sprintf(format, args...)})
}

// Sorted returns the findings ordered by file, position and message, with
// exact duplicates removed. Sorting keeps output stable when findings are
// collected from maps or from more than one pass.
func (l List) Sorted() List {
	sorted := slices.Clone(l)
	slices.SortStableFunc(sorted, func(a, b Diagnostic) int {
		return cmp.Or(
			cmp.Compare(a.File, b.File),
			cmp.Compare(a.Line, b.Line),
			cmp.Compare(a.Column, b.Column),
			cmp.Compare(a.Message, b.Message),
		)
	})

	return slices.Compact(sorted)
}

// Err returns nil for an empty list and an [*Error] otherwise.
func (l List) Err() error {
	if len(l) == 0 {
		return nil
	}

	return &Error{List: l.Sorted()}
}

// Error is a non-empty list of findings as an error.
type Error struct {
	List List
}

// Error returns one line per finding.
func (e *Error) Error() string {
	lines := make([]string, 0, len(e.List))
	for _, d := range e.List {
		lines = append(lines, d.String())
	}

	return strings.Join(lines, "\n")
}
