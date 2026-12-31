package gen

import (
	"slices"
	"strings"
	"testing"
)

const validBindings = `mcpkit_version = "1"

bindings {
  package = "fixture"
  source  = "openapi.yaml"
  output  = "internal/fixture"
}

tool "get_thing" {
  operation_id = "getThing"
  description  = "Get   a thing,
    by id."
  permission   = "things.read"
  effect       = "read"
}
`

func TestLoadConfig(t *testing.T) {
	t.Parallel()

	// HCL has no multi-line quoted strings, so the valid file is written
	// with a heredoc-free description here.
	src := strings.Replace(validBindings, "Get   a thing,\n    by id.", "Get   a thing,   by id.", 1)
	cfg, diags := LoadConfig(project(t, map[string]string{"api/mcpkit.hcl": src}), "api/mcpkit.hcl")
	if len(diags) > 0 {
		t.Fatalf("LoadConfig() findings = %v, want none", findings(diags))
	}

	if cfg.File != "api/mcpkit.hcl" || cfg.Package != "fixture" || cfg.Source != "openapi.yaml" || cfg.Output != "internal/fixture" {
		t.Errorf("LoadConfig() = %+v, want the file's bindings", cfg)
	}
	if len(cfg.Tools) != 1 {
		t.Fatalf("LoadConfig() tools = %d, want 1", len(cfg.Tools))
	}
	tool := cfg.Tools[0]
	if tool.Name != "get_thing" || tool.OperationID != "getThing" || tool.Permission != "things.read" || tool.Effect != EffectRead {
		t.Errorf("tool = %+v, want the file's tool", tool)
	}
	if want := "Get a thing, by id."; tool.Description != want {
		t.Errorf("tool description = %q, want %q: whitespace is collapsed", tool.Description, want)
	}
	if tool.Pos.Line != 9 || tool.OperationPos.Line != 10 {
		t.Errorf("tool positions = line %d and %d, want 9 and 10", tool.Pos.Line, tool.OperationPos.Line)
	}
}

