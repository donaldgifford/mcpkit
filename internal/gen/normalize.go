package gen

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/hashicorp/hcl/v2"

	"github.com/donaldgifford/mcpkit/internal/gen/diag"
	"github.com/donaldgifford/mcpkit/internal/gen/openapi"
)

// The Go types a contract type becomes.
const (
	goString  = "string"
	goInt32   = "int32"
	goInt64   = "int64"
	goFloat32 = "float32"
	goFloat64 = "float64"
	goBool    = "bool"
	goTime    = "time.Time"
	goAny     = "any"
)

// scalarTime marks a string the contract formats as a date and time. It is
// a scalar a parameter may be, with none of a string's constraints.
const scalarTime = "date-time"

// The JSON options that leave an absent value out.
const (
	omitEmpty = "omitempty"
	omitZero  = "omitzero"
)

// jsonName is what a property or parameter may be called for it to be
// written in a struct tag.
var jsonName = regexp.MustCompile(`^[A-Za-z0-9_.$@-]+$`)

// reservedTagPrefix matches a description the schema library refuses: one
// whose first word contains an equals sign.
var reservedTagPrefix = regexp.MustCompile(`^[^ \t\n]*=`)

// goType is the Go form of a contract schema.
type goType struct {
	// expr is the type as written, without a pointer.
	expr string
	// nilable is set for a slice, a map and any, whose nil value already
	// stands for an absent one, so they need no pointer.
	nilable bool
	// nullable is set when the contract allows null.
	nullable bool
	// scalar is the contract type of a string, integer, number or
	// boolean, and empty for everything else.
	scalar string
	enum   *Enum
	// elem is the element type of a slice.
	elem *goType
}

// normalizer builds a Model and collects every finding on the way, so
// that one run reports as much as it can.
type normalizer struct {
	cfg   *Config
	doc   *openapi.Document
	diags diag.List

	// tool is the tool being normalized. Findings in the contract name
	// it, because the contract does not say who selected an operation.
	tool string
	// names maps every generated package-level identifier to what
	// produced it.
	names map[string]string
	// named holds the type already built for a component schema.
	named map[*openapi.Schema]*goType
	// shared holds the struct built for a component object schema.
	shared map[*openapi.Schema]*Struct
	// building holds the schemas being built, to find one that contains
	// itself.
	building map[*openapi.Schema]struct{}

	structs []*Struct
	enums   []*Enum
}

// Normalize checks the selected operations against what format 1
// supports and returns the model to render. It returns no model when
// there is any finding.
func Normalize(cfg *Config, doc *openapi.Document) (*Model, diag.List) {
	n := &normalizer{
		cfg:      cfg,
		doc:      doc,
		names:    map[string]string{},
		named:    map[*openapi.Schema]*goType{},
		shared:   map[*openapi.Schema]*Struct{},
		building: map[*openapi.Schema]struct{}{},
	}
	for _, name := range []string{"Service", "Register", "Permissions"} {
		n.names[name] = "the generated " + name
	}

	m := &Model{
		Package:    cfg.Package,
		ConfigFile: cfg.File,
		SourceFile: cfg.Source,
		Contract:   strings.TrimSpace(doc.Title + " " + doc.Version),
	}

	tools := slices.Clone(cfg.Tools)
	slices.SortFunc(tools, func(a, b Tool) int { return cmp.Compare(a.Name, b.Name) })

	methods := map[string]string{}
	for i := range tools {
		t := &tools[i]
		n.tool = t.Name

		method := goName(t.Name)
		if other, taken := methods[method]; taken {
			n.binding(t.Pos, "tools %q and %q both become the Go method %s: rename one", other, t.Name, method)

			continue
		}
		methods[method] = t.Name

		if tm := n.toolModel(t, method); tm != nil {
			m.Tools = append(m.Tools, tm)
			m.Permissions = append(m.Permissions, t.Permission)
		}
	}
	if len(n.diags) > 0 {
		return nil, n.diags
	}

	slices.Sort(m.Permissions)
	m.Permissions = slices.Compact(m.Permissions)
	slices.SortFunc(n.structs, func(a, b *Struct) int { return cmp.Compare(a.Name, b.Name) })
	slices.SortFunc(n.enums, func(a, b *Enum) int { return cmp.Compare(a.Name, b.Name) })
	m.Structs = n.structs
	m.Enums = n.enums

	return m, nil
}

