package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const bindingsHCL = `mcpkit_version = "1"

bindings {
  package = "thingsmcp"
  source  = "api/openapi.yaml"
  output  = "internal/thingsmcp"
}

tool "get_thing" {
  operation_id = "getThing"
  description  = "Get a thing."
  permission   = "things.read"
  effect       = "read"
}
`

const contractYAML = `openapi: 3.1.0
info: {title: Things, version: 1.0.0}
paths:
  /things/{id}:
    get:
      operationId: getThing
      parameters:
        - {name: id, in: path, required: true, schema: {type: integer, format: int64}}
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
    delete:
      operationId: deleteThing
      responses:
        "204": {description: Gone.}
`

// workspace is a project directory with a binding file and its contract.
func workspace(t *testing.T) (dir, file string) {
	t.Helper()

	dir = t.TempDir()
	for name, content := range map[string]string{"mcpkit.hcl": bindingsHCL, "api/openapi.yaml": contractYAML} {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatalf("MkdirAll() error = %v", err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatalf("WriteFile() error = %v", err)
		}
	}

	return dir, filepath.Join(dir, "mcpkit.hcl")
}

// mcpkit runs the command and returns its exit code and what it printed.
func mcpkit(args ...string) (code int, stdout, stderr string) {
	var out, errs bytes.Buffer
	code = run(args, &out, &errs)

	return code, out.String(), errs.String()
}

func generatedFiles(t *testing.T, dir string) []string {
	t.Helper()

	matches, err := filepath.Glob(filepath.Join(dir, "internal", "thingsmcp", "*"))
	if err != nil {
		t.Fatalf("Glob() error = %v", err)
	}
	names := make([]string, 0, len(matches))
	for _, m := range matches {
		names = append(names, filepath.Base(m))
	}

	return names
}