// TestLoadConfigRejects covers the binding file's own rules. The contract
// is never opened: every case fails before it would be.
func TestLoadConfigRejects(t *testing.T) {
	t.Parallel()

	const (
		header = "mcpkit_version = \"1\"\n"
		block  = "bindings {\n  package = \"fixture\"\n  source  = \"openapi.yaml\"\n  output  = \"out\"\n}\n"
		tool   = "tool \"get_thing\" {\n  operation_id = \"getThing\"\n  description  = \"d\"\n  permission   = \"p\"\n  effect       = \"read\"\n}\n"
	)
	replace := func(src, old, replacement string) string {
		if !strings.Contains(src, old) {
			panic("the test's own input does not contain " + old)
		}

		return strings.Replace(src, old, replacement, 1)
	}

	tests := []struct {
		name string
		src  string
		want []string
	}{
		{
			name: "not HCL",
			src:  "mcpkit_version = \n",
			want: []string{`mcpkit.hcl:1:18: error: Invalid expression: Expected the start of an expression, but found an invalid expression token.`},
		},
		{
			name: "a legacy mcp-go-gen file gets one finding, not one per block",
			src:  "mcpgen_version = \"1\"\n\nserver \"x\" {\n  transport = \"http\"\n}\n\ntool \"a\" \"b\" {}\n",
			want: []string{
				`mcpkit.hcl:1:1: error: mcpgen_version marks an mcp-go-gen file, which mcpkit does not read: ` +
					`write the file in mcpkit format 1, with mcpkit_version = "1", one bindings block and one tool block per tool`,
			},
		},
		{
			name: "no version",
			src:  block + tool,
			want: []string{`mcpkit.hcl:1:1: error: mcpkit_version is required: add mcpkit_version = "1"`},
		},
		{
			name: "a later version",
			src:  "mcpkit_version = \"2\"\n" + block + tool,
			want: []string{`mcpkit.hcl:1:1: error: mcpkit_version "2" is not supported: this mcpkit reads format "1"`},
		},
		{
			name: "an unknown attribute",
			src:  header + replace(block, "}", "  remote  = true\n}") + tool,
			want: []string{`mcpkit.hcl:6:3: error: Unsupported argument: An argument named "remote" is not expected here.`},
		},
		{
			name: "an unknown block",
			src:  header + block + tool + "resource \"x\" {}\n",
			want: []string{`mcpkit.hcl:13:1: error: Unsupported block type: Blocks of type "resource" are not expected here.`},
		},
		{
			name: "a missing attribute",
			src:  header + block + replace(tool, "  permission   = \"p\"\n", ""),
			want: []string{`mcpkit.hcl:7:18: error: Missing required argument: The argument "permission" is required, but no definition was found.`},
		},
		{
			name: "a variable",
			src:  header + block + replace(tool, `"d"`, `var.description`),
			want: []string{
				`mcpkit.hcl:9:18: error: Unsuitable value type: Unsuitable value: value must be known`,
				`mcpkit.hcl:9:18: error: Variables not allowed: Variables may not be used here.`,
			},
		},
		{
			name: "a function call",
			src:  header + block + replace(tool, `"d"`, `upper("d")`),
			want: []string{
				`mcpkit.hcl:9:18: error: Function calls not allowed: Functions may not be called here.`,
				`mcpkit.hcl:9:18: error: Unsuitable value type: Unsuitable value: value must be known`,
			},
		},
		{
			name: "no bindings block and no tool",
			src:  header,
			want: []string{
				`mcpkit.hcl:1:1: error: a bindings block is required`,
				`mcpkit.hcl:1:1: error: at least one tool block is required`,
			},
		},
		{
			name: "two bindings blocks",
			src:  header + block + block + tool,
			want: []string{`mcpkit.hcl:7:1: error: only one bindings block is allowed`},
		},
		{
			name: "a package that is not a Go package name",
			src:  header + replace(block, `"fixture"`, `"Fixture-MCP"`) + tool,
			want: []string{
				`mcpkit.hcl:3:3: error: package "Fixture-MCP" is not a Go package name: use lower-case letters and digits, starting with a letter`,
			},
		},
		{
			name: "a package that is a Go keyword",
			src:  header + replace(block, `"fixture"`, `"func"`) + tool,
			want: []string{
				`mcpkit.hcl:3:3: error: package "func" is not a Go package name: use lower-case letters and digits, starting with a letter`,
			},
		},
		{
			name: "a remote source",
			src:  header + replace(block, `"openapi.yaml"`, `"https://example.test/openapi.yaml"`) + tool,
			want: []string{
				`mcpkit.hcl:4:3: error: source "https://example.test/openapi.yaml" is a URL: only a local file inside the project root is read`,
			},
		},
		{
			name: "a source above the root",
			src:  header + replace(block, `"openapi.yaml"`, `"../secrets/openapi.yaml"`) + tool,
			want: []string{`mcpkit.hcl:4:3: error: source "../secrets/openapi.yaml" must be a relative path that stays inside the project root`},
		},
		{
			name: "an absolute source",
			src:  header + replace(block, `"openapi.yaml"`, `"/etc/passwd"`) + tool,
			want: []string{`mcpkit.hcl:4:3: error: source "/etc/passwd" must be a relative path that stays inside the project root`},
		},
		{
			name: "an output that climbs out through the middle",
			src:  header + replace(block, `"out"`, `"out/../../elsewhere"`) + tool,
			want: []string{`mcpkit.hcl:5:3: error: output "out/../../elsewhere" must be a relative path that stays inside the project root`},
		},
		{
			name: "an output with a backslash",
			src:  header + replace(block, `"out"`, `"out\\..\\x"`) + tool,
			want: []string{`mcpkit.hcl:5:3: error: output "out\\..\\x" must use forward slashes`},
		},
		{
			name: "an empty output",
			src:  header + replace(block, `"out"`, `""`) + tool,
			want: []string{`mcpkit.hcl:5:3: error: output must not be empty`},
		},
		{
			name: "a tool name that is not an identifier",
			src:  header + block + replace(tool, `"get_thing"`, `"Get Thing"`),
			want: []string{
				`mcpkit.hcl:7:6: error: tool name "Get Thing" is not valid: ` +
					`use lower-case letters, digits and underscores, starting with a letter, at most 64 characters`,
			},
		},
		{
			name: "a duplicate tool name",
			src:  header + block + tool + tool,
			want: []string{`mcpkit.hcl:13:6: error: tool "get_thing" is already declared on line 7`},
		},
		{
			name: "a tool with no label",
			src:  header + block + replace(tool, `tool "get_thing"`, `tool`),
			want: []string{`mcpkit.hcl:7:6: error: Missing name for tool: All tool blocks must have 1 labels (name).`},
		},
		{
			name: "an effect other than read",
			src:  header + block + replace(tool, `"read"`, `"write"`),
			want: []string{`mcpkit.hcl:11:3: error: effect "write" is not supported: format 1 generates tools with effect "read" only`},
		},
		{
			name: "every empty attribute of a tool at once",
			src: header + block + "tool \"get_thing\" {\n  operation_id = \"\"\n  description  = \"  \"\n" +
				"  permission   = \" p\"\n  effect       = \"\"\n}\n",
			want: []string{
				`mcpkit.hcl:8:3: error: operation_id must not be empty`,
				`mcpkit.hcl:9:3: error: description must not be empty: it is what a model reads to choose the tool`,
				`mcpkit.hcl:10:3: error: permission must not be empty or padded with spaces`,
				`mcpkit.hcl:11:3: error: effect "" is not supported: format 1 generates tools with effect "read" only`,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// No contract is written: reaching for one would fail the
			// case with a finding it does not expect.
			cfg, diags := LoadConfig(project(t, map[string]string{configFile: tt.src}), configFile)
			if cfg != nil {
				t.Errorf("LoadConfig() returned a config, want none")
			}
			if got := findings(diags); !slices.Equal(got, tt.want) {
				t.Errorf("LoadConfig() findings:\n  %s\nwant:\n  %s", strings.Join(got, "\n  "), strings.Join(tt.want, "\n  "))
			}
		})
	}
}

