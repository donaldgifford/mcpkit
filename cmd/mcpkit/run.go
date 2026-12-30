package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/donaldgifford/mcpkit/internal/gen"
	"github.com/donaldgifford/mcpkit/internal/gen/diag"
)

// The exit codes.
const (
	exitOK = 0
	// exitFindings is an input that is not valid, output that has
	// drifted, or a file generate will not replace.
	exitFindings = 1
	// exitUsage is a command line mcpkit cannot act on, or a file system
	// error.
	exitUsage = 2
)

const usage = `mcpkit generates typed MCP tool bindings from an OpenAPI contract.

Usage:
  mcpkit validate [-root dir] <bindings.hcl>
  mcpkit generate [-root dir] [-force] <bindings.hcl>
  mcpkit check    [-root dir] <bindings.hcl>
  mcpkit version

Commands:
  validate  check the binding file and the operations it selects
  generate  write the generated package
  check     compare the generated package with what generate would write,
            without writing; exits 1 when they differ
  version   print the version

The binding file's source and output paths are resolved inside the project
root, which is the binding file's directory unless -root says otherwise.
Nothing outside the root is read or written.

Exit status: 0 on success, 1 for an invalid input or drifted output,
2 for a command line that cannot be acted on.
`

// The commands that read a binding file.
const (
	cmdValidate = "validate"
	cmdGenerate = "generate"
	cmdCheck    = "check"
)

// The commands that read nothing.
const (
	cmdVersion = "version"
	cmdHelp    = "help"
)

// console is where the command prints. It remembers the first write that
// failed, so that a result nobody could read is not reported as success.
type console struct {
	stdout io.Writer
	stderr io.Writer
	err    error
}

func (c *console) outf(format string, args ...any) { c.write(c.stdout, format, args...) }

func (c *console) errf(format string, args ...any) { c.write(c.stderr, format, args...) }

func (c *console) write(w io.Writer, format string, args ...any) {
	if _, err := fmt.Fprintf(w, format, args...); err != nil && c.err == nil {
		c.err = err
	}
}

// run is the whole command. It returns the exit code.
func run(args []string, stdout, stderr io.Writer) int {
	c := &console{stdout: stdout, stderr: stderr}
	code := dispatch(c, args)
	if c.err != nil && code == exitOK {
		return exitUsage
	}

	return code
}

func dispatch(c *console, args []string) int {
	if len(args) == 0 {
		c.errf("%s", usage)

		return exitUsage
	}

	switch name := args[0]; name {
	case cmdValidate, cmdGenerate, cmdCheck:
		return generator(c, name, args[1:])
	case cmdVersion, "-" + cmdVersion, "--" + cmdVersion:
		c.outf("mcpkit %s (%s, %s)\n", version, commit, date)

		return exitOK
	case cmdHelp, "-h", "-" + cmdHelp, "--" + cmdHelp:
		c.outf("%s", usage)

		return exitOK
	default:
		c.errf("mcpkit: unknown command %q\n\n%s", name, usage)

		return exitUsage
	}
}

// generator runs one of the three commands that read a binding file.
func generator(c *console, name string, args []string) int {
	flags := flag.NewFlagSet("mcpkit "+name, flag.ContinueOnError)
	flags.SetOutput(c.stderr)
	rootDir := flags.String("root", "", "project root that source and output are resolved in (default: the binding file's directory)")
	force := false
	if name == cmdGenerate {
		flags.BoolVar(&force, "force", false, "replace generated files that were edited by hand")
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}

		return exitUsage
	}
	if flags.NArg() != 1 {
		c.errf("mcpkit %s: exactly one binding file is required\n", name)

		return exitUsage
	}

	root, file, err := openRoot(*rootDir, flags.Arg(0))
	if err != nil {
		c.errf("mcpkit %s: %v\n", name, err)

		return exitUsage
	}
	defer root.Close() //nolint:errcheck // nothing is written through the handle after the command

	model, cfg, diags := gen.Load(root, file)
	if len(diags) > 0 {
		return findings(c, diags)
	}
	files, err := gen.Render(model)
	if err != nil {
		c.errf("mcpkit %s: %v\n", name, err)

		return exitUsage
	}

	switch name {
	case cmdGenerate:
		return generate(c, root, cfg, files, force)
	case cmdCheck:
		return check(c, root, cfg, files)
	default:
		noun := "tools"
		if len(model.Tools) == 1 {
			noun = "tool"
		}
		c.outf("%s: valid: %d %s from %s\n", cfg.File, len(model.Tools), noun, cfg.Source)

		return exitOK
	}
}