// binding reports a finding in the binding file.
func (n *normalizer) binding(pos hcl.Pos, format string, args ...any) {
	n.diags.Add(n.cfg.File, pos.Line, pos.Column, format, args...)
}

// contract reports a finding in the contract and names the tool whose
// selection led there.
func (n *normalizer) contract(pos openapi.Pos, format string, args ...any) {
	message := fmt.Sprintf(format, args...)
	n.diags.Add(n.cfg.Source, pos.Line, pos.Column, "%s (selected by tool %q)", message, n.tool)
}

// claim records a package-level identifier. It reports a name that is not
// a usable identifier and one that something else already produced.
func (n *normalizer) claim(name, origin string, pos openapi.Pos) bool {
	if !validGoName(name) {
		n.contract(pos, "%s cannot be made into a Go name: got %q", origin, name)

		return false
	}
	if other, taken := n.names[name]; taken {
		n.contract(pos, "%s and %s both become the Go name %s", other, origin, name)

		return false
	}
	n.names[name] = origin

	return true
}

func (n *normalizer) toolModel(t *Tool, method string) *ToolModel {
	op, found, diags := n.doc.Operation(t.OperationID)
	n.diags = append(n.diags, diags...)
	if !found {
		n.binding(t.OperationPos, "operation %q is not in %s", t.OperationID, n.cfg.Source)

		return nil
	}
	if op == nil {
		return nil
	}

	if op.Method != openapi.MethodGet {
		n.contract(op.Pos, "operation %q is %s %s: format %s binds GET operations only",
			op.ID, strings.ToUpper(op.Method), op.Path, FormatVersion)

		return nil
	}
	if op.Body != nil {
		n.contract(*op.Body, "operation %q has a request body, which format %s does not support", op.ID, FormatVersion)
	}

	origin := fmt.Sprintf("the tool %q", t.Name)
	input := n.input(method+"Input", origin, op)
	output, shared := n.output(method+"Output", origin, op)
	if input == nil || output == nil {
		return nil
	}

	return &ToolModel{
		OutputName:   method + "Output",
		OutputShared: shared,
		Name:         t.Name,
		Description:  t.Description,
		Permission:   t.Permission,
		OperationID:  op.ID,
		HTTPMethod:   strings.ToUpper(op.Method),
		Path:         op.Path,
		Method:       method,
		Input:        input,
		Output:       output,
	}
}

// input builds the input struct from the operation's path and query
// parameters.
func (n *normalizer) input(name, origin string, op *openapi.Operation) *Struct {
	if !n.claim(name, "the input of "+origin, op.Pos) {
		return nil
	}

	s := &Struct{Name: name, Doc: fmt.Sprintf("%s is the input of %s.", name, origin)}
	ok := true
	for _, p := range op.Parameters {
		f := n.parameter(name, p)
		if f == nil {
			ok = false

			continue
		}
		s.Fields = append(s.Fields, f)
	}
	if !n.finish(s, op.Pos) || !ok {
		return nil
	}

	return s
}

func (n *normalizer) parameter(owner string, p *openapi.Parameter) *Field {
	for _, kw := range p.Unsupported {
		n.contract(kw.Pos, "parameter %q uses %q, which is not supported", p.Name, kw.Name)
	}
	switch {
	case len(p.Unsupported) > 0:
		return nil
	case p.In != openapi.InPath && p.In != openapi.InQuery:
		n.contract(p.Pos, "parameter %q is in the %s, which is not supported: only path and query parameters become tool inputs", p.Name, p.In)

		return nil
	case p.Schema == nil:
		n.contract(p.Pos, "parameter %q has no schema", p.Name)

		return nil
	}

	t := n.typeOf(p.Schema, owner+goName(p.Name), true)
	if t == nil {
		return nil
	}
	if t.scalar == "" && (t.elem == nil || t.elem.scalar == "") {
		n.contract(p.Pos, "parameter %q is not a string, a number, a boolean or a list of those, which is not supported", p.Name)

		return nil
	}

	doc := p.Description
	if doc == "" {
		doc = p.Schema.Description
	}
	// A path parameter is always required, whatever the contract says.
	f := n.field(p.Name, p.Pos, doc, t, p.Required || p.In == openapi.InPath)
	if f == nil {
		return nil
	}
	f.Checks = n.checks(owner+f.Name, p.Schema, t)
	if extra := constraintText(p.Schema); extra != "" {
		f.Doc = strings.TrimSpace(f.Doc + " " + extra)
	}

	return f
}

