package cli

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/legenki/clilk/internal/mcp"
	"github.com/legenki/clilk/internal/output"
)

func newMCPCmd(opts *rootOptions) *cobra.Command {
	var printConfig bool

	cmd := &cobra.Command{
		Use:   "mcp",
		Short: "Run CLILK as an MCP stdio server for external AI agents",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := opts.projectDir()
			if err != nil {
				return err
			}

			if printConfig {
				exe, err := os.Executable()
				if err != nil {
					exe = "clilk"
				}
				snippet := map[string]any{
					"mcpServers": map[string]any{
						"clilk": map[string]any{
							"command": exe,
							"args":    []string{"mcp", "-C", dir},
						},
					},
				}
				return output.WriteJSON(cmd.OutOrStdout(), snippet)
			}

			ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
			defer stop()

			srv := mcp.NewServer(dir, Version)
			return srv.Serve(ctx, cmd.InOrStdin(), cmd.OutOrStdout())
		},
	}

	cmd.Flags().BoolVar(&printConfig, "print-config", false, "Print a ready-to-paste MCP client JSON configuration snippet")
	return cmd
}
