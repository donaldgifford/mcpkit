package openapi

import (
	"math"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

const (
	// maxRefDepth bounds a chain of references that each point at
	// another reference.
	maxRefDepth = 32
	// maxSchemaDepth bounds how deeply inline schemas nest.
	maxSchemaDepth = 64
)

// The JSON Schema types.
const (
	TypeString  = "string"
	TypeInteger = "integer"
	TypeNumber  = "number"
	TypeBoolean = "boolean"
	TypeArray   = "array"
	TypeObject  = "object"
	typeNull    = "null"
)

// Schema is one schema as the document wrote it. A schema that is a
// component is read once and shared by every place that refers to it, so
// a contract that refers to itself yields a cyclic graph.
type Schema struct {
	Pos Pos
	// Name is the component name, or empty for an inline schema.
	Name        string
	Description string
	// Types are the declared types without "null".
	Types []string
	// Nullable is set when "null" is among the declared types or the
	// enum values.
	Nullable bool
	Format   string

	// Enum holds the non-null enum values. HasEnum tells an absent enum
	// from an empty one.
	Enum    []EnumValue
	HasEnum bool

	Properties []*Property
	Items      *Schema
	// Additional describes additionalProperties.
	Additional Additional

	OneOf []*Schema
	AnyOf []*Schema
	AllOf []*Schema

	Minimum   *Number
	Maximum   *Number
	MinLength *int64
	MaxLength *int64
	MinItems  *int64
	MaxItems  *int64
	Pattern   string
	// Default is the default value's text when it is a scalar.
	Default    string
	HasDefault bool

	// Broken is set when the schema could not be read and the reason
	// was already reported. A caller should not report on it again.
	Broken bool

	// Unenforced are value constraints the reader does not model, such
	// as multipleOf. They narrow what is valid without changing the
	// shape.
	Unenforced []Keyword
	// Unsupported are keywords the reader does not model that change
	// the shape, such as not or patternProperties.
	Unsupported []Keyword
}

// Property is one property of an object schema.
type Property struct {
	Name string
	Pos  Pos
	// Description is the one written where the property is declared, or
	// else the schema's own.
	Description string
	Required    bool
	Schema      *Schema
}

// Additional is an object schema's additionalProperties.
type Additional struct {
	// Set is false when the keyword is absent.
	Set bool
	// Allowed is the boolean form, and true when Schema is set.
	Allowed bool
	// Schema is the schema form, or nil.
	Schema *Schema
}

// EnumValue is one enum value.
type EnumValue struct {
	// Text is the value as written.
	Text string
	// String is set when the value is a string, so that "1" and 1 are
	// told apart.
	String bool
}

// Number is a numeric bound.
type Number struct {
	// Integer is set when the bound was written as an integer.
	Integer bool
	Int     int64
	Float   float64
}

// Literal returns the bound as a Go numeric literal.
func (n *Number) Literal() string {
	if n.Integer {
		return strconv.FormatInt(n.Int, 10)
	}

	return strconv.FormatFloat(n.Float, 'g', -1, 64)
}

// Keyword is a keyword and where it was written.
type Keyword struct {
	Name string
	Pos  Pos
}

// Is reports whether the schema declares exactly the one type t.
func (s *Schema) Is(t string) bool {
	return len(s.Types) == 1 && s.Types[0] == t
}

// schemaUse reads the schema at n, which is either inline or a reference
// to a component. It also returns the description written at n beside a
// reference, which OpenAPI 3.1 allows and which describes the use, not the
// component.
func (d *Document) schemaUse(n *yaml.Node, depth int) (schema *Schema, description string) {
	n = deref(n)
	if n == nil {
		return &Schema{}, ""
	}
	if depth > maxSchemaDepth {
		d.errorf(n, "schemas nest more than %d levels deep", maxSchemaDepth)

		return &Schema{Pos: at(n), Broken: true}, ""
	}

	ref := child(n, "$ref")
	if ref == nil {
		s := &Schema{Pos: at(n)}
		d.fill(s, n, depth)

		return s, ""
	}

	for _, f := range d.fields(n, "a schema") {
		switch f.key {
		case "$ref":
		case keyDescription:
			description = oneLine(d.text(f.value, keyDescription))
		case "summary":
		default:
			d.errorf(f.name, "%q beside $ref is not supported: only a description may sit beside a reference", f.key)

			return &Schema{Pos: at(n), Broken: true}, ""
		}
	}

	return d.component(ref, 0), description
}

// component returns the component schema that the reference node names.
func (d *Document) component(ref *yaml.Node, chain int) *Schema {
	name, target, ok := d.resolve(ref, sectionSchemas)
	if !ok {
		return &Schema{Pos: at(ref), Broken: true}
	}
	if s, known := d.schemas[name]; known {
		return s
	}

	// A component that is nothing but a reference is an alias for
	// another one.
	if next := child(target, "$ref"); next != nil && len(deref(target).Content) == 2 {
		if chain >= maxRefDepth {
			d.errorf(ref, "the reference chain from %q is more than %d long or refers to itself", name, maxRefDepth)

			return &Schema{Pos: at(ref), Broken: true}
		}
		s := d.component(next, chain+1)
		d.schemas[name] = s

		return s
	}

	// Record the schema before reading it, so that a schema that refers
	// to itself finds this one instead of recursing.
	s := &Schema{Pos: at(target), Name: name}
	d.schemas[name] = s
	if child(target, "$ref") != nil {
		d.errorf(target, "component %q mixes $ref with other keywords, which is not supported", name)
		s.Broken = true

		return s
	}
	d.fill(s, target, 1)

	return s
}

// fill reads the keywords of the schema at n into s.
//
//nolint:gocyclo,gocognit,funlen // one case per JSON Schema keyword
func (d *Document) fill(s *Schema, n *yaml.Node, depth int) {
	if n.Kind == yaml.ScalarNode && n.ShortTag() == "!!bool" {
		// The boolean schema true accepts anything, like the empty one.
		if n.Value != "true" {
			s.Unsupported = append(s.Unsupported, Keyword{Name: "false", Pos: at(n)})
		}

		return
	}

	var required []string
	for _, f := range d.fields(n, "a schema") {
		switch f.key {
		case "type":
			d.types(s, f.value)
		case "format":
			s.Format = d.text(f.value, "format")
		case keyDescription:
			s.Description = oneLine(d.text(f.value, keyDescription))
		case "pattern":
			s.Pattern = d.text(f.value, "pattern")
		case "enum":
			s.HasEnum = true
			for _, item := range d.items(f.value, "enum") {
				if item.ShortTag() == "!!null" {
					s.Nullable = true

					continue
				}
				s.Enum = append(s.Enum, EnumValue{
					Text:   d.text(item, "an enum value"),
					String: item.ShortTag() == "!!str",
				})
			}
		case "properties":
			for _, p := range d.fields(f.value, "properties") {
				schema, description := d.schemaUse(p.value, depth+1)
				if description == "" {
					description = schema.Description
				}
				s.Properties = append(s.Properties, &Property{
					Name:        p.key,
					Pos:         at(p.name),
					Description: description,
					Schema:      schema,
				})
			}
		case "required":
			for _, item := range d.items(f.value, "required") {
				required = append(required, d.text(item, "a required property name"))
			}
		case "items":
			s.Items, _ = d.schemaUse(f.value, depth+1)
		case "additionalProperties":
			s.Additional = d.additional(f.value, depth)
		case "oneOf":
			s.OneOf = d.schemaList(f.value, f.key, depth)
		case "anyOf":
			s.AnyOf = d.schemaList(f.value, f.key, depth)
		case "allOf":
			s.AllOf = d.schemaList(f.value, f.key, depth)
		case "minimum":
			s.Minimum = d.number(f.value, f.key)
		case "maximum":
			s.Maximum = d.number(f.value, f.key)
		case "minLength":
			s.MinLength = d.count(f.value, f.key)
		case "maxLength":
			s.MaxLength = d.count(f.value, f.key)
		case "minItems":
			s.MinItems = d.count(f.value, f.key)
		case "maxItems":
			s.MaxItems = d.count(f.value, f.key)
		case "default":
			s.HasDefault = true
			if f.value.Kind == yaml.ScalarNode {
				s.Default = f.value.Value
			}
		case "title", "example", "examples", "deprecated", "readOnly", "writeOnly",
			"externalDocs", "xml", "$comment", "contentEncoding", "contentMediaType":
			// Annotations: they describe a value without constraining it.
		case "const", "exclusiveMinimum", "exclusiveMaximum", "multipleOf", "uniqueItems",
			"minProperties", "maxProperties":
			s.Unenforced = append(s.Unenforced, Keyword{Name: f.key, Pos: at(f.name)})
		default:
			if strings.HasPrefix(f.key, "x-") {
				continue
			}
			s.Unsupported = append(s.Unsupported, Keyword{Name: f.key, Pos: at(f.name)})
		}
	}

	for _, p := range s.Properties {
		for _, name := range required {
			if p.Name == name {
				p.Required = true
			}
		}
	}
}

// types reads the type keyword, which is one type or a list of them.
func (d *Document) types(s *Schema, n *yaml.Node) {
	var names []string
	if n.Kind == yaml.SequenceNode {
		for _, item := range d.items(n, "type") {
			names = append(names, d.text(item, "a type"))
		}
	} else {
		names = []string{d.text(n, "type")}
	}

	for _, name := range names {
		if name == typeNull {
			s.Nullable = true

			continue
		}
		s.Types = append(s.Types, name)
	}
}

func (d *Document) additional(n *yaml.Node, depth int) Additional {
	if n.Kind == yaml.ScalarNode {
		return Additional{Set: true, Allowed: d.flag(n, "additionalProperties")}
	}
	schema, _ := d.schemaUse(n, depth+1)

	return Additional{Set: true, Allowed: true, Schema: schema}
}

func (d *Document) schemaList(n *yaml.Node, what string, depth int) []*Schema {
	nodes := d.items(n, what)
	out := make([]*Schema, 0, len(nodes))
	for _, item := range nodes {
		schema, _ := d.schemaUse(item, depth+1)
		out = append(out, schema)
	}

	return out
}

// number reads a numeric bound.
func (d *Document) number(n *yaml.Node, what string) *Number {
	var i int64
	if n.Kind == yaml.ScalarNode && n.ShortTag() == "!!int" && n.Decode(&i) == nil {
		return &Number{Integer: true, Int: i, Float: float64(i)}
	}
	var f float64
	if n.Kind == yaml.ScalarNode && n.ShortTag() == "!!float" && n.Decode(&f) == nil && !math.IsInf(f, 0) && !math.IsNaN(f) {
		return &Number{Float: f}
	}
	d.errorf(n, "%s must be a number", what)

	return nil
}

// count reads a non-negative whole number.
func (d *Document) count(n *yaml.Node, what string) *int64 {
	var i int64
	if n.Kind != yaml.ScalarNode || n.ShortTag() != "!!int" || n.Decode(&i) != nil || i < 0 {
		d.errorf(n, "%s must be a whole number of zero or more", what)

		return nil
	}

	return &i
}
