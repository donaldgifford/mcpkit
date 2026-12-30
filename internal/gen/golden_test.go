package gen

import (
	"os"
	"path/filepath"
	"testing"
)

// committed are the binding files whose generated output is in this
// repository. The output is the generator's golden data: it is compared
// byte for byte here, and it is also compiled and tested where it lives,
// which a golden file in testdata would not be.
var committed = []struct {
	name string
	// root is the project root, relative to this package.
	root string
}{
	{name: "the synthetic shapes contract", root: "shapes"},
	{name: "the Repo Guardian contract", root: filepath.Join("..", "..", "examples", "guardian")},
	{name: "the Boop contract", root: filepath.Join("..", "..", "examples", "boop")},
}

func TestCommittedBindingsAreCurrent(t *testing.T) {
	t.Parallel()

	for _, tt := range committed {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			root, err := os.OpenRoot(tt.root)
			if err != nil {
				t.Fatalf("OpenRoot() error = %v", err)
			}
			t.Cleanup(func() {
				if err := root.Close(); err != nil {
					t.Errorf("Root.Close() error = %v", err)
				}
			})

			model, cfg, diags := Load(root, configFile)
			if len(diags) > 0 {
				t.Fatalf("Load() findings = %v, want none", findings(diags))
			}
			files, err := Render(model)
			if err != nil {
				t.Fatalf("Render() error = %v", err)
			}
			statuses, err := Compare(root, cfg.Output, files)
			if err != nil {
				t.Fatalf("Compare() error = %v", err)
			}
			if len(statuses) != len(files) {
				t.Fatalf("Compare() statuses = %d, want %d", len(statuses), len(files))
			}
			for _, s := range statuses {
				if s.State != StateCurrent {
					t.Errorf("%s is %s, want %s: run \"just generate\" and review the diff", s.Path, s.State, StateCurrent)
				}
			}
		})
	}
}