// output returns the result type from the operation's one successful JSON
// response. A response that is a component schema uses the component's
// type, which shared reports, and name becomes an alias for it.
func (n *normalizer) output(name, origin string, op *openapi.Operation) (output *Struct, shared bool) {
	schema := n.responseSchema(op)
	if schema == nil || schema.Broken {
		return nil, false
	}
	if len(schema.OneOf)+len(schema.AnyOf)+len(schema.AllOf) > 0 || !schema.Is(openapi.TypeObject) ||
		len(schema.Properties) == 0 || schema.Nullable {
		n.contract(schema.Pos, "the response of operation %q is not a JSON object with declared properties, which a tool result must be", op.ID)

		return nil, false
	}

	if schema.Name == "" {
		return n.structOf(schema, name, "the output of "+origin), false
	}
	if n.objectType(schema, name) == nil || !n.claim(name, "the output of "+origin, schema.Pos) {
		return nil, false
	}

	return n.shared[schema], true
}

// responseSchema returns the schema of the one successful JSON response.
func (n *normalizer) responseSchema(op *openapi.Operation) *openapi.Schema {
	switch len(op.Responses) {
	case 0:
		n.contract(op.Pos, "operation %q declares no successful response", op.ID)

		return nil
	case 1:
	default:
		statuses := make([]string, 0, len(op.Responses))
		for _, r := range op.Responses {
			statuses = append(statuses, r.Status)
		}
		n.contract(op.Responses[1].Pos, "operation %q has more than one successful response (%s): format %s cannot choose between them",
			op.ID, strings.Join(statuses, ", "), FormatVersion)

		return nil
	}

	r := op.Responses[0]
	switch len(r.Media) {
	case 0:
		n.contract(r.Pos, "the %s response of operation %q has no content: a tool result must be a JSON object", r.Status, op.ID)

		return nil
	case 1:
	default:
		types := make([]string, 0, len(r.Media))
		for _, m := range r.Media {
			types = append(types, m.Type)
		}
		n.contract(r.Media[1].Pos, "the %s response of operation %q has more than one representation (%s): format %s cannot choose between them",
			r.Status, op.ID, strings.Join(types, ", "), FormatVersion)

		return nil
	}

	media := r.Media[0]
	mediaType, _, _ := strings.Cut(media.Type, ";")
	mediaType = strings.ToLower(strings.TrimSpace(mediaType))
	if mediaType != "application/json" && !strings.HasSuffix(mediaType, "+json") {
		n.contract(media.Pos, "the %s response of operation %q is %s: a tool result must be JSON", r.Status, op.ID, media.Type)

		return nil
	}
	if media.Schema == nil {
		n.contract(media.Pos, "the %s response of operation %q has no schema", r.Status, op.ID)

		return nil
	}

	return media.Schema
}

// structOf builds and records the struct for an object schema.
func (n *normalizer) structOf(s *openapi.Schema, name, origin string) *Struct {
	if !n.supported(s, false) {
		return nil
	}
	if s.Additional.Set && s.Additional.Allowed {
		n.contract(s.Pos, "%s declares properties and also allows additional ones, which a Go struct cannot carry", origin)

		return nil
	}
	if _, cyclic := n.building[s]; cyclic {
		n.contract(s.Pos, "%s contains itself, which is not supported: the MCP SDK cannot describe a recursive type", origin)

		return nil
	}
	if !n.claim(name, origin, s.Pos) {
		return nil
	}

	n.building[s] = struct{}{}
	defer delete(n.building, s)

	st := &Struct{Name: name, Doc: fmt.Sprintf("%s is %s.", name, origin), Description: s.Description}
	ok := true
	for _, p := range s.Properties {
		t := n.typeOf(p.Schema, name+goName(p.Name), false)
		if t == nil {
			ok = false

			continue
		}
		f := n.field(p.Name, p.Pos, p.Description, t, p.Required)
		if f == nil {
			ok = false

			continue
		}
		st.Fields = append(st.Fields, f)
	}
	if !n.finish(st, s.Pos) || !ok {
		return nil
	}

	return st
}

