// Command mockllm is the MockLLM binary: a deterministic LLM mock server
// with transparent recording, transcript generation, and replay.
package main

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"
)

// Version is the MockLLM release version, set by release builds via -ldflags.
var Version = "dev"

func main() {
	root := newRootCmd()
	if err := root.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func newRootCmd() *cobra.Command {
	var (
		addr    string
		jsonOut bool
	)
	root := &cobra.Command{
		Use:          "mockllm",
		Short:        "Deterministic LLM mock server, recording & transcript replay platform",
		Long:         "MockLLM records real OpenAI/Anthropic interactions and replays them deterministically without contacting the original provider.",
		SilenceUsage: true,
		Version:      Version,
	}
	root.PersistentFlags().StringVar(&addr, "addr", "http://localhost:8080", "Base URL of a running MockLLM server")
	root.PersistentFlags().BoolVar(&jsonOut, "json", false, "Print raw JSON output")

	root.AddCommand(
		newServeCmd(),
		newVersionCmd(),
		newHealthCmd(&addr, &jsonOut),
		newRecordCmd(&addr, &jsonOut),
		newTranscriptCmd(&addr, &jsonOut),
		newReplayCmd(&addr, &jsonOut),
		newSessionCmd(&addr, &jsonOut),
	)
	return root
}
