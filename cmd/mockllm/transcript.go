package main

import (
	"fmt"

	"github.com/spf13/cobra"
)

func newTranscriptCmd(addr *string, jsonOut *bool) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "transcript",
		Short: "Manage transcripts",
	}
	cmd.AddCommand(
		newTranscriptListCmd(addr, jsonOut),
		newTranscriptInspectCmd(addr, jsonOut),
		newTranscriptSubscribeCmd(addr, jsonOut),
		newTranscriptExportCmd(addr, jsonOut),
		newTranscriptImportCmd(addr, jsonOut),
	)
	return cmd
}

func newTranscriptListCmd(addr *string, jsonOut *bool) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List registered transcripts",
		RunE: func(cmd *cobra.Command, args []string) error {
			out, err := clientNew(*addr).ListTranscripts()
			if err != nil {
				return err
			}
			printResult(out, *jsonOut)
			return nil
		},
	}
}

func newTranscriptInspectCmd(addr *string, jsonOut *bool) *cobra.Command {
	return &cobra.Command{
		Use:   "inspect <transcript_id>",
		Short: "Inspect transcript metadata",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			out, err := clientNew(*addr).GetTranscript(args[0])
			if err != nil {
				return err
			}
			printResult(out, *jsonOut)
			return nil
		},
	}
}

func newTranscriptSubscribeCmd(addr *string, jsonOut *bool) *cobra.Command {
	var sessionName string
	cmd := &cobra.Command{
		Use:   "subscribe <transcript_id>",
		Short: "Subscribe a new replay session to a transcript",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			out, err := clientNew(*addr).Subscribe(args[0], sessionName)
			if err != nil {
				return err
			}
			printResult(out, *jsonOut)
			return nil
		},
	}
	cmd.Flags().StringVar(&sessionName, "session-name", "", "Optional name for the replay session")
	return cmd
}

func newTranscriptExportCmd(addr *string, jsonOut *bool) *cobra.Command {
	var output string
	cmd := &cobra.Command{
		Use:   "export <transcript_id> --output transcript.json",
		Short: "Export a portable transcript document",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			data, err := clientNew(*addr).ExportTranscript(args[0])
			if err != nil {
				return err
			}
			if output == "" {
				fmt.Println(string(data))
				return nil
			}
			return mustFile(output, data)
		},
	}
	cmd.Flags().StringVar(&output, "output", "", "Output file path (default: stdout)")
	return cmd
}

func newTranscriptImportCmd(addr *string, jsonOut *bool) *cobra.Command {
	var noPreserve bool
	cmd := &cobra.Command{
		Use:   "import <transcript.json>",
		Short: "Import a transcript document",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			data, err := readFileArg(args[0])
			if err != nil {
				return err
			}
			out, err := clientNew(*addr).ImportTranscript(data, !noPreserve)
			if err != nil {
				return err
			}
			printResult(out, *jsonOut)
			return nil
		},
	}
	cmd.Flags().BoolVar(&noPreserve, "no-preserve-ids", false, "Assign a new transcript ID instead of preserving the original")
	return cmd
}
