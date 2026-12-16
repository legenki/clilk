package cli

import (
	"context"
	"fmt"
	"net"
	"strconv"

	"github.com/spf13/cobra"

	"clilk/internal/browser"
)

func newBridgeCmd(opts *rootOptions) *cobra.Command {
	bridgeCmd := &cobra.Command{
		Use:    "_bridge",
		Short:  "Internal background context bridge",
		Hidden: true,
	}

	var host string
	var port int
	var socketPath string

	browserCmd := &cobra.Command{
		Use:    "browser",
		Short:  "Run background Firefox WebDriver BiDi bridge",
		Hidden: true,
		Args:   cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := opts.projectDir()
			if err != nil {
				return err
			}
			if host == "" {
				host = browser.DefaultHost
			}
			if port <= 0 {
				port = browser.DefaultPort
			}
			if socketPath == "" {
				socketPath = browser.SocketPath(dir)
			}
			wsURL := fmt.Sprintf("ws://%s/session", net.JoinHostPort(host, strconv.Itoa(port)))
			return browser.RunBridge(context.Background(), browser.BridgeConfig{
				ProjectRoot: dir,
				WSURL:       wsURL,
				SocketPath:  socketPath,
			})
		},
	}

	browserCmd.Flags().StringVar(&host, "host", browser.DefaultHost, "Browser remote debugging host")
	browserCmd.Flags().IntVar(&port, "port", browser.DefaultPort, "Browser remote debugging port")
	browserCmd.Flags().StringVar(&socketPath, "socket", "", "Unix socket path for bridge server")

	bridgeCmd.AddCommand(browserCmd)
	return bridgeCmd
}
