package openapi

import (
	"fmt"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/donaldgifford/mcpkit/internal/gen/diag"
)

// The component sections a reference may point into.
const (
	sectionSchemas    = "schemas"
	sectionParameters = "parameters"
	sectionResponses  = "responses"
)

// The parameter locations.
const (
	InPath   = "path"
	InQuery  = "query"
	InHeader = "header"
	InCookie = "cookie"
)

// keyDescription is the keyword that describes a schema, a parameter or a
// use of a reference.
const keyDescription = "description"

// MethodGet is the HTTP method of a read.
const MethodGet = "get"

// methods are the keys of a path item that hold an operation.
var methods = []string{MethodGet, "put", "post", "delete", "options", "head", "patch", "trace", "query"}

// Document is a parsed OpenAPI document.
type Document struct {
	reader

	// Title and Version come from the info object. They identify the
	// contract in generated output.
	Title   string
	Version string

	root *yaml.Node
	// sites holds every operation by its operationId. An id with more
	// than one site is ambiguous.
	sites   map[string][]site
	schemas map[string]*Schema
}

// site is one operation in the paths object.
type site struct {
	method   string
	path     string
	pathItem *yaml.Node
	node     *yaml.Node
}

// Operation is one operation with everything the generator binds to.
type Operation struct {
	ID     string
	Method string
	Path   string
	Pos    Pos
	// Parameters are the path item's parameters overridden by the
	// operation's own, in document order.
	Parameters []*Parameter
	// Body is where a request body is declared, or nil.
	Body *Pos
	// Responses are the successful responses: the 2xx statuses.
	Responses []*Response
}

// Parameter is one operation parameter.
type Parameter struct {
	Name        string
	In          string
	Pos         Pos
	Required    bool
	Description string
	// Schema is nil when the parameter declares none.
	Schema *Schema
	// Unsupported are keywords that change how the value is described,
	// such as content.
	Unsupported []Keyword
}

// Response is one successful response.
type Response struct {
	Status string
	Pos    Pos
	Media  []*Media
}

// Media is one representation of a response.
type Media struct {
	Type string
	Pos  Pos
	// Schema is nil when the representation declares none.
	Schema *Schema
}

// Parse reads an OpenAPI 3.1 document. name is the file name used in
// findings and should be relative to the project root.
func Parse(name string, src []byte) (*Document, diag.List) {
	d := &Document{
		reader:  reader{file: name},
		sites:   make(map[string][]site),
		schemas: make(map[string]*Schema),
	}

	var tree yaml.Node
	if err := yaml.Unmarshal(src, &tree); err != nil {
		d.diags.Add(name, 0, 0, "not valid YAML: %v", err)

		return nil, d.diags
	}
	if len(tree.Content) != 1 || deref(tree.Content[0]).Kind != yaml.MappingNode {
		d.diags.Add(name, 1, 1, "an OpenAPI document must be a mapping")

		return nil, d.diags
	}
	d.root = deref(tree.Content[0])

	version := child(d.root, "openapi")
	switch {
	case version == nil:
		d.errorf(d.root, "the document has no openapi version: an explicitly versioned OpenAPI 3.1 document is required")
	case !strings.HasPrefix(version.Value, "3.1."):
		d.errorf(version, "OpenAPI %q is not supported: an OpenAPI 3.1 document is required", version.Value)
	}
	if len(d.diags) > 0 {
		return nil, d.diags
	}

	if info := child(d.root, "info"); info != nil {
		d.Title = oneLine(d.text(child(info, "title"), "info.title"))
		d.Version = d.text(child(info, "version"), "info.version")
	}

	for _, path := range d.fields(child(d.root, "paths"), "paths") {
		if child(path.value, "$ref") != nil {
			// A referenced path item holds no operation this reader can
			// see. Its operations cannot be selected.
			continue
		}
		for _, f := range d.fields(path.value, "a path item") {
			if !slices.Contains(methods, f.key) {
				continue
			}
			id := child(f.value, "operationId")
			if id == nil || id.Kind != yaml.ScalarNode || id.Value == "" {
				continue
			}
			d.sites[id.Value] = append(d.sites[id.Value], site{
				method:   f.key,
				path:     path.key,
				pathItem: path.value,
				node:     f.value,
			})
		}
	}

	found := d.take()

	return d, found
}

// take returns the findings collected since the last call.
func (d *Document) take() diag.List {
	found := d.diags
	d.diags = nil

	return found
}