// TestLoadRejects covers what is wrong between the binding file and the
// contract.
func TestLoadRejects(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		files map[string]string
		want  []string
	}{
		{
			name:  "no binding file",
			files: map[string]string{contractFile: minimalContract},
			want:  []string{`mcpkit.hcl: error: no such file or directory`},
		},
		{
			name:  "no contract",
			files: map[string]string{configFile: bindings("getThing")},
			want:  []string{`mcpkit.hcl:5:3: error: source "openapi.yaml": no such file or directory`},
		},
		{
			name:  "a contract that is not YAML",
			files: map[string]string{configFile: bindings("getThing"), contractFile: "openapi: [3.1.0\n"},
			want:  []string{`openapi.yaml: error: not valid YAML: yaml: line 1: did not find expected ',' or ']'`},
		},
		{
			name:  "a contract that is a list",
			files: map[string]string{configFile: bindings("getThing"), contractFile: "- openapi: 3.1.0\n"},
			want:  []string{`openapi.yaml:1:1: error: an OpenAPI document must be a mapping`},
		},
		{
			name:  "a contract with no version",
			files: map[string]string{configFile: bindings("getThing"), contractFile: "info: {title: x}\npaths: {}\n"},
			want:  []string{`openapi.yaml:1:1: error: the document has no openapi version: an explicitly versioned OpenAPI 3.1 document is required`},
		},
		{
			name: "an OpenAPI 3.0 contract",
			files: map[string]string{
				configFile:   bindings("getThing"),
				contractFile: strings.Replace(minimalContract, "3.1.0", "3.0.3", 1),
			},
			want: []string{`openapi.yaml:1:10: error: OpenAPI "3.0.3" is not supported: an OpenAPI 3.1 document is required`},
		},
		{
			name:  "an operation the contract does not have",
			files: map[string]string{configFile: bindings("getThing", "getNothing"), contractFile: minimalContract},
			want:  []string{`mcpkit.hcl:17:3: error: operation "getNothing" is not in openapi.yaml`},
		},
		{
			name: "two tools that make one Go method",
			files: map[string]string{
				configFile:   strings.NewReplacer("tool_a", "get_thing", "tool_b", "get__thing").Replace(bindings("getThing", "getThing")),
				contractFile: minimalContract,
			},
			want: []string{`mcpkit.hcl:9:1: error: tools "get__thing" and "get_thing" both become the Go method GetThing: rename one`},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			model, _, diags := Load(project(t, tt.files), configFile)
			if model != nil {
				t.Errorf("Load() returned a model, want none")
			}
			if got := findings(diags); !slices.Equal(got, tt.want) {
				t.Errorf("Load() findings:\n  %s\nwant:\n  %s", strings.Join(got, "\n  "), strings.Join(tt.want, "\n  "))
			}
		})
	}
}

func TestLoadBoundsItsInputs(t *testing.T) {
	t.Parallel()

	padding := strings.Repeat("# padding\n", maxConfigBytes/10+1)
	_, _, diags := Load(project(t, map[string]string{configFile: padding + bindings("getThing"), contractFile: minimalContract}), configFile)
	if got, want := findings(diags), []string{"mcpkit.hcl: error: the file is larger than 1048576 bytes"}; !slices.Equal(got, want) {
		t.Errorf("Load() of an oversized binding file = %v, want %v", got, want)
	}
}
