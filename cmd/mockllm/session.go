package main

import (
	"github.com/spf13/cobra"
)

func newSessionCmd(addr *string, jsonOut *bool) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "session",
		Short: "Manage replay sessions",
	}
	cmd.AddCommand(
		newSessionListCmd(addr, jsonOut),
		newSessionResetCmd(addr, jsonOut),
		newSessionCloseCmd(addr, jsonOut),
		newSessionHistoryCmd(addr, jsonOut),
	)
	return cmd
}

func newSessionListCmd(addr *string, jsonOut *bool) *cobra.Command {
	var transcriptID string
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List replay sessions",
		RunE: func(cmd *cobra.Command, args []string) error {
			out, err := clientNew(*addr).ListSessions(transcriptID)
			if err != nil {
				return err
			}
			printResult(out, *jsonOut)
			return nil
		},
	}
	cmd.Flags().StringVar(&transcriptID, "transcript", "", "Filter by transcript ID")
	return cmd
}

func newSessionResetCmd(addr *string, jsonOut *bool) *cobra.Command {
	return &cobra.Command{
		Use:   "reset <session_id>",
		Short: "Reset a session cursor to the first interaction",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			out, err := clientNew(*addr).ResetSession(args[0])
			if err != nil {
				return err
			}
			printResult(out, *jsonOut)
			return nil
		},
	}
}

func newSessionCloseCmd(addr *string, jsonOut *bool) *cobra.Command {
	return &cobra.Command{
		Use:   "close <session_id>",
		Short: "Close a replay session",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			out, err := clientNew(*addr).CloseSession(args[0])
			if err != nil {
				return err
			}
			printResult(out, *jsonOut)
			return nil
		},
	}
}

func newSessionHistoryCmd(addr *string, jsonOut *bool) *cobra.Command {
	return &cobra.Command{
		Use:   "history <session_id>",
		Short: "Show a session's replay execution history",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			out, err := clientNew(*addr).SessionHistory(args[0])
			if err != nil {
				return err
			}
			printResult(out, *jsonOut)
			return nil
		},
	}
}
