package openapi

import (
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/donaldgifford/mcpkit/internal/gen/diag"
)

// Pos is a 1-based place in the document.
type Pos struct {
	Line   int
	Column int
}

func at(n *yaml.Node) Pos {
	if n == nil {
		return Pos{}
	}

	return Pos{Line: n.Line, Column: n.Column}
}

// maxAliasDepth bounds how many YAML aliases are followed to reach a node.
const maxAliasDepth = 8

// deref follows YAML aliases to the node they name.
func deref(n *yaml.Node) *yaml.Node {
	for range maxAliasDepth {
		if n == nil || n.Kind != yaml.AliasNode {
			return n
		}
		n = n.Alias
	}

	return n
}

// field is one key of a mapping, in document order.
type field struct {
	key   string
	name  *yaml.Node
	value *yaml.Node
}

// reader reads nodes of one document and collects what it finds wrong.
type reader struct {
	file  string
	diags diag.List
}

func (r *reader) errorf(n *yaml.Node, format string, args ...any) {
	p := at(n)
	r.diags.Add(r.file, p.Line, p.Column, format, args...)
}

// fields returns the keys of a mapping in document order. It reports a
// node that is not a mapping and a key that appears twice.
func (r *reader) fields(n *yaml.Node, what string) []field {
	n = deref(n)
	if n == nil {
		return nil
	}
	if n.Kind != yaml.MappingNode {
		r.errorf(n, "%s must be a mapping", what)

		return nil
	}

	out := make([]field, 0, len(n.Content)/2)
	seen := make(map[string]struct{}, len(n.Content)/2)
	for i := 0; i+1 < len(n.Content); i += 2 {
		name := n.Content[i]
		if _, dup := seen[name.Value]; dup {
			r.errorf(name, "%s has the key %q twice", what, name.Value)

			continue
		}
		seen[name.Value] = struct{}{}
		out = append(out, field{key: name.Value, name: name, value: deref(n.Content[i+1])})
	}

	return out
}

// child returns the value of key in a mapping, or nil. It reports nothing:
// use it for lookups where the mapping was or will be read with fields.
func child(n *yaml.Node, key string) *yaml.Node {
	n = deref(n)
	if n == nil || n.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return deref(n.Content[i+1])
		}
	}

	return nil
}

// text returns a scalar's value. It reports a node that is not a scalar.
func (r *reader) text(n *yaml.Node, what string) string {
	n = deref(n)
	if n == nil {
		return ""
	}
	if n.Kind != yaml.ScalarNode {
		r.errorf(n, "%s must be a scalar", what)

		return ""
	}

	return n.Value
}

// flag returns a boolean scalar's value.
func (r *reader) flag(n *yaml.Node, what string) bool {
	n = deref(n)
	if n == nil {
		return false
	}
	var v bool
	if n.Kind != yaml.ScalarNode || n.ShortTag() != "!!bool" || n.Decode(&v) != nil {
		r.errorf(n, "%s must be true or false", what)

		return false
	}

	return v
}

// items returns the elements of a sequence.
func (r *reader) items(n *yaml.Node, what string) []*yaml.Node {
	n = deref(n)
	if n == nil {
		return nil
	}
	if n.Kind != yaml.SequenceNode {
		r.errorf(n, "%s must be a list", what)

		return nil
	}

	out := make([]*yaml.Node, 0, len(n.Content))
	for _, item := range n.Content {
		out = append(out, deref(item))
	}

	return out
}

// oneLine collapses the whitespace in a description, so that it reads the
// same whether the contract folded it or not.
func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