// finish sorts the fields and rejects two that share a Go name.
func (n *normalizer) finish(s *Struct, pos openapi.Pos) bool {
	slices.SortFunc(s.Fields, func(a, b *Field) int { return cmp.Compare(a.JSON, b.JSON) })

	ok := true
	seen := make(map[string]string, len(s.Fields))
	wire := make(map[string]struct{}, len(s.Fields))
	for _, f := range s.Fields {
		if _, dup := wire[f.JSON]; dup {
			n.contract(pos, "%s has the name %q twice", s.Name, f.JSON)
			ok = false
		}
		wire[f.JSON] = struct{}{}

		if other, dup := seen[f.Name]; dup && other != f.JSON {
			n.contract(pos, "in %s, %q and %q both become the Go field %s", s.Name, other, f.JSON, f.Name)
			ok = false
		}
		seen[f.Name] = f.JSON
	}

	return ok
}

// field decides how a value is held: plainly when it is always present,
// and behind a pointer when it may be absent or null, so that an absent
// value is never confused with a zero one.
func (n *normalizer) field(name string, pos openapi.Pos, doc string, t *goType, required bool) *Field {
	if !jsonName.MatchString(name) {
		n.contract(pos, "the name %q cannot be written in a Go struct tag", name)

		return nil
	}
	f := &Field{Name: goName(name), JSON: name, Doc: tagSafe(doc), Slice: t.elem != nil}
	if !validGoName(f.Name) {
		n.contract(pos, "the name %q cannot be made into a Go field name", name)

		return nil
	}

	switch {
	case t.nilable, required && !t.nullable:
		f.Type = t.expr
	default:
		f.Type = "*" + t.expr
		f.Pointer = true
	}
	if !required {
		f.Omit = omitEmpty
		if t.nilable {
			// omitempty would also drop an empty list that was sent on
			// purpose.
			f.Omit = omitZero
		}
	}

	return f
}

// tagSafe makes a description fit a raw struct tag that the schema
// library accepts.
func tagSafe(doc string) string {
	doc = strings.ReplaceAll(doc, "`", "'")
	if reservedTagPrefix.MatchString(doc) {
		doc = strings.Replace(doc, "=", " =", 1)
	}

	return doc
}

// supported reports the keywords of s that format 1 does not handle.
func (n *normalizer) supported(s *openapi.Schema, input bool) bool {
	if s.Broken {
		// The reader has said why.
		return false
	}
	for _, kw := range s.Unsupported {
		if kw.Name == "nullable" {
			n.contract(kw.Pos, `the schema keyword "nullable" is OpenAPI 3.0: in 3.1, write the type as a list that includes "null"`)

			continue
		}
		n.contract(kw.Pos, "the schema keyword %q is not supported", kw.Name)
	}
	if !input {
		// An output's constraints are the host's promise, not something
		// generated code checks.
		return len(s.Unsupported) == 0
	}
	for _, kw := range s.Unenforced {
		n.contract(kw.Pos, "the constraint %q on an input is not supported: generated code would not enforce it", kw.Name)
	}

	return len(s.Unsupported)+len(s.Unenforced) == 0
}

// typeOf returns the Go type for the schema s. hint names the type when
// the schema is inline and needs a name. It returns nil after reporting
// why the schema is not supported.
func (n *normalizer) typeOf(s *openapi.Schema, hint string, input bool) *goType {
	if !n.supported(s, input) {
		return nil
	}

	switch {
	case len(s.AllOf) > 0:
		return n.allOf(s, hint, input)
	case len(s.OneOf)+len(s.AnyOf) > 0:
		return n.union(s, hint, input)
	case len(s.Types) > 1:
		n.contract(s.Pos, "a value of more than one type (%s) is not supported", strings.Join(s.Types, ", "))

		return nil
	case len(s.Types) == 0:
		return n.untyped(s, input)
	}

	var t *goType
	switch s.Types[0] {
	case openapi.TypeString:
		t = n.stringType(s, hint, input)
	case openapi.TypeInteger:
		t = n.numberType(s, input, map[string]string{"": goInt64, "int64": goInt64, "int32": goInt32})
	case openapi.TypeNumber:
		t = n.numberType(s, input, map[string]string{"": goFloat64, "double": goFloat64, "float": goFloat32})
	case openapi.TypeBoolean:
		t = &goType{expr: goBool, scalar: openapi.TypeBoolean}
	case openapi.TypeArray:
		t = n.arrayType(s, hint, input)
	case openapi.TypeObject:
		t = n.objectType(s, hint)
	default:
		n.contract(s.Pos, "the type %q is not a JSON Schema type", s.Types[0])
	}
	if t == nil {
		return nil
	}

	// A named type is shared, so the nullability of one use is recorded
	// on a copy.
	out := *t
	out.nullable = out.nullable || s.Nullable

	return &out
}

