package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"strconv"

	"github.com/spf13/cobra"

	"github.com/legenki/clilk/internal/browser"
	"github.com/legenki/clilk/internal/config"
	"github.com/legenki/clilk/internal/proc"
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
			var evalAllow []string
			cache := ""
			if cfg, err := config.Load(dir); err == nil && cfg.Contexts.Browser != nil {
				evalAllow = cfg.Contexts.Browser.EvalAllow
				cache = cfg.Contexts.Browser.Cache
			}
			return browser.RunBridge(context.Background(), browser.BridgeConfig{
				ProjectRoot: dir,
				WSURL:       wsURL,
				SocketPath:  socketPath,
				EvalAllow:   evalAllow,
				Cache:       cache,
			})
		},
	}

	browserCmd.Flags().StringVar(&host, "host", browser.DefaultHost, "Browser remote debugging host")
	browserCmd.Flags().IntVar(&port, "port", browser.DefaultPort, "Browser remote debugging port")
	browserCmd.Flags().StringVar(&socketPath, "socket", "", "Unix socket path for bridge server")

	var procSocket string
	var procPort int
	var procCwd string
	var procShellCmd string
	var procArgvJSON string
	var procEnvJSON string

	procCmd := &cobra.Command{
		Use:    "proc",
		Short:  "Run background devtap process supervisor",
		Hidden: true,
		Args:   cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := opts.projectDir()
			if err != nil {
				return err
			}
			if procSocket == "" {
				procSocket = proc.SocketPath(dir)
			}
			var argv []string
			if procArgvJSON != "" {
				if err := json.Unmarshal([]byte(procArgvJSON), &argv); err != nil {
					return fmt.Errorf("parse --argv: %w", err)
				}
			}
			var env map[string]string
			if procEnvJSON != "" {
				if err := json.Unmarshal([]byte(procEnvJSON), &env); err != nil {
					return fmt.Errorf("parse --env: %w", err)
				}
			}
			return proc.RunDaemon(context.Background(), proc.DaemonConfig{
				ProjectRoot: dir,
				SocketPath:  procSocket,
				Command:     argv,
				ShellCmd:    procShellCmd,
				Cwd:         procCwd,
				Port:        procPort,
				Env:         env,
			})
		},
	}

	procCmd.Flags().StringVar(&procSocket, "socket", "", "Unix socket path for proc supervisor")
	procCmd.Flags().IntVar(&procPort, "port", 0, "Expected TCP port")
	procCmd.Flags().StringVar(&procCwd, "cwd", "", "Working directory")
	procCmd.Flags().StringVar(&procShellCmd, "cmd", "", "Shell command string")
	procCmd.Flags().StringVar(&procArgvJSON, "argv", "", "JSON-encoded argv slice")
	procCmd.Flags().StringVar(&procEnvJSON, "env", "", "JSON-encoded environment variables")

	bridgeCmd.AddCommand(browserCmd, procCmd)
	return bridgeCmd
}
