package readers_test

import (
	"bytes"
	"os"
	"testing"

	"github.com/donaldgifford/mcpkit/examples/readers"
)

// TestRunTranscript runs the example and compares what it prints with the
// recorded transcript. To record a new one after a deliberate change:
//
//	go run ./examples/readers/cmd/readers > examples/readers/testdata/transcript.txt
func TestRunTranscript(t *testing.T) {
	t.Parallel()

	want, err := os.ReadFile("testdata/transcript.txt")
	if err != nil {
		t.Fatalf("reading the recorded transcript: %v", err)
	}

	var got bytes.Buffer
	if err := readers.Run(t.Context(), &got); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if !bytes.Equal(got.Bytes(), want) {
		t.Errorf("Run() printed:\n%s\nwant:\n%s", got.Bytes(), want)
	}
}