func TestValidateGenerateCheck(t *testing.T) {
	t.Parallel()

	dir, file := workspace(t)

	code, stdout, stderr := mcpkit("validate", file)
	if code != exitOK || stdout != "mcpkit.hcl: valid: 1 tool from api/openapi.yaml\n" || stderr != "" {
		t.Fatalf("validate = %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	if got := generatedFiles(t, dir); len(got) != 0 {
		t.Fatalf("validate wrote %v, want nothing", got)
	}

	// Before the first generation every file is missing, and check says
	// so without creating anything.
	code, stdout, stderr = mcpkit("check", file)
	if code != exitFindings || stdout != "" {
		t.Fatalf("check before generate = %d, stdout %q, want exit %d and nothing on stdout", code, stdout, exitFindings)
	}
	for _, name := range []string{"bindings.gen.go", "register.gen.go", "contract.gen_test.go"} {
		if want := "internal/thingsmcp/" + name + ": error: the file is missing\n"; !strings.Contains(stderr, want) {
			t.Errorf("check before generate: stderr %q does not contain %q", stderr, want)
		}
	}
	if !strings.Contains(stderr, "mcpkit check: 3 of 3 generated files differ from mcpkit.hcl: run mcpkit generate\n") {
		t.Errorf("check before generate: stderr %q has no summary", stderr)
	}
	if got := generatedFiles(t, dir); len(got) != 0 {
		t.Fatalf("check wrote %v, want nothing", got)
	}

	code, stdout, stderr = mcpkit("generate", file)
	wantWrote := "wrote internal/thingsmcp/bindings.gen.go\nwrote internal/thingsmcp/register.gen.go\nwrote internal/thingsmcp/contract.gen_test.go\n"
	if code != exitOK || stdout != wantWrote || stderr != "" {
		t.Fatalf("generate = %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	if got := generatedFiles(t, dir); len(got) != 3 {
		t.Fatalf("generate left %v, want the three generated files and nothing else", got)
	}

	for _, command := range []string{"check", "generate"} {
		code, stdout, stderr = mcpkit(command, file)
		if code != exitOK || stdout != "internal/thingsmcp: up to date\n" || stderr != "" {
			t.Errorf("%s after generate = %d, stdout %q, stderr %q, want it up to date", command, code, stdout, stderr)
		}
	}
}

func TestCheckReportsDriftAndHandEdits(t *testing.T) {
	t.Parallel()

	dir, file := workspace(t)
	if code, _, stderr := mcpkit("generate", file); code != exitOK {
		t.Fatalf("generate = %d, stderr %q", code, stderr)
	}
	register := filepath.Join(dir, "internal", "thingsmcp", "register.gen.go")
	before, err := os.ReadFile(register)
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}

	// The binding file changes: the output on disk is now out of date.
	if err := os.WriteFile(file, []byte(strings.Replace(bindingsHCL, "Get a thing.", "Fetch one thing.", 1)), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	code, _, stderr := mcpkit("check", file)
	if code != exitFindings || !strings.Contains(stderr, "internal/thingsmcp/register.gen.go: error: the file is out of date\n") {
		t.Errorf("check after the binding file changed = %d, stderr %q", code, stderr)
	}
	if after, err := os.ReadFile(register); err != nil || !bytes.Equal(before, after) {
		t.Errorf("check changed a generated file (error %v)", err)
	}

	// Someone edits the generated file by hand.
	edited := bytes.Replace(before, []byte("things.read"), []byte("things.admin"), 1)
	if err := os.WriteFile(register, edited, 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	code, _, stderr = mcpkit("check", file)
	if code != exitFindings || !strings.Contains(stderr, "register.gen.go: error: the file was edited by hand since it was generated\n") {
		t.Errorf("check after a hand edit = %d, stderr %q", code, stderr)
	}

	code, stdout, stderr := mcpkit("generate", file)
	if code != exitFindings || stdout != "" || !strings.Contains(stderr, "run generate -force to replace it") ||
		!strings.Contains(stderr, "mcpkit generate: nothing was written\n") {
		t.Errorf("generate over a hand edit = %d, stdout %q, stderr %q, want a refusal", code, stdout, stderr)
	}
	if after, err := os.ReadFile(register); err != nil || !bytes.Equal(edited, after) {
		t.Errorf("a refused generate changed the hand-edited file (error %v)", err)
	}

	code, stdout, stderr = mcpkit("generate", "-force", file)
	if code != exitOK || !strings.Contains(stdout, "wrote internal/thingsmcp/register.gen.go\n") || stderr != "" {
		t.Errorf("generate -force = %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	if code, _, stderr := mcpkit("check", file); code != exitOK {
		t.Errorf("check after generate -force = %d, stderr %q", code, stderr)
	}
}

func TestFindingsArePrintedSortedAndExitOne(t *testing.T) {
	t.Parallel()

	dir, file := workspace(t)
	src := strings.Replace(bindingsHCL, `"getThing"`, `"deleteThing"`, 1) +
		"\ntool \"other\" {\n  operation_id = \"noSuchOperation\"\n  description  = \"d\"\n  permission   = \"p\"\n  effect       = \"read\"\n}\n"
	if err := os.WriteFile(file, []byte(src), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	want := "api/openapi.yaml:20:7: error: operation \"deleteThing\" is DELETE /things/{id}: format 1 binds GET operations only (selected by tool \"get_thing\")\n" +
		"mcpkit.hcl:17:3: error: operation \"noSuchOperation\" is not in api/openapi.yaml\n"
	for _, command := range []string{"validate", "generate", "check"} {
		code, stdout, stderr := mcpkit(command, file)
		if code != exitFindings || stdout != "" || stderr != want {
			t.Errorf("%s = %d, stdout %q, stderr:\n%swant:\n%s", command, code, stdout, stderr, want)
		}
		// No absolute path leaks into the output.
		if strings.Contains(stderr, dir) {
			t.Errorf("%s printed the absolute project path: %q", command, stderr)
		}
	}
	if got := generatedFiles(t, dir); len(got) != 0 {
		t.Errorf("an invalid input wrote %v, want nothing", got)
	}
}

func TestRootFlag(t *testing.T) {
	t.Parallel()

	dir, file := workspace(t)

	// With the root one level up, the binding file's paths no longer
	// resolve: the contract is looked for under the root, not beside the
	// file.
	parent := filepath.Dir(dir)
	code, _, stderr := mcpkit("validate", "-root", parent, file)
	wantFile := filepath.ToSlash(filepath.Join(filepath.Base(dir), "mcpkit.hcl"))
	if want := wantFile + `:5:3: error: source "api/openapi.yaml": no such file or directory` + "\n"; code != exitFindings || stderr != want {
		t.Errorf("validate -root parent = %d, stderr %q, want %q", code, stderr, want)
	}

	// A binding file outside the root is refused before anything is read.
	code, _, stderr = mcpkit("validate", "-root", filepath.Join(dir, "api"), file)
	if code != exitUsage || !strings.Contains(stderr, "is not inside the root") {
		t.Errorf("validate with the file outside the root = %d, stderr %q", code, stderr)
	}

	code, _, stderr = mcpkit("validate", "-root", filepath.Join(dir, "missing"), filepath.Join(dir, "missing", "mcpkit.hcl"))
	if code != exitUsage || !strings.Contains(stderr, "no such file or directory") {
		t.Errorf("validate with a root that does not exist = %d, stderr %q", code, stderr)
	}
}

func TestUsage(t *testing.T) {
	t.Parallel()

	_, file := workspace(t)
	tests := []struct {
		name       string
		args       []string
		wantCode   int
		wantStdout string
		wantStderr string
	}{
		{name: "no command", args: nil, wantCode: exitUsage, wantStderr: "Usage:"},
		{name: "an unknown command", args: []string{"frobnicate"}, wantCode: exitUsage, wantStderr: `mcpkit: unknown command "frobnicate"`},
		{name: "help", args: []string{"help"}, wantCode: exitOK, wantStdout: "Usage:"},
		{name: "version", args: []string{"version"}, wantCode: exitOK, wantStdout: "mcpkit dev (none, unknown)\n"},
		{name: "no binding file", args: []string{"validate"}, wantCode: exitUsage, wantStderr: "exactly one binding file is required"},
		{name: "two binding files", args: []string{"check", file, file}, wantCode: exitUsage, wantStderr: "exactly one binding file is required"},
		{name: "an unknown flag", args: []string{"validate", "-nope", file}, wantCode: exitUsage, wantStderr: "flag provided but not defined: -nope"},
		{
			name:       "force is for generate only",
			args:       []string{"check", "-force", file},
			wantCode:   exitUsage,
			wantStderr: "flag provided but not defined: -force",
		},
		{name: "help for a command", args: []string{"generate", "-h"}, wantCode: exitOK, wantStderr: "-force"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			code, stdout, stderr := mcpkit(tt.args...)
			if code != tt.wantCode {
				t.Errorf("exit code = %d, want %d", code, tt.wantCode)
			}
			if !strings.Contains(stdout, tt.wantStdout) {
				t.Errorf("stdout = %q, want it to contain %q", stdout, tt.wantStdout)
			}
			if !strings.Contains(stderr, tt.wantStderr) {
				t.Errorf("stderr = %q, want it to contain %q", stderr, tt.wantStderr)
			}
		})
	}
}

// failing is a writer that cannot be written to, like a closed pipe.
type failing struct{}

func (failing) Write([]byte) (int, error) { return 0, errors.New("closed") }

func TestUnreadableOutputIsNotSuccess(t *testing.T) {
	t.Parallel()

	_, file := workspace(t)
	var stderr bytes.Buffer
	if code := run([]string{"validate", file}, failing{}, &stderr); code != exitUsage {
		t.Errorf("validate with a stdout that fails = %d, want %d: a result nobody could read is not a success", code, exitUsage)
	}
}
