package gen

import (
	"errors"
	"fmt"
	"go/token"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/gohcl"
	"github.com/hashicorp/hcl/v2/hclsyntax"

	"github.com/donaldgifford/mcpkit/internal/gen/diag"
)

// FormatVersion is the binding file format this generator reads.
const FormatVersion = "1"

// EffectRead is the only effect format 1 generates a tool for.
const EffectRead = "read"

const (
	// maxConfigBytes bounds the binding file.
	maxConfigBytes = 1 << 20
	// maxContractBytes bounds the OpenAPI document.
	maxContractBytes = 16 << 20
)

// toolName is what a tool may be called: a lower-case identifier that is
// also a valid MCP tool name.
var toolName = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

// packageName is what the generated package may be called.
var packageName = regexp.MustCompile(`^[a-z][a-z0-9]*$`)

// Config is a decoded and checked binding file.
type Config struct {
	// File is the binding file, relative to the project root and written
	// with forward slashes.
	File string
	// Package is the name of the generated Go package.
	Package string
	// Source is the OpenAPI document and Output the directory the
	// generated files go in. Both are relative to the project root and
	// stay inside it.
	Source string
	Output string
	// SourcePos is where source is written, for findings about the
	// document as a whole.
	SourcePos hcl.Pos
	// Tools are the tool blocks in file order.
	Tools []Tool
}

// Tool is one tool block.
type Tool struct {
	Name        string
	OperationID string
	Description string
	Permission  string
	Effect      string
	// Pos is where the block starts and OperationPos where its
	// operation_id is written.
	Pos          hcl.Pos
	OperationPos hcl.Pos
}

// fileSchema is the binding file as gohcl decodes it. Decoding rejects
// every attribute and block that has no field here.
type fileSchema struct {
	Version      *string         `hcl:"mcpkit_version,optional"`
	VersionRange hcl.Range       `hcl:"mcpkit_version,attr_range"`
	Bindings     []bindingsBlock `hcl:"bindings,block"`
	Tools        []toolBlock     `hcl:"tool,block"`
}

type bindingsBlock struct {
	Package      string    `hcl:"package"`
	Source       string    `hcl:"source"`
	Output       string    `hcl:"output"`
	Range        hcl.Range `hcl:",def_range"`
	PackageRange hcl.Range `hcl:"package,attr_range"`
	SourceRange  hcl.Range `hcl:"source,attr_range"`
	OutputRange  hcl.Range `hcl:"output,attr_range"`
}

type toolBlock struct {
	Name             string    `hcl:"name,label"`
	OperationID      string    `hcl:"operation_id"`
	Description      string    `hcl:"description"`
	Permission       string    `hcl:"permission"`
	Effect           string    `hcl:"effect"`
	Range            hcl.Range `hcl:",def_range"`
	NameRange        hcl.Range `hcl:"name,label_range"`
	OperationRange   hcl.Range `hcl:"operation_id,attr_range"`
	DescriptionRange hcl.Range `hcl:"description,attr_range"`
	PermissionRange  hcl.Range `hcl:"permission,attr_range"`
	EffectRange      hcl.Range `hcl:"effect,attr_range"`
}

// LoadConfig reads and checks the binding file at name, a path inside
// root. It reads no other file.
func LoadConfig(root *os.Root, name string) (*Config, diag.List) {
	file := filepath.ToSlash(name)
	src, err := readFile(root, name, maxConfigBytes)
	if err != nil {
		return nil, diag.List{{File: file, Message: err.Error()}}
	}

	return parseConfig(file, src)
}

// readFile reads a file inside root that is at most limit bytes long.
func readFile(root *os.Root, name string, limit int64) ([]byte, error) {
	f, err := root.Open(name)
	if err != nil {
		// Report the cause without the path: the finding names the file,
		// relative to the root.
		var pathErr *fs.PathError
		if errors.As(err, &pathErr) {
			return nil, pathErr.Err
		}

		return nil, err
	}
	defer f.Close() //nolint:errcheck // read-only

	src, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, fmt.Errorf("read: %w", err)
	}
	if int64(len(src)) > limit {
		return nil, fmt.Errorf("the file is larger than %d bytes", limit)
	}

	return src, nil
}

// parseConfig decodes and checks a binding file's source. file names it
// in findings.
func parseConfig(file string, src []byte) (*Config, diag.List) {
	parsed, hclDiags := hclsyntax.ParseConfig(src, file, hcl.InitialPos)
	if hclDiags.HasErrors() {
		return nil, fromHCL(file, hclDiags)
	}

	// A file in mcp-go-gen's format would otherwise be answered with one
	// finding per block it contains. Answer with the one that helps.
	// A failure of this look is not reported here: decoding below
	// reports the same problem with the rest.
	legacy, _, legacyDiags := parsed.Body.PartialContent(&hcl.BodySchema{
		Attributes: []hcl.AttributeSchema{{Name: "mcpgen_version"}},
	})
	if attr, isLegacy := legacy.Attributes["mcpgen_version"]; isLegacy && !legacyDiags.HasErrors() {
		var diags diag.List
		diags.Add(file, attr.Range.Start.Line, attr.Range.Start.Column,
			"mcpgen_version marks an mcp-go-gen file, which mcpkit does not read: "+
				`write the file in mcpkit format 1, with mcpkit_version = "1", one bindings block and one tool block per tool`)

		return nil, diags
	}

	var decoded fileSchema
	// A nil evaluation context means a variable, a function call or an
	// interpolation is an error: the file is data.
	if hclDiags = gohcl.DecodeBody(parsed.Body, nil, &decoded); hclDiags.HasErrors() {
		return nil, fromHCL(file, hclDiags)
	}

	c := &checker{file: file}
	cfg := c.config(&decoded)
	if len(c.diags) > 0 {
		return nil, c.diags
	}

	return cfg, nil
}