// untyped handles a schema that declares no type. With nothing else in
// it, it accepts any JSON value.
func (n *normalizer) untyped(s *openapi.Schema, input bool) *goType {
	if len(s.Properties) > 0 || s.Items != nil || s.HasEnum || s.Additional.Set {
		n.contract(s.Pos, "a schema with properties, items or an enum needs a type")

		return nil
	}
	if input {
		n.contract(s.Pos, "an input needs a type")

		return nil
	}

	return &goType{expr: goAny, nilable: true, nullable: true}
}

// allOf accepts the one form that changes nothing: a single schema.
func (n *normalizer) allOf(s *openapi.Schema, hint string, input bool) *goType {
	if len(s.AllOf) != 1 || len(s.Types)+len(s.Properties)+len(s.OneOf)+len(s.AnyOf) > 0 || s.Items != nil {
		n.contract(s.Pos, "allOf is supported only with a single schema and no other keywords beside it")

		return nil
	}
	t := n.typeOf(s.AllOf[0], hint, input)
	if t == nil {
		return nil
	}
	t.nullable = t.nullable || s.Nullable

	return t
}

// union handles oneOf and anyOf. Two forms are supported: a schema or
// null, which is a nullable value, and, in an output, a choice between
// objects, which becomes an open object the host fills in.
func (n *normalizer) union(s *openapi.Schema, hint string, input bool) *goType {
	var arms []*openapi.Schema
	nullable := s.Nullable
	for _, arm := range append(slices.Clone(s.OneOf), s.AnyOf...) {
		if isNull(arm) {
			nullable = true

			continue
		}
		arms = append(arms, arm)
	}

	if len(arms) == 1 {
		t := n.typeOf(arms[0], hint, input)
		if t == nil {
			return nil
		}
		t.nullable = t.nullable || nullable

		return t
	}

	if input {
		n.contract(s.Pos, "a choice between schemas (oneOf, anyOf) is not supported in an input")

		return nil
	}
	for _, arm := range arms {
		if !isObject(arm, 0) {
			n.contract(arm.Pos, "a choice between schemas (oneOf, anyOf) is supported only when every one is an object: this one is not")

			return nil
		}
	}

	return &goType{expr: "map[string]any", nilable: true, nullable: nullable}
}

// isNull reports whether s accepts only null.
func isNull(s *openapi.Schema) bool {
	return s.Nullable && len(s.Types) == 0 && !s.HasEnum && len(s.Properties) == 0 && s.Items == nil &&
		len(s.OneOf)+len(s.AnyOf)+len(s.AllOf) == 0
}

// isObject reports whether every value s accepts is a JSON object.
func isObject(s *openapi.Schema, depth int) bool {
	const maxUnionDepth = 8
	if depth > maxUnionDepth || s.Nullable {
		return false
	}
	if arms := append(slices.Clone(s.OneOf), s.AnyOf...); len(arms) > 0 {
		for _, arm := range arms {
			if !isObject(arm, depth+1) {
				return false
			}
		}

		return true
	}

	return s.Is(openapi.TypeObject)
}

func (n *normalizer) stringType(s *openapi.Schema, hint string, input bool) *goType {
	if s.HasEnum {
		return n.enumType(s, hint, input)
	}
	if s.Format == "date-time" {
		return &goType{expr: goTime, scalar: scalarTime}
	}

	return &goType{expr: goString, scalar: openapi.TypeString}
}

// numberType maps an integer or a number by its format, keeping the
// width the contract declares.
func (n *normalizer) numberType(s *openapi.Schema, input bool, formats map[string]string) *goType {
	expr, known := formats[s.Format]
	if !known {
		n.contract(s.Pos, "the %s format %q is not supported", s.Types[0], s.Format)

		return nil
	}
	if s.HasEnum && input {
		n.contract(s.Pos, "an enum of numbers is not supported in an input")

		return nil
	}

	return &goType{expr: expr, scalar: s.Types[0]}
}

