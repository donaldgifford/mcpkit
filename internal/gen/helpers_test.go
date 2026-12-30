package gen

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/donaldgifford/mcpkit/internal/gen/diag"
)

var update = flag.Bool("update", false, "rewrite the golden files under testdata")

const (
	configFile   = "mcpkit.hcl"
	contractFile = "openapi.yaml"
)

// project writes files into a new directory and opens it as the project
// root. Keys are slash-separated paths inside it.
func project(t *testing.T, files map[string]string) *os.Root {
	t.Helper()

	dir := t.TempDir()
	for name, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatalf("MkdirAll() error = %v", err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatalf("WriteFile(%s) error = %v", name, err)
		}
	}

	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatalf("OpenRoot() error = %v", err)
	}
	t.Cleanup(func() {
		if err := root.Close(); err != nil {
			t.Errorf("Root.Close() error = %v", err)
		}
	})

	return root
}

// findings formats diagnostics the way the command prints them.
func findings(diags diag.List) []string {
	sorted := diags.Sorted()
	out := make([]string, 0, len(sorted))
	for _, d := range sorted {
		out = append(out, d.String())
	}

	return out
}

// bindings returns a binding file that selects the given operations of
// openapi.yaml, each as a tool named after its position.
func bindings(operations ...string) string {
	var b strings.Builder
	b.WriteString("mcpkit_version = \"1\"\n\nbindings {\n  package = \"fixture\"\n  source  = \"openapi.yaml\"\n  output  = \"out\"\n}\n")
	for i, op := range operations {
		b.WriteString("\ntool \"tool_" + string(rune('a'+i)) + "\" {\n")
		b.WriteString("  operation_id = \"" + op + "\"\n")
		b.WriteString("  description  = \"A tool.\"\n  permission   = \"things.read\"\n  effect       = \"read\"\n}\n")
	}

	return b.String()
}

// minimalContract is a contract with one supported operation.
const minimalContract = `openapi: 3.1.0
info:
  title: Minimal
  version: 1.0.0
paths:
  /things/{id}:
    get:
      operationId: getThing
      parameters:
        - name: id
          in: path
          required: true
          schema: {type: integer, format: int64}
      responses:
        "200":
          description: A thing.
          content:
            application/json:
              schema:
                type: object
                required: [id]
                properties:
                  id: {type: integer, format: int64}
                  name: {type: string}
`