// openRoot opens the project root and returns the binding file's path
// inside it.
func openRoot(rootDir, file string) (*os.Root, string, error) {
	if rootDir == "" {
		rootDir = filepath.Dir(file)
	}
	absRoot, err := filepath.Abs(rootDir)
	if err != nil {
		return nil, "", fmt.Errorf("root %s: %w", rootDir, err)
	}
	absFile, err := filepath.Abs(file)
	if err != nil {
		return nil, "", fmt.Errorf("%s: %w", file, err)
	}
	rel, err := filepath.Rel(absRoot, absFile)
	if err != nil || !filepath.IsLocal(rel) {
		return nil, "", fmt.Errorf("%s is not inside the root %s", file, rootDir)
	}

	root, err := os.OpenRoot(absRoot)
	if err != nil {
		return nil, "", fmt.Errorf("root %s: %w", rootDir, errors.Unwrap(err))
	}

	return root, rel, nil
}

func findings(c *console, diags diag.List) int {
	for _, d := range diags.Sorted() {
		c.errf("%s\n", d.String())
	}

	return exitFindings
}

func generate(c *console, root *os.Root, cfg *gen.Config, files []gen.File, force bool) int {
	statuses, written, err := gen.Write(root, cfg.Output, files, force)
	if err != nil {
		c.errf("mcpkit generate: %v\n", err)

		return exitUsage
	}
	if !written {
		for _, s := range statuses {
			switch s.State {
			case gen.StateForeign:
				c.errf("%s: error: the file exists and mcpkit did not generate it: move it out of the way\n", s.Path)
			case gen.StateEdited:
				c.errf("%s: error: the file was edited by hand since it was generated: "+
					"restore it, or run generate -force to replace it\n", s.Path)
			default:
			}
		}
		c.errf("mcpkit generate: nothing was written\n")

		return exitFindings
	}

	changed := 0
	for _, s := range statuses {
		if s.State != gen.StateCurrent {
			c.outf("wrote %s\n", s.Path)
			changed++
		}
	}
	if changed == 0 {
		c.outf("%s: up to date\n", cfg.Output)
	}

	return exitOK
}

func check(c *console, root *os.Root, cfg *gen.Config, files []gen.File) int {
	statuses, err := gen.Compare(root, cfg.Output, files)
	if err != nil {
		c.errf("mcpkit check: %v\n", err)

		return exitUsage
	}

	drifted := 0
	for _, s := range statuses {
		var problem string
		switch s.State {
		case gen.StateCurrent:
			continue
		case gen.StateMissing:
			problem = "the file is missing"
		case gen.StateStale:
			problem = "the file is out of date"
		case gen.StateEdited:
			problem = "the file was edited by hand since it was generated"
		case gen.StateForeign:
			problem = "the file exists and mcpkit did not generate it"
		}
		c.errf("%s: error: %s\n", s.Path, problem)
		drifted++
	}
	if drifted > 0 {
		c.errf("mcpkit check: %d of %d generated files differ from %s: run mcpkit generate\n", drifted, len(statuses), cfg.File)

		return exitFindings
	}
	c.outf("%s: up to date\n", cfg.Output)

	return exitOK
}
