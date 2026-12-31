// Command readers runs the readers example and prints what happened.
//
//	go run ./examples/readers/cmd/readers
package main

import (
	"context"
	"fmt"
	"os"

	"github.com/donaldgifford/mcpkit/examples/readers"
)

func main() {
	if err := readers.Run(context.Background(), os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "readers:", err)
		os.Exit(1)
	}
}
