package gen

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// TestUnsupportedContractShapes selects, one at a time, every operation of
// a contract in which each has one thing format 1 rejects. The findings,
// with their positions, are compared with a golden file per operation.
//
// Run with -update to rewrite the golden files, then read the diff: a
// golden file is a claim about what a user is told.
func TestUnsupportedContractShapes(t *testing.T) {
	t.Parallel()

	dir := filepath.Join("testdata", "negative")
	contract, err := os.ReadFile(filepath.Join(dir, contractFile))
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}

	operations := operationIDs(t, contract)
	if len(operations) == 0 {
		t.Fatal("the negative contract has no operation")
	}
	for _, operation := range operations {
		t.Run(operation, func(t *testing.T) {
			t.Parallel()

			root := project(t, map[string]string{
				configFile:   bindings(operation),
				contractFile: string(contract),
			})
			model, _, diags := Load(root, configFile)
			if model != nil {
				t.Errorf("Load() returned a model for %s, want none", operation)
			}
			if len(diags) == 0 {
				t.Fatalf("Load() reported nothing for %s, want a finding", operation)
			}
			for _, d := range diags {
				if d.Line == 0 || d.Column == 0 {
					t.Errorf("finding %q has no position", d.String())
				}
			}

			got := strings.Join(findings(diags), "\n") + "\n"
			golden := filepath.Join(dir, operation+".txt")
			if *update {
				if err := os.WriteFile(golden, []byte(got), 0o600); err != nil {
					t.Fatalf("WriteFile() error = %v", err)
				}

				return
			}
			want, err := os.ReadFile(golden)
			if err != nil {
				t.Fatalf("ReadFile() error = %v (run with -update to create it)", err)
			}
			if got != string(want) {
				t.Errorf("findings for %s:\n%swant:\n%s", operation, got, want)
			}
		})
	}

	// A golden file with no operation behind it is a case that stopped
	// running.
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir() error = %v", err)
	}
	for _, entry := range entries {
		name, isGolden := strings.CutSuffix(entry.Name(), ".txt")
		if isGolden && !slices.Contains(operations, name) {
			t.Errorf("%s has no operation %q in %s", entry.Name(), name, contractFile)
		}
	}
}

// operationIDs lists the distinct operationIds of a contract, read
// without the code under test.
func operationIDs(t *testing.T, contract []byte) []string {
	t.Helper()

	var doc struct {
		Paths yaml.Node `yaml:"paths"`
	}
	if err := yaml.Unmarshal(contract, &doc); err != nil {
		t.Fatalf("the contract is not YAML: %v", err)
	}

	// A mapping node holds its keys and values in turn. A path item also
	// holds things that are not operations, such as a parameter list, so
	// each value is looked at before it is decoded.
	var ids []string
	for i := 1; i < len(doc.Paths.Content); i += 2 {
		item := doc.Paths.Content[i]
		for j := 1; j < len(item.Content); j += 2 {
			var op struct {
				OperationID string `yaml:"operationId"`
			}
			if node := item.Content[j]; node.Kind == yaml.MappingNode && node.Decode(&op) == nil && op.OperationID != "" {
				ids = append(ids, op.OperationID)
			}
		}
	}
	slices.Sort(ids)

	return slices.Compact(ids)
}
