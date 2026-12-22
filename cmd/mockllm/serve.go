package main

import (
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/jymchng/mockllm/internal/app"
	"github.com/jymchng/mockllm/internal/config"
)

func newServeCmd() *cobra.Command {
	var (
		configPath string
		port       int
	)
	cmd := &cobra.Command{
		Use:   "serve",
		Short: "Run the MockLLM HTTP server",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load(configPath)
			if err != nil {
				return err
			}
			if port > 0 {
				cfg.Server.Port = port
			}
			application, err := app.New(cfg)
			if err != nil {
				return err
			}

			runErr := make(chan error, 1)
			go func() {
				if err := application.Server.Run(); err != nil {
					runErr <- err
				}
			}()

			sigCh := make(chan os.Signal, 1)
			signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

			select {
			case err := <-runErr:
				_ = application.Close()
				return err
			case sig := <-sigCh:
				fmt.Fprintf(os.Stderr, "received %s, shutting down gracefully...\n", sig)
				if err := application.Close(); err != nil {
					slog.Warn("shutdown completed with errors", "error", err)
				}
				return nil
			}
		},
	}
	cmd.Flags().StringVar(&configPath, "config", "configs/config.yaml", "Path to the configuration file (empty = built-in defaults)")
	cmd.Flags().IntVar(&port, "port", 0, "Override server.port")
	return cmd
}

func newVersionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the MockLLM version",
		RunE: func(cmd *cobra.Command, args []string) error {
			fmt.Printf("mockllm %s (go runtime compatible)\n", Version)
			return nil
		},
	}
}

func newHealthCmd(addr *string, jsonOut *bool) *cobra.Command {
	return &cobra.Command{
		Use:   "health",
		Short: "Check server health",
		RunE: func(cmd *cobra.Command, args []string) error {
			out, err := clientNew(*addr).Health()
			if err != nil {
				return err
			}
			printResult(out, *jsonOut)
			return nil
		},
	}
}
