package openapi_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/donaldgifford/mcpkit/internal/gen/diag"
	"github.com/donaldgifford/mcpkit/internal/gen/openapi"
)

const contract = `openapi: 3.1.0
info:
  title: |
    A folded
    title
  version: 1.2.3
x-defaults: &page
  name: page
  in: query
  schema: {type: integer, minimum: 1}
paths:
  /orgs/{org}/things:
    parameters:
      - {name: org, in: path, required: true, schema: {type: string}}
      - {name: limit, in: query, description: The path item's limit., schema: {type: integer, maximum: 10}}
    get:
      operationId: listThings
      parameters:
        - {name: limit, in: query, description: The operation's limit., schema: {type: integer, maximum: 500}}
        - *page
        - $ref: "#/components/parameters/a~1b"
      responses:
        "200":
          $ref: "#/components/responses/Things"
        "404":
          description: Not there.
        default:
          description: A problem.
    post:
      operationId: createThing
      requestBody:
        content:
          application/json:
            schema: {$ref: "#/components/schemas/Thing"}
      responses:
        "201":
          description: Created.
  /things:
    $ref: "#/components/pathItems/Elsewhere"
components:
  parameters:
    a/b:
      $ref: "#/components/parameters/Slashed"
    Slashed:
      name: slashed
      in: query
      schema: {$ref: "#/components/schemas/Alias"}
  responses:
    Things:
      description: Things.
      content:
        application/json:
          schema: {$ref: "#/components/schemas/Thing"}
  schemas:
    Alias: {$ref: "#/components/schemas/Name"}
    Name:
      description: |
        A name,
        folded.
      type: [string, "null"]
      minLength: 1
      maxLength: 0x10
      pattern: "^[a-z]+$"
      enum: [a, "1", null]
      default: a
      x-internal: true
      multipleOf: 2
      if: {type: string}
    Thing:
      type: object
      required: [id, parent]
      properties:
        id: {type: integer, format: int64, minimum: 1, maximum: 9.5}
        name:
          $ref: "#/components/schemas/Name"
          description: The thing's own name.
        parent: {$ref: "#/components/schemas/Thing"}
        tags: {type: array, minItems: 1, maxItems: 4, items: {type: string}}
        labels: {type: object, additionalProperties: {type: string}}
        closed: {type: object, additionalProperties: false}
        either:
          anyOf: [{type: string}, {type: integer}]
        anything: true
        nothing: false
`

func parse(t *testing.T, src string) *openapi.Document {
	t.Helper()

	doc, diags := openapi.Parse("api/openapi.yaml", []byte(src))
	if len(diags) > 0 {
		t.Fatalf("Parse() findings = %v, want none", text(diags))
	}

	return doc
}

func text(diags diag.List) []string {
	out := make([]string, 0, len(diags))
	for _, d := range diags.Sorted() {
		out = append(out, d.String())
	}

	return out
}

func TestParseReadsTheInfo(t *testing.T) {
	t.Parallel()

	doc := parse(t, contract)
	if doc.Title != "A folded title" || doc.Version != "1.2.3" {
		t.Errorf("Parse() title = %q, version = %q, want the folded title on one line and 1.2.3", doc.Title, doc.Version)
	}
}

