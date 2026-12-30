package gen

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// rendered returns the generated files for the minimal contract.
func rendered(t *testing.T) []File {
	t.Helper()

	root := project(t, map[string]string{configFile: bindings("getThing"), contractFile: minimalContract})
	model, _, diags := Load(root, configFile)
	if len(diags) > 0 {
		t.Fatalf("Load() findings = %v", findings(diags))
	}
	files, err := Render(model)
	if err != nil {
		t.Fatalf("Render() error = %v", err)
	}

	return files
}

func states(statuses []Status) map[string]State {
	out := make(map[string]State, len(statuses))
	for _, s := range statuses {
		out[s.Path] = s.State
	}

	return out
}

func TestRenderedFilesAreMarkedAndStamped(t *testing.T) {
	t.Parallel()

	files := rendered(t)
	if got, want := len(files), 3; got != want {
		t.Fatalf("Render() files = %d, want %d", got, want)
	}
	for _, f := range files {
		if !bytes.HasPrefix(f.Data, []byte(generatedMarker+"\n")) {
			t.Errorf("%s does not start with the generated-code marker", f.Name)
		}
		if !intact(f.Data) {
			t.Errorf("%s does not match its own checksum", f.Name)
		}
		// Nothing in the output may depend on where or when it was made.
		if bytes.Contains(f.Data, []byte(os.TempDir())) || bytes.Contains(f.Data, []byte(t.TempDir())) {
			t.Errorf("%s contains an absolute path", f.Name)
		}
	}
}

func TestIntact(t *testing.T) {
	t.Parallel()

	stamped := rendered(t)[0].Data
	tests := []struct {
		name string
		edit func([]byte) []byte
		want bool
	}{
		{"as written", func(b []byte) []byte { return b }, true},
		{"a changed byte", func(b []byte) []byte { return bytes.Replace(b, []byte("int64"), []byte("int32"), 1) }, false},
		{"an added line", func(b []byte) []byte { return append(bytes.Clone(b), []byte("\n// a note\n")...) }, false},
		{"reformatted", func(b []byte) []byte { return bytes.ReplaceAll(b, []byte("\t"), []byte("    ")) }, false},
		{
			"the checksum line removed",
			func(b []byte) []byte {
				start := bytes.Index(b, []byte(checksumPrefix))
				end := start + bytes.IndexByte(b[start:], '\n') + 1

				return append(bytes.Clone(b[:start]), b[end:]...)
			},
			false,
		},
		{
			"a checksum from another file",
			func(b []byte) []byte {
				start := bytes.Index(b, []byte(checksumPrefix)) + len(checksumPrefix)

				return append(append(bytes.Clone(b[:start]), []byte(strings.Repeat("0", 64))...), b[start+64:]...)
			},
			false,
		},
		{"empty", func([]byte) []byte { return nil }, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := intact(tt.edit(stamped)); got != tt.want {
				t.Errorf("intact() = %t, want %t", got, tt.want)
			}
		})
	}
}

// TestWriteAndCompare walks one output directory through every state a
// generated file can be in.
func TestWriteAndCompare(t *testing.T) {
	t.Parallel()

	files := rendered(t)
	root := project(t, nil)
	const dir = "internal/out"
	bindingsPath := dir + "/" + BindingsFile
	onDisk := filepath.Join(root.Name(), filepath.FromSlash(bindingsPath))

	compare := func(t *testing.T, want State) {
		t.Helper()

		statuses, err := Compare(root, dir, files)
		if err != nil {
			t.Fatalf("Compare() error = %v", err)
		}
		if got := states(statuses)[bindingsPath]; got != want {
			t.Errorf("state of %s = %q, want %q", bindingsPath, got, want)
		}
	}
	write := func(t *testing.T, force, wantWritten bool) {
		t.Helper()

		_, written, err := Write(root, dir, files, force)
		if err != nil {
			t.Fatalf("Write() error = %v", err)
		}
		if written != wantWritten {
			t.Errorf("Write() written = %t, want %t", written, wantWritten)
		}
	}
	overwrite := func(t *testing.T, data []byte) {
		t.Helper()

		if err := os.WriteFile(onDisk, data, 0o600); err != nil {
			t.Fatalf("WriteFile() error = %v", err)
		}
	}

	// Nothing is there yet, and comparing does not create anything.
	compare(t, StateMissing)
	if _, err := os.Stat(filepath.Join(root.Name(), "internal")); !os.IsNotExist(err) {
		t.Errorf("Compare() created the output directory: Stat() error = %v", err)
	}

	write(t, false, true)
	compare(t, StateCurrent)
	for _, f := range files {
		got, err := os.ReadFile(filepath.Join(root.Name(), filepath.FromSlash(dir), f.Name))
		if err != nil {
			t.Fatalf("ReadFile() error = %v", err)
		}
		if !bytes.Equal(got, f.Data) {
			t.Errorf("%s on disk is not what was rendered", f.Name)
		}
	}
	leftovers, err := filepath.Glob(filepath.Join(root.Name(), filepath.FromSlash(dir), "*.tmp"))
	if err != nil || len(leftovers) > 0 {
		t.Errorf("staged files left behind: %v (error %v)", leftovers, err)
	}

	// An older generation that nobody touched is replaced without asking.
	older := stamp(bytes.Replace(unstamp(t, files[0].Data), []byte("int64"), []byte("int32"), 1))
	overwrite(t, older)
	compare(t, StateStale)
	write(t, false, true)
	compare(t, StateCurrent)

	// A hand edit is kept until the caller insists.
	edited := append(bytes.Clone(files[0].Data), []byte("\n// TODO: tweak by hand\n")...)
	overwrite(t, edited)
	compare(t, StateEdited)
	write(t, false, false)
	if got, err := os.ReadFile(onDisk); err != nil || !bytes.Equal(got, edited) {
		t.Errorf("Write() without force changed a hand-edited file (error %v)", err)
	}
	write(t, true, true)
	compare(t, StateCurrent)

	// A file mcpkit did not write is never replaced, forced or not.
	foreign := []byte("package out\n\n// Written by a person.\n")
	overwrite(t, foreign)
	compare(t, StateForeign)
	write(t, true, false)
	if got, err := os.ReadFile(onDisk); err != nil || !bytes.Equal(got, foreign) {
		t.Errorf("Write() with force replaced a file mcpkit did not generate (error %v)", err)
	}
}