func (n *normalizer) arrayType(s *openapi.Schema, hint string, input bool) *goType {
	if s.Items == nil {
		if input {
			n.contract(s.Pos, "a list in an input needs items")

			return nil
		}

		return &goType{expr: "[]any", nilable: true, elem: &goType{expr: goAny, nilable: true}}
	}

	elem := n.typeOf(s.Items, hint+"Item", input)
	if elem == nil {
		return nil
	}
	expr := elem.expr
	if elem.nullable && !elem.nilable {
		if input {
			n.contract(s.Items.Pos, "a list of nullable values is not supported in an input")

			return nil
		}
		expr = "*" + expr
	}

	return &goType{expr: "[]" + expr, nilable: true, elem: elem}
}

// objectType maps an object with declared properties to a named struct
// and one without to a map.
func (n *normalizer) objectType(s *openapi.Schema, hint string) *goType {
	if len(s.Properties) == 0 {
		if s.Additional.Schema == nil {
			return &goType{expr: "map[string]any", nilable: true}
		}
		value := n.typeOf(s.Additional.Schema, hint+"Value", false)
		if value == nil {
			return nil
		}
		expr := value.expr
		if value.nullable && !value.nilable {
			expr = "*" + expr
		}

		return &goType{expr: "map[string]" + expr, nilable: true}
	}

	if t, built := n.named[s]; built {
		return t
	}
	name, origin := hint, "an object inlined in the contract"
	if s.Name != "" {
		name, origin = goName(s.Name), fmt.Sprintf("the contract's schema %q", s.Name)
	}
	st := n.structOf(s, name, origin)
	if st == nil {
		return nil
	}
	n.structs = append(n.structs, st)

	t := &goType{expr: st.Name}
	if s.Name != "" {
		n.named[s] = t
		n.shared[s] = st
	}

	return t
}

// enumType maps a string enum to a named string type.
func (n *normalizer) enumType(s *openapi.Schema, hint string, input bool) *goType {
	if t, built := n.named[s]; built {
		t.enum.Validated = t.enum.Validated || input

		return t
	}

	name, origin := hint, "an enum inlined in the contract"
	if s.Name != "" {
		name, origin = goName(s.Name), fmt.Sprintf("the contract's schema %q", s.Name)
	}

	e := &Enum{Name: name, Doc: fmt.Sprintf("%s is %s.", name, origin), Description: s.Description, Validated: input}
	seen := make(map[string]struct{}, len(s.Enum))
	for _, v := range s.Enum {
		if !v.String {
			n.contract(s.Pos, "%s lists %s, which is not a string", origin, v.Text)

			return nil
		}
		if _, dup := seen[v.Text]; dup {
			n.contract(s.Pos, "%s lists %q twice", origin, v.Text)

			return nil
		}
		seen[v.Text] = struct{}{}
		e.Values = append(e.Values, v.Text)
	}
	if len(e.Values) == 0 {
		n.contract(s.Pos, "%s lists no value", origin)

		return nil
	}
	if !n.claim(name, origin, s.Pos) {
		return nil
	}
	e.Constants = n.constants(e)
	n.enums = append(n.enums, e)

	t := &goType{expr: name, scalar: openapi.TypeString, enum: e}
	if s.Name != "" {
		n.named[s] = t
	}

	return t
}

// constants names a Go constant for every enum value, or none at all when
// the values do not make distinct, unused names: "<1d" and "1-7d" are
// values a host writes as strings.
func (n *normalizer) constants(e *Enum) []string {
	names := make([]string, 0, len(e.Values))
	fresh := make(map[string]struct{}, len(e.Values))
	for _, v := range e.Values {
		name := e.Name + goName(v)
		_, taken := n.names[name]
		_, repeated := fresh[name]
		if goName(v) == "" || taken || repeated {
			return nil
		}
		fresh[name] = struct{}{}
		names = append(names, name)
	}
	for i, name := range names {
		n.names[name] = fmt.Sprintf("the value %q of %s", e.Values[i], e.Name)
	}

	return names
}

// checks returns the constraints generated code enforces on an input
// field. varName names the variables a pattern is compiled into.
func (n *normalizer) checks(varName string, s *openapi.Schema, t *goType) []Check {
	if t.elem == nil {
		return n.scalarChecks(varName, s, t, false)
	}

	var out []Check
	if s.MinItems != nil && *s.MinItems > 0 {
		out = append(out, Check{
			Failed:  fmt.Sprintf("len(%%s) < %d", *s.MinItems),
			Message: "have at least " + count(*s.MinItems, "item"),
		})
	}
	if s.MaxItems != nil {
		out = append(out, Check{
			Failed:  fmt.Sprintf("len(%%s) > %d", *s.MaxItems),
			Message: "have at most " + count(*s.MaxItems, "item"),
		})
	}
	if s.Items != nil {
		out = append(out, n.scalarChecks(varName+"Item", s.Items, t.elem, true)...)
	}

	return out
}