func TestOperationMergesParameters(t *testing.T) {
	t.Parallel()

	op, found, diags := parse(t, contract).Operation("listThings")
	if !found || op == nil || len(diags) > 0 {
		t.Fatalf("Operation() = %v, found %t, findings %v", op, found, text(diags))
	}
	if op.Method != openapi.MethodGet || op.Path != "/orgs/{org}/things" || op.Body != nil {
		t.Errorf("Operation() = %s %s, body %v, want GET /orgs/{org}/things without a body", op.Method, op.Path, op.Body)
	}

	names := make([]string, 0, len(op.Parameters))
	for _, p := range op.Parameters {
		names = append(names, p.In+":"+p.Name)
	}
	// The path item's parameters come first, the operation's own limit
	// takes the place of the path item's, an aliased YAML node is
	// followed, and a reference with an escaped slash in its name
	// resolves through another reference.
	if want := []string{"path:org", "query:limit", "query:page", "query:slashed"}; !slices.Equal(names, want) {
		t.Fatalf("parameters = %v, want %v", names, want)
	}
	limit := op.Parameters[1]
	if limit.Description != "The operation's limit." || limit.Schema.Maximum == nil || limit.Schema.Maximum.Literal() != "500" {
		t.Errorf("limit = %+v, want the operation's own, with a maximum of 500", limit)
	}
	if !op.Parameters[0].Required || op.Parameters[2].Schema.Minimum.Literal() != "1" {
		t.Errorf("parameters = %+v and %+v, want org required and page at least 1", op.Parameters[0], op.Parameters[2])
	}
	if got := op.Parameters[3].Schema.Name; got != "Name" {
		t.Errorf("schema of slashed = %q, want the component Name reached through its alias", got)
	}

	// Only the successful response counts.
	if len(op.Responses) != 1 || op.Responses[0].Status != "200" || len(op.Responses[0].Media) != 1 {
		t.Fatalf("responses = %+v, want only the 200 with one representation", op.Responses)
	}
	if media := op.Responses[0].Media[0]; media.Type != "application/json" || media.Schema.Name != "Thing" {
		t.Errorf("representation = %s %q, want application/json of Thing", media.Type, media.Schema.Name)
	}
}

func TestSchemaIsReadAsWritten(t *testing.T) {
	t.Parallel()

	op, _, diags := parse(t, contract).Operation("listThings")
	if len(diags) > 0 {
		t.Fatalf("Operation() findings = %v", text(diags))
	}
	thing := op.Responses[0].Media[0].Schema
	properties := make(map[string]*openapi.Property, len(thing.Properties))
	order := make([]string, 0, len(thing.Properties))
	for _, p := range thing.Properties {
		properties[p.Name] = p
		order = append(order, p.Name)
	}
	if want := []string{"id", "name", "parent", "tags", "labels", "closed", "either", "anything", "nothing"}; !slices.Equal(order, want) {
		t.Fatalf("properties = %v, want them in document order %v", order, want)
	}

	id := properties["id"]
	if !id.Required || !id.Schema.Is(openapi.TypeInteger) || id.Schema.Format != "int64" {
		t.Errorf("id = %+v of %+v, want a required int64", id, id.Schema)
	}
	if lo, hi := id.Schema.Minimum, id.Schema.Maximum; !lo.Integer || lo.Literal() != "1" || hi.Integer || hi.Literal() != "9.5" {
		t.Errorf("bounds of id = %+v and %+v, want the integer 1 and the fraction 9.5", lo, hi)
	}

	// A schema that refers to itself is the same schema, not a copy.
	if properties["parent"].Schema != thing {
		t.Error("parent is not the Thing schema itself")
	}

	name := properties["name"]
	if name.Required || name.Description != "The thing's own name." {
		t.Errorf("name = %+v, want it optional with the description written beside the reference", name)
	}
	n := name.Schema
	if n.Description != "A name, folded." || !n.Is(openapi.TypeString) || !n.Nullable || n.Pattern != "^[a-z]+$" || n.Default != "a" ||
		!n.HasDefault {
		t.Errorf("Name = %+v, want a nullable string with its description, pattern and default", n)
	}
	if *n.MinLength != 1 || *n.MaxLength != 16 {
		t.Errorf("lengths of Name = %d to %d, want 1 to 16", *n.MinLength, *n.MaxLength)
	}
	if want := []openapi.EnumValue{{Text: "a", String: true}, {Text: "1", String: true}}; !slices.Equal(n.Enum, want) {
		t.Errorf("enum of Name = %+v, want %+v: null is nullability, not a value", n.Enum, want)
	}
	if got := keywords(n.Unenforced); !slices.Equal(got, []string{"multipleOf"}) {
		t.Errorf("unenforced keywords of Name = %v, want multipleOf", got)
	}
	if got := keywords(n.Unsupported); !slices.Equal(got, []string{"if"}) {
		t.Errorf("unsupported keywords of Name = %v, want if: an x- extension is not one", got)
	}

	tags := properties["tags"].Schema
	if !tags.Is(openapi.TypeArray) || *tags.MinItems != 1 || *tags.MaxItems != 4 || !tags.Items.Is(openapi.TypeString) {
		t.Errorf("tags = %+v, want a list of 1 to 4 strings", tags)
	}
	if a := properties["labels"].Schema.Additional; !a.Set || !a.Allowed || !a.Schema.Is(openapi.TypeString) {
		t.Errorf("additionalProperties of labels = %+v, want a string schema", a)
	}
	if a := properties["closed"].Schema.Additional; !a.Set || a.Allowed || a.Schema != nil {
		t.Errorf("additionalProperties of closed = %+v, want false", a)
	}
	if got := len(properties["either"].Schema.AnyOf); got != 2 {
		t.Errorf("anyOf arms of either = %d, want 2", got)
	}
	if s := properties["anything"].Schema; len(s.Types)+len(s.Unsupported) != 0 {
		t.Errorf("the schema true = %+v, want an empty schema", s)
	}
	if got := keywords(properties["nothing"].Schema.Unsupported); !slices.Equal(got, []string{"false"}) {
		t.Errorf("the schema false = %v, want it reported as unsupported", got)
	}
}

