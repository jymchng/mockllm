package main

import (
	"fmt"

	"github.com/spf13/cobra"
)

func newRecordCmd(addr *string, jsonOut *bool) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "record",
		Short: "Manage recording sessions",
	}
	cmd.AddCommand(
		newRecordStartCmd(addr, jsonOut),
		newRecordListCmd(addr, jsonOut),
		newRecordInspectCmd(addr, jsonOut),
		newRecordStopCmd(addr, jsonOut),
		newRecordCompileCmd(addr, jsonOut),
	)
	return cmd
}

func newRecordStartCmd(addr *string, jsonOut *bool) *cobra.Command {
	var (
		name      string
		providers []string
	)
	cmd := &cobra.Command{
		Use:   "start --name <name>",
		Short: "Start a new recording session",
		RunE: func(cmd *cobra.Command, args []string) error {
			if name == "" {
				return fmt.Errorf("--name is required")
			}
			req := map[string]any{"name": name}
			if len(providers) > 0 {
				req["providers"] = providers
			}
			out, err := clientNew(*addr).CreateRecording(req)
			if err != nil {
				return err
			}
			printResult(out, *jsonOut)
			if !*jsonOut {
				if recID, ok := out["recording_id"].(string); ok {
					fmt.Println("\nPoint your application at the proxy URLs above, then run the workflow to record.")
					fmt.Printf("Stop with: mockllm record stop %s\n", recID)
				}
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "Recording name (required)")
	cmd.Flags().StringSliceVar(&providers, "providers", []string{"openai", "anthropic"}, "Providers to record (comma separated)")
	return cmd
}

func newRecordListCmd(addr *string, jsonOut *bool) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List recordings",
		RunE: func(cmd *cobra.Command, args []string) error {
			out, err := clientNew(*addr).ListRecordings()
			if err != nil {
				return err
			}
			printResult(out, *jsonOut)
			return nil
		},
	}
}

func newRecordInspectCmd(addr *string, jsonOut *bool) *cobra.Command {
	return &cobra.Command{
		Use:   "inspect <recording_id>",
		Short: "Inspect a recording and its interactions",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c := clientNew(*addr)
			rec, err := c.GetRecording(args[0])
			if err != nil {
				return err
			}
			ints, err := c.ListInteractions(args[0])
			if err != nil {
				return err
			}
			if *jsonOut {
				printResult(map[string]any{"recording": rec, "interactions": ints}, true)
				return nil
			}
			printResult(rec, false)
			printValue(map[string]any{"interactions": ints}, 0)
			return nil
		},
	}
}

func newRecordStopCmd(addr *string, jsonOut *bool) *cobra.Command {
	return &cobra.Command{
		Use:   "stop <recording_id>",
		Short: "Stop a recording session",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			out, err := clientNew(*addr).StopRecording(args[0])
			if err != nil {
				return err
			}
			printResult(out, *jsonOut)
			if !*jsonOut {
				if id, ok := out["recording_id"].(string); ok {
					fmt.Printf("\nNext: mockllm record compile %s\n", id)
				}
			}
			return nil
		},
	}
}

func newRecordCompileCmd(addr *string, jsonOut *bool) *cobra.Command {
	var name string
	cmd := &cobra.Command{
		Use:   "compile <recording_id> --name <transcript_name>",
		Short: "Compile a stopped recording into a reusable transcript",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if name == "" {
				return fmt.Errorf("--name is required")
			}
			req := map[string]any{
				"name":                   name,
				"include_streaming":      true,
				"include_errors":         true,
				"validate_replayability": true,
			}
			out, err := clientNew(*addr).CompileRecording(args[0], req)
			if err != nil {
				return err
			}
			printResult(out, *jsonOut)
			if !*jsonOut {
				if tr, ok := out["transcript_id"].(string); ok {
					fmt.Printf("\nNext: mockllm transcript subscribe %s\n", tr)
				}
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "Transcript name (required)")
	return cmd
}
