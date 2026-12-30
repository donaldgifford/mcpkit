// Package main is the mcpkit command, which checks a binding file and
// generates typed MCP tool bindings from the OpenAPI contract it names.
// The work is in internal/gen; this package only reads the command line
// and prints the result.
package main

import "os"

// Set by the release build.
var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}