func (n *normalizer) scalarChecks(varName string, s *openapi.Schema, t *goType, each bool) []Check {
	var out []Check
	add := func(failed, message string) {
		out = append(out, Check{Failed: failed, Message: message, Each: each})
	}

	switch {
	case t.enum != nil:
		add("!%s.valid()", "be one of "+strings.Join(t.enum.Values, ", "))
	case t.scalar == openapi.TypeInteger || t.scalar == openapi.TypeNumber:
		for _, bound := range []struct {
			n        *openapi.Number
			op, word string
		}{{s.Minimum, "<", "least"}, {s.Maximum, ">", "most"}} {
			if bound.n == nil {
				continue
			}
			if t.scalar == openapi.TypeInteger && !bound.n.Integer {
				n.contract(s.Pos, "the bound %s of an integer is not a whole number", bound.n.Literal())

				continue
			}
			add(fmt.Sprintf("%%s %s %s", bound.op, bound.n.Literal()), fmt.Sprintf("be at %s %s", bound.word, bound.n.Literal()))
		}
	case t.scalar == openapi.TypeString:
		if s.MinLength != nil && *s.MinLength > 0 {
			add(fmt.Sprintf("utf8.RuneCountInString(%%s) < %d", *s.MinLength), "be at least "+count(*s.MinLength, "character")+" long")
		}
		if s.MaxLength != nil {
			add(fmt.Sprintf("utf8.RuneCountInString(%%s) > %d", *s.MaxLength), "be at most "+count(*s.MaxLength, "character")+" long")
		}
		if s.Pattern != "" {
			if _, err := regexp.Compile(s.Pattern); err != nil {
				n.contract(s.Pos, "the pattern %s is not valid in Go's regular expression syntax: %v", strconv.Quote(s.Pattern), err)

				break
			}
			variable := "pattern" + varName
			out = append(out, Check{
				Failed:     "!" + variable + ".MatchString(%s)",
				Message:    "match the pattern " + s.Pattern,
				Each:       each,
				Pattern:    s.Pattern,
				PatternVar: variable,
			})
		}
	}

	return out
}

// constraintText describes an input's constraints for the model, because
// the schema the SDK infers from a Go type cannot carry them.
func constraintText(s *openapi.Schema) string {
	var parts []string
	add := func(format string, args ...any) { parts = append(parts, fmt.Sprintf(format, args...)) }

	if s.Minimum != nil {
		add("At least %s.", s.Minimum.Literal())
	}
	if s.Maximum != nil {
		add("At most %s.", s.Maximum.Literal())
	}
	if s.MinLength != nil && *s.MinLength > 0 {
		add("At least %s.", count(*s.MinLength, "character"))
	}
	if s.MaxLength != nil {
		add("At most %s.", count(*s.MaxLength, "character"))
	}
	if s.Pattern != "" {
		add("Matches %s.", s.Pattern)
	}
	if len(s.Enum) > 0 {
		values := make([]string, 0, len(s.Enum))
		for _, v := range s.Enum {
			values = append(values, v.Text)
		}
		add("One of: %s.", strings.Join(values, ", "))
	}
	parts = append(parts, listText(s)...)
	if s.HasDefault && s.Default != "" {
		add("Default: %s.", s.Default)
	}

	return tagSafe(strings.Join(parts, " "))
}

// listText describes the constraints of a list and of its items.
func listText(s *openapi.Schema) []string {
	var parts []string
	if s.MinItems != nil && *s.MinItems > 0 {
		parts = append(parts, "At least "+count(*s.MinItems, "item")+".")
	}
	if s.MaxItems != nil {
		parts = append(parts, "At most "+count(*s.MaxItems, "item")+".")
	}
	if s.Items != nil {
		if each := constraintText(s.Items); each != "" {
			parts = append(parts, "Each item: "+each)
		}
	}

	return parts
}

// count writes a number with its noun: 1 item, 3 items.
func count(n int64, noun string) string {
	if n == 1 {
		return "1 " + noun
	}

	return fmt.Sprintf("%d %ss", n, noun)
}
