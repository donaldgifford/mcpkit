// Package main is the entry point for the mcpkit CLI, which validates
// binding inputs and generates typed MCP tool registrations.
package main

import (
	"fmt"
	"log/slog"
	"os"
)

var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
)

func main() {
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stdout, nil)))
	if err := run(); err != nil {
		slog.Error("fatal", "err", err)
		os.Exit(1)
	}
}

func run() error {
	fmt.Printf("mcpkit %s (%s, %s)\n", version, commit, date)
	return nil
}
