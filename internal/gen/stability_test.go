package gen

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// fixture is a committed binding file and its contract, read from where
// they live.
type fixture struct {
	config   string
	contract string
	// source is the contract's path inside the project root.
	source string
}

func readFixture(t *testing.T, root, source string) fixture {
	t.Helper()

	config, err := os.ReadFile(filepath.Join(root, configFile))
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	contract, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(source)))
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}

	return fixture{config: string(config), contract: string(contract), source: source}
}

// fixtures are the committed contracts these tests regenerate.
var fixtures = map[string]func(*testing.T) fixture{"boop": boopFixture, "guardian": guardianFixture, "shapes": shapesFixture}

func boopFixture(t *testing.T) fixture {
	t.Helper()

	return readFixture(t, filepath.Join("..", "..", "examples", "boop"), "api/openapi.yaml")
}

func guardianFixture(t *testing.T) fixture {
	t.Helper()

	return readFixture(t, filepath.Join("..", "..", "examples", "guardian"), "api/openapi.yaml")
}

func shapesFixture(t *testing.T) fixture {
	t.Helper()

	return readFixture(t, "shapes", contractFile)
}

// render generates from f in a fresh project root and returns the files.
func (f fixture) render(t *testing.T) []File {
	t.Helper()

	root := project(t, map[string]string{configFile: f.config, f.source: f.contract})
	model, _, diags := Load(root, configFile)
	if len(diags) > 0 {
		t.Fatalf("Load() findings = %v, want none", findings(diags))
	}
	files, err := Render(model)
	if err != nil {
		t.Fatalf("Render() error = %v", err)
	}

	return files
}

// sameFiles fails the test when two generations differ in any byte.
func sameFiles(t *testing.T, what string, got, want []File) {
	t.Helper()

	if len(got) != len(want) {
		t.Fatalf("%s: %d files, want %d", what, len(got), len(want))
	}
	for i := range want {
		if got[i].Name != want[i].Name {
			t.Errorf("%s: file %d is %s, want %s", what, i, got[i].Name, want[i].Name)

			continue
		}
		if !bytes.Equal(got[i].Data, want[i].Data) {
			t.Errorf("%s: %s differs:\n%s", what, want[i].Name, firstDifference(got[i].Data, want[i].Data))
		}
	}
}

// firstDifference shows the first line two files disagree on.
func firstDifference(got, want []byte) string {
	g, w := strings.Split(string(got), "\n"), strings.Split(string(want), "\n")
	for i := range min(len(g), len(w)) {
		if g[i] != w[i] {
			return "line " + strconv.Itoa(i+1) + "\n  got:  " + g[i] + "\n  want: " + w[i]
		}
	}

	return "one file is a prefix of the other"
}

// TestSecondGenerationIsByteIdentical generates twice from scratch, each
// time in its own directory, and then twice more into one directory.
func TestSecondGenerationIsByteIdentical(t *testing.T) {
	t.Parallel()

	for name, load := range fixtures {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := load(t)
			first := f.render(t)
			// A different temporary directory, a fresh parse and fresh
			// maps: anything that leaked into the output would differ.
			sameFiles(t, "a second generation", f.render(t), first)

			root := project(t, map[string]string{configFile: f.config, f.source: f.contract})
			if _, written, err := Write(root, "out", first, false); err != nil || !written {
				t.Fatalf("Write() = written %t, error %v", written, err)
			}
			statuses, written, err := Write(root, "out", f.render(t), false)
			if err != nil || !written {
				t.Fatalf("second Write() = written %t, error %v", written, err)
			}
			for _, s := range statuses {
				if s.State != StateCurrent {
					t.Errorf("before the second write %s was %s, want %s: the second generation is a no-op", s.Path, s.State, StateCurrent)
				}
			}
			for _, want := range first {
				got, err := os.ReadFile(filepath.Join(root.Name(), "out", want.Name))
				if err != nil {
					t.Fatalf("ReadFile() error = %v", err)
				}
				if !bytes.Equal(got, want.Data) {
					t.Errorf("%s on disk changed in the second generation", want.Name)
				}
			}
		})
	}
}

// reverseMappings reverses the keys of every mapping in a YAML document.
// The order of a mapping's keys means nothing in OpenAPI, so a contract
// rewritten this way is the same contract.
func reverseMappings(t *testing.T, src string) string {
	t.Helper()

	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(src), &doc); err != nil {
		t.Fatalf("Unmarshal() error = %v", err)
	}
	var walk func(*yaml.Node)
	walk = func(n *yaml.Node) {
		for _, child := range n.Content {
			walk(child)
		}
		if n.Kind != yaml.MappingNode {
			return
		}
		pairs := make([]*yaml.Node, 0, len(n.Content))
		for i := len(n.Content) - 2; i >= 0; i -= 2 {
			pairs = append(pairs, n.Content[i], n.Content[i+1])
		}
		n.Content = pairs
	}
	walk(&doc)

	out, err := yaml.Marshal(&doc)
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}

	return string(out)
}