// fromHCL converts the parser's findings. Warnings are dropped: the
// parser issues none for this format.
func fromHCL(file string, in hcl.Diagnostics) diag.List {
	var out diag.List
	for _, d := range in {
		if d.Severity != hcl.DiagError {
			continue
		}
		message := d.Summary
		if d.Detail != "" {
			message += ": " + d.Detail
		}
		if d.Subject == nil {
			out.Add(file, 0, 0, "%s", message)

			continue
		}
		out.Add(file, d.Subject.Start.Line, d.Subject.Start.Column, "%s", message)
	}

	return out
}

// checker applies the rules gohcl cannot express.
type checker struct {
	file  string
	diags diag.List
}

func (c *checker) errorf(r hcl.Range, format string, args ...any) {
	c.diags.Add(c.file, r.Start.Line, r.Start.Column, format, args...)
}

func (c *checker) config(in *fileSchema) *Config {
	switch {
	case in.Version == nil:
		c.diags.Add(c.file, 1, 1, `mcpkit_version is required: add mcpkit_version = %q`, FormatVersion)
	case *in.Version != FormatVersion:
		c.errorf(in.VersionRange, "mcpkit_version %q is not supported: this mcpkit reads format %q", *in.Version, FormatVersion)
	}

	cfg := &Config{File: c.file}
	switch len(in.Bindings) {
	case 0:
		c.diags.Add(c.file, 1, 1, "a bindings block is required")
	case 1:
		c.bindings(cfg, &in.Bindings[0])
	default:
		c.errorf(in.Bindings[1].Range, "only one bindings block is allowed")
	}

	if len(in.Tools) == 0 {
		c.diags.Add(c.file, 1, 1, "at least one tool block is required")
	}
	declared := make(map[string]hcl.Range, len(in.Tools))
	for i := range in.Tools {
		t := &in.Tools[i]
		if first, dup := declared[t.Name]; dup {
			c.errorf(t.NameRange, "tool %q is already declared on line %d", t.Name, first.Start.Line)

			continue
		}
		declared[t.Name] = t.NameRange
		cfg.Tools = append(cfg.Tools, c.tool(t))
	}

	return cfg
}

func (c *checker) bindings(cfg *Config, b *bindingsBlock) {
	if !packageName.MatchString(b.Package) || token.IsKeyword(b.Package) {
		c.errorf(b.PackageRange, "package %q is not a Go package name: use lower-case letters and digits, starting with a letter", b.Package)
	}
	cfg.Package = b.Package

	cfg.Source = c.localPath(b.SourceRange, "source", b.Source)
	cfg.SourcePos = b.SourceRange.Start
	cfg.Output = c.localPath(b.OutputRange, "output", b.Output)
}

// localPath checks that p names something inside the project root and
// returns it cleaned, with forward slashes.
func (c *checker) localPath(r hcl.Range, what, p string) string {
	switch {
	case p == "":
		c.errorf(r, "%s must not be empty", what)
	case strings.Contains(p, "://"):
		c.errorf(r, "%s %q is a URL: only a local file inside the project root is read", what, p)
	case strings.Contains(p, `\`):
		c.errorf(r, "%s %q must use forward slashes", what, p)
	case path.IsAbs(p) || !filepath.IsLocal(filepath.FromSlash(p)):
		c.errorf(r, "%s %q must be a relative path that stays inside the project root", what, p)
	}

	return path.Clean(p)
}

func (c *checker) tool(t *toolBlock) Tool {
	if !toolName.MatchString(t.Name) {
		c.errorf(t.NameRange,
			"tool name %q is not valid: use lower-case letters, digits and underscores, starting with a letter, at most 64 characters", t.Name)
	}
	if t.OperationID == "" {
		c.errorf(t.OperationRange, "operation_id must not be empty")
	}
	if strings.TrimSpace(t.Description) == "" {
		c.errorf(t.DescriptionRange, "description must not be empty: it is what a model reads to choose the tool")
	}
	if strings.TrimSpace(t.Permission) != t.Permission || t.Permission == "" {
		c.errorf(t.PermissionRange, "permission must not be empty or padded with spaces")
	}
	if t.Effect != EffectRead {
		c.errorf(t.EffectRange, "effect %q is not supported: format %s generates tools with effect %q only", t.Effect, FormatVersion, EffectRead)
	}

	return Tool{
		Name:         t.Name,
		OperationID:  t.OperationID,
		Description:  strings.Join(strings.Fields(t.Description), " "),
		Permission:   t.Permission,
		Effect:       t.Effect,
		Pos:          t.Range.Start,
		OperationPos: t.OperationRange.Start,
	}
}