// unstamp removes the checksum line, giving back what stamp was given.
func unstamp(t *testing.T, data []byte) []byte {
	t.Helper()

	start := bytes.Index(data, []byte(checksumPrefix))
	if start < 0 {
		t.Fatal("the file has no checksum line")
	}
	end := start + bytes.IndexByte(data[start:], '\n') + 1

	return append(bytes.Clone(data[:start]), data[end:]...)
}

// TestRefusedWriteChangesNothing checks that one file that cannot be
// replaced stops the whole write, so a package is never left half new.
func TestRefusedWriteChangesNothing(t *testing.T) {
	t.Parallel()

	files := rendered(t)
	root := project(t, map[string]string{"out/" + RegisterFile: "package out\n"})

	statuses, written, err := Write(root, "out", files, false)
	if err != nil {
		t.Fatalf("Write() error = %v", err)
	}
	if written {
		t.Error("Write() wrote beside a file it could not replace")
	}
	if got := states(statuses); got["out/"+RegisterFile] != StateForeign || got["out/"+BindingsFile] != StateMissing {
		t.Errorf("Write() statuses = %v, want the foreign file reported and the others missing", got)
	}
	entries, err := os.ReadDir(filepath.Join(root.Name(), "out"))
	if err != nil {
		t.Fatalf("ReadDir() error = %v", err)
	}
	if len(entries) != 1 {
		t.Errorf("the output directory holds %d entries after a refused write, want only the file that was there", len(entries))
	}
}

// TestOutputCannotLeaveTheRoot covers the route a path check cannot see:
// a directory inside the root that is a link to one outside it.
func TestOutputCannotLeaveTheRoot(t *testing.T) {
	t.Parallel()

	files := rendered(t)
	outside := t.TempDir()
	root := project(t, nil)
	if err := os.Symlink(outside, filepath.Join(root.Name(), "out")); err != nil {
		t.Skipf("cannot create a symbolic link here: %v", err)
	}

	if _, written, err := Write(root, "out", files, true); err == nil || written {
		t.Errorf("Write() through a link out of the root = written %t, error %v, want an error", written, err)
	}
	if _, err := Compare(root, "out", files); err == nil {
		t.Error("Compare() through a link out of the root = nil, want an error")
	}
	entries, err := os.ReadDir(outside)
	if err != nil {
		t.Fatalf("ReadDir() error = %v", err)
	}
	if len(entries) != 0 {
		t.Errorf("%d files were written outside the root", len(entries))
	}
}

// TestSourceCannotLeaveTheRoot is the same route for the contract.
func TestSourceCannotLeaveTheRoot(t *testing.T) {
	t.Parallel()

	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, contractFile), []byte(minimalContract), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	root := project(t, map[string]string{
		configFile: strings.Replace(bindings("getThing"), `"openapi.yaml"`, `"api/openapi.yaml"`, 1),
	})
	if err := os.Symlink(outside, filepath.Join(root.Name(), "api")); err != nil {
		t.Skipf("cannot create a symbolic link here: %v", err)
	}

	model, _, diags := Load(root, configFile)
	if model != nil || len(diags) != 1 {
		t.Fatalf("Load() through a link out of the root = model %v, findings %v, want one finding and no model", model != nil, findings(diags))
	}
	if got := diags[0].String(); !strings.HasPrefix(got, `mcpkit.hcl:5:3: error: source "api/openapi.yaml": `) || strings.Contains(got, outside) {
		t.Errorf("finding = %q, want it at the source attribute and without the path outside the root", got)
	}
}