// TestOutputDoesNotDependOnOrder rewrites the inputs in every way that
// keeps their meaning and expects the same bytes.
func TestOutputDoesNotDependOnOrder(t *testing.T) {
	t.Parallel()

	for name, load := range fixtures {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := load(t)
			want := f.render(t)

			reversed := f
			reversed.contract = reverseMappings(t, f.contract)
			if reversed.contract == f.contract {
				t.Fatal("reversing the contract's mappings changed nothing: the test would prove nothing")
			}
			sameFiles(t, "with every mapping of the contract reversed", reversed.render(t), want)

			// The tool blocks, last first.
			head, blocks, found := strings.Cut(f.config, "\ntool ")
			if !found {
				t.Fatal("the binding file has no tool block")
			}
			tools := strings.Split(blocks, "\ntool ")
			if len(tools) < 2 {
				t.Fatal("the binding file has one tool: reordering it would prove nothing")
			}
			for i := range tools {
				tools[i] = strings.TrimRight(tools[i], "\n") + "\n"
			}
			slices.Reverse(tools)
			reordered := f
			reordered.config = head + "\ntool " + strings.Join(tools, "\ntool ")
			sameFiles(t, "with the tool blocks in the opposite order", reordered.render(t), want)
		})
	}
}

// addedEndpoints is what a team adds to its REST API without thinking of
// MCP at all: a new read, a new mutation and their schemas. It also uses
// things format 1 rejects, which must not matter while nothing selects
// them.
const addedEndpoints = `
  /internal/secrets:
    get:
      operationId: listSecrets
      summary: A read that was added after the bindings were generated.
      parameters:
        - name: X-Trace
          in: header
          schema: {type: string}
      responses:
        "200":
          description: Secrets.
          content:
            application/json:
              schema:
                type: array
                items: {$ref: "https://example.test/remote.yaml#/Secret"}
    post:
      operationId: rotateSecrets
      summary: A mutation that was added after the bindings were generated.
      requestBody:
        content:
          application/json:
            schema: {type: object}
      responses:
        "202": {description: Accepted.}
        "200": {description: Also fine.}
`

// TestAnAddedEndpointStaysHidden adds endpoints to the contract and
// regenerates. Not one byte of the output changes, so the package that is
// compiled and served is the one from before: the tests beside each
// fixture show that it lists and answers the selected tools only.
func TestAnAddedEndpointStaysHidden(t *testing.T) {
	t.Parallel()

	for name, load := range fixtures {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := load(t)
			want := f.render(t)

			grown := f
			var found bool
			grown.contract, found = insertAfterLine(f.contract, "paths:", addedEndpoints)
			if !found {
				t.Fatal("the contract has no paths line to add an endpoint under")
			}
			if ids := operationIDs(t, []byte(grown.contract)); !slices.Contains(ids, "listSecrets") || !slices.Contains(ids, "rotateSecrets") {
				t.Fatalf("the grown contract's operations = %v, want the added ones among them", ids)
			}
			got := grown.render(t)
			sameFiles(t, "after endpoints were added to the contract", got, want)

			for _, file := range got {
				for _, word := range []string{"listSecrets", "rotateSecrets", "list_secrets", "Secret"} {
					if bytes.Contains(file.Data, []byte(word)) {
						t.Errorf("%s mentions %q, which nothing selected", file.Name, word)
					}
				}
			}

			// Selecting the new read is what it takes to expose it, and
			// then it is checked like any other.
			selected := grown
			selected.config += "\ntool \"list_secrets\" {\n  operation_id = \"listSecrets\"\n  description  = \"d\"\n" +
				"  permission   = \"secrets.read\"\n  effect       = \"read\"\n}\n"
			root := project(t, map[string]string{configFile: selected.config, selected.source: selected.contract})
			if model, _, diags := Load(root, configFile); model != nil || len(diags) == 0 {
				t.Errorf("Load() with the unsupported new endpoint selected = model %t, findings %v, want it rejected", model != nil, findings(diags))
			}
		})
	}
}

// insertAfterLine inserts text after the first line that is exactly line.
func insertAfterLine(src, line, text string) (string, bool) {
	marker := "\n" + line + "\n"
	i := strings.Index(src, marker)
	if i < 0 {
		return src, false
	}
	at := i + len(marker)

	return src[:at] + strings.TrimPrefix(text, "\n") + src[at:], true
}

// TestAChangedSelectedSchemaIsDrift is the other side: a change to
// something a tool does expose must show up, as a file that is out of
// date and never as a silent pass.
func TestAChangedSelectedSchemaIsDrift(t *testing.T) {
	t.Parallel()

	f := shapesFixture(t)
	root := project(t, map[string]string{configFile: f.config, f.source: f.contract})
	if _, written, err := Write(root, "shapesmcp", f.render(t), false); err != nil || !written {
		t.Fatalf("Write() = written %t, error %v", written, err)
	}

	// The API team adds a field to a response a tool returns.
	changed := f
	var found bool
	changed.contract, found = insertAfterLine(f.contract, "    Note:", "      x-added: true\n")
	if !found {
		t.Fatal("the shapes contract has no Note schema")
	}
	changed.contract = strings.Replace(changed.contract,
		"        text:\n          type: string\n", "        text:\n          type: string\n        internal_ticket:\n          type: string\n", 1)
	if changed.contract == f.contract || !strings.Contains(changed.contract, "internal_ticket") {
		t.Fatal("the contract was not changed: the test would prove nothing")
	}

	statuses, err := Compare(root, "shapesmcp", changed.render(t))
	if err != nil {
		t.Fatalf("Compare() error = %v", err)
	}
	got := states(statuses)
	if got["shapesmcp/"+BindingsFile] != StateStale || got["shapesmcp/"+ContractFile] != StateStale {
		t.Errorf("states after a response gained a field = %v, want the bindings and the contract test out of date", got)
	}
	if got["shapesmcp/"+RegisterFile] != StateCurrent {
		t.Errorf("%s is %s, want %s: registration did not change", RegisterFile, got["shapesmcp/"+RegisterFile], StateCurrent)
	}
}
