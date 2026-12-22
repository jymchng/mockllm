package main

import (
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"
)

func newReplayCmd(addr *string, jsonOut *bool) *cobra.Command {
	var (
		transcriptID string
		sessionID    string
	)
	cmd := &cobra.Command{
		Use:   "replay --transcript <transcript_id>",
		Short: "Subscribe (or attach) and print replay configuration for an application",
		RunE: func(cmd *cobra.Command, args []string) error {
			if transcriptID == "" {
				return fmt.Errorf("--transcript is required")
			}
			c := clientNew(*addr)
			var out map[string]any
			if sessionID == "" {
				sub, err := c.Subscribe(transcriptID, "cli-replay")
				if err != nil {
					return err
				}
				out = sub
			} else {
				sess, err := c.GetSession(sessionID)
				if err != nil {
					return err
				}
				out = map[string]any{
					"transcript_id": sess["transcript_id"],
					"session_id":    sess["session_id"],
					"status":        sess["status"],
				}
			}
			printResult(out, *jsonOut)
			if !*jsonOut {
				sid, _ := out["session_id"].(string)
				fmt.Println("\nConfigure your application:")
				fmt.Println("  OpenAI:    OPENAI_BASE_URL=" + strings.TrimSuffix(*addr, "/") + "/openai/v1")
				fmt.Println("  Anthropic: ANTHROPIC_BASE_URL=" + strings.TrimSuffix(*addr, "/") + "/anthropic")
				fmt.Println("Headers (or env supported by your client):")
				fmt.Println("  " + "X-Mock-Transcript-ID: " + transcriptID)
				fmt.Println("  " + "X-Mock-Session-ID: " + sid)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&transcriptID, "transcript", "", "Transcript ID to subscribe to (required)")
	cmd.Flags().StringVar(&sessionID, "session", "", "Attach to an existing replay session instead of creating one")
	return cmd
}

func readFileArg(path string) ([]byte, error) {
	return os.ReadFile(path)
}
