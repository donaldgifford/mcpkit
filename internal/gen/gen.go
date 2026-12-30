package gen

import (
	"os"
	"path/filepath"

	"github.com/donaldgifford/mcpkit/internal/gen/diag"
	"github.com/donaldgifford/mcpkit/internal/gen/openapi"
)

// Load reads the binding file at name, a path inside root, and the
// contract it names, and returns the model to render. The config is
// returned whenever the binding file itself is sound, so that a caller
// can say where output would go.
func Load(root *os.Root, name string) (*Model, *Config, diag.List) {
	cfg, diags := LoadConfig(root, name)
	if len(diags) > 0 {
		return nil, nil, diags
	}

	src, err := readFile(root, filepath.FromSlash(cfg.Source), maxContractBytes)
	if err != nil {
		diags.Add(cfg.File, cfg.SourcePos.Line, cfg.SourcePos.Column, "source %q: %v", cfg.Source, err)

		return nil, cfg, diags
	}
	doc, diags := openapi.Parse(cfg.Source, src)
	if len(diags) > 0 {
		return nil, cfg, diags
	}

	model, diags := Normalize(cfg, doc)

	return model, cfg, diags
}