// Operation returns the operation with the given operationId. The second
// result reports whether exactly one such operation exists; the findings
// say what is wrong with it or with the schemas it reaches. A schema
// shared by two operations is read, and reported on, once.
func (d *Document) Operation(id string) (*Operation, bool, diag.List) {
	sites := d.sites[id]
	switch len(sites) {
	case 0:
		return nil, false, nil
	case 1:
	default:
		places := make([]string, 0, len(sites))
		for _, s := range sites {
			places = append(places, fmt.Sprintf("%s %s (line %d)", strings.ToUpper(s.method), s.path, s.node.Line))
		}
		d.errorf(sites[1].node, "operationId %q is not unique: %s", id, strings.Join(places, ", "))
		found := d.take()

		return nil, true, found
	}

	s := sites[0]
	op := &Operation{ID: id, Method: s.method, Path: s.path, Pos: at(s.node)}

	d.parameters(op, child(s.pathItem, "parameters"))
	d.parameters(op, child(s.node, "parameters"))

	if body := child(s.node, "requestBody"); body != nil {
		pos := at(body)
		op.Body = &pos
	}

	for _, f := range d.fields(child(s.node, "responses"), "responses") {
		if !strings.HasPrefix(f.key, "2") {
			continue
		}
		op.Responses = append(op.Responses, d.response(f))
	}

	found := d.take()

	return op, true, found
}

// parameters reads a parameter list into op. A parameter with the same
// location and name as an earlier one replaces it, which is how an
// operation overrides its path item.
func (d *Document) parameters(op *Operation, list *yaml.Node) {
	for _, n := range d.items(list, "parameters") {
		p := d.parameter(n)
		if p == nil {
			continue
		}
		replaced := false
		for i, existing := range op.Parameters {
			if existing.In == p.In && existing.Name == p.Name {
				op.Parameters[i] = p
				replaced = true
			}
		}
		if !replaced {
			op.Parameters = append(op.Parameters, p)
		}
	}
}

func (d *Document) parameter(n *yaml.Node) *Parameter {
	use := n
	for chain := 0; child(n, "$ref") != nil; chain++ {
		if chain >= maxRefDepth {
			d.errorf(use, "the parameter reference chain is more than %d long or refers to itself", maxRefDepth)

			return nil
		}
		_, target, ok := d.resolve(child(n, "$ref"), sectionParameters)
		if !ok {
			return nil
		}
		n = target
	}

	// The position is where the operation uses the parameter, which is
	// the place a reader of a finding wants to see first.
	p := &Parameter{Pos: at(use)}
	for _, f := range d.fields(n, "a parameter") {
		switch f.key {
		case "name":
			p.Name = d.text(f.value, "a parameter name")
		case "in":
			p.In = d.text(f.value, "a parameter location")
		case "required":
			p.Required = d.flag(f.value, "required")
		case keyDescription:
			p.Description = oneLine(d.text(f.value, keyDescription))
		case "schema":
			p.Schema, _ = d.schemaUse(f.value, 1)
		case "content":
			p.Unsupported = append(p.Unsupported, Keyword{Name: f.key, Pos: at(f.name)})
		default:
			// style, explode and the rest say how the value is written
			// in a URL, which a tool input does not have.
		}
	}
	if p.Name == "" || p.In == "" {
		d.errorf(n, "a parameter needs a name and a location")

		return nil
	}

	return p
}

func (d *Document) response(f field) *Response {
	r := &Response{Status: f.key, Pos: at(f.name)}

	n := f.value
	for chain := 0; child(n, "$ref") != nil; chain++ {
		if chain >= maxRefDepth {
			d.errorf(f.value, "the response reference chain is more than %d long or refers to itself", maxRefDepth)

			return r
		}
		_, target, ok := d.resolve(child(n, "$ref"), sectionResponses)
		if !ok {
			return r
		}
		n = target
	}

	for _, m := range d.fields(child(n, "content"), "content") {
		media := &Media{Type: m.key, Pos: at(m.name)}
		if schema := child(m.value, "schema"); schema != nil {
			media.Schema, _ = d.schemaUse(schema, 1)
		}
		r.Media = append(r.Media, media)
	}

	return r
}

// resolve returns the component that the $ref value node names, which
// must be in the given section of this document.
func (d *Document) resolve(ref *yaml.Node, section string) (name string, target *yaml.Node, ok bool) {
	if ref.Kind != yaml.ScalarNode {
		d.errorf(ref, "$ref must be a string")

		return "", nil, false
	}
	value := ref.Value
	if !strings.HasPrefix(value, "#") {
		d.errorf(ref, "remote reference %q is not supported: only references into this document are read", value)

		return "", nil, false
	}

	prefix := "#/components/" + section + "/"
	escaped, found := strings.CutPrefix(value, prefix)
	if !found || escaped == "" || strings.Contains(escaped, "/") {
		d.errorf(ref, "reference %q is not supported here: expected %s<name>", value, prefix)

		return "", nil, false
	}
	// JSON Pointer escapes, RFC 6901 section 4: ~1 first, then ~0.
	name = strings.ReplaceAll(strings.ReplaceAll(escaped, "~1", "/"), "~0", "~")

	target = child(child(child(d.root, "components"), section), name)
	if target == nil {
		d.errorf(ref, "reference %q does not resolve: there is no such component", value)

		return "", nil, false
	}

	return name, target, true
}