func keywords(list []openapi.Keyword) []string {
	out := make([]string, 0, len(list))
	for _, kw := range list {
		out = append(out, kw.Name)
	}

	return out
}

func TestOperationLookup(t *testing.T) {
	t.Parallel()

	doc := parse(t, contract)

	if op, found, diags := doc.Operation("nothing"); op != nil || found || len(diags) > 0 {
		t.Errorf("Operation(nothing) = %v, found %t, findings %v, want not found and nothing said", op, found, text(diags))
	}

	// An operation that is not a read is returned for the caller to
	// refuse, with what makes it one.
	op, found, diags := doc.Operation("createThing")
	if !found || len(diags) > 0 {
		t.Fatalf("Operation(createThing) found = %t, findings = %v", found, text(diags))
	}
	if op.Method != "post" || op.Body == nil || op.Body.Line == 0 {
		t.Errorf("Operation(createThing) = %s with body %v, want a post with a body position", op.Method, op.Body)
	}
	// The path item's parameters apply to it too.
	if len(op.Parameters) != 2 {
		t.Errorf("parameters of createThing = %d, want the path item's 2", len(op.Parameters))
	}
}

func TestParseRejects(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		src  string
		want string
	}{
		{"not YAML", "a: [b\n", "api/openapi.yaml: error: not valid YAML: "},
		{"empty", "", "api/openapi.yaml:1:1: error: an OpenAPI document must be a mapping"},
		{"a scalar", "3.1.0\n", "api/openapi.yaml:1:1: error: an OpenAPI document must be a mapping"},
		{"no version", "paths: {}\n", "api/openapi.yaml:1:1: error: the document has no openapi version"},
		{"OpenAPI 3.0", "openapi: 3.0.3\n", `api/openapi.yaml:1:10: error: OpenAPI "3.0.3" is not supported`},
		{"Swagger 2", "swagger: \"2.0\"\n", "api/openapi.yaml:1:1: error: the document has no openapi version"},
		{"paths that are a list", "openapi: 3.1.0\npaths: [a]\n", "api/openapi.yaml:2:8: error: paths must be a mapping"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, diags := openapi.Parse("api/openapi.yaml", []byte(tt.src))
			got := text(diags)
			if len(got) != 1 || !strings.HasPrefix(got[0], tt.want) {
				t.Errorf("Parse() findings = %v, want one that starts with %q", got, tt.want)
			}
		})
	}
}

// TestDeepNestingIsBounded feeds the reader a schema nested far past any
// real contract. It must report the depth and return, not exhaust the
// stack.
func TestDeepNestingIsBounded(t *testing.T) {
	t.Parallel()

	const depth = 5000
	var nested strings.Builder
	nested.WriteString("{type: string}")
	for range depth {
		inner := nested.String()
		nested.Reset()
		nested.WriteString("{type: array, items: " + inner + "}")
	}
	src := "openapi: 3.1.0\npaths:\n  /deep:\n    get:\n      operationId: deep\n      parameters:\n" +
		"        - {name: p, in: query, schema: " + nested.String() + "}\n      responses: {}\n"

	_, found, diags := parse(t, src).Operation("deep")
	if !found {
		t.Fatal("Operation(deep) was not found")
	}
	got := text(diags)
	if len(got) != 1 || !strings.Contains(got[0], "schemas nest more than 64 levels deep") {
		t.Errorf("Operation(deep) findings = %v, want one about the nesting depth", got)
	}
}
