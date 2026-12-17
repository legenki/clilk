package cli

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/legenki/clilk/internal/output"
	"github.com/legenki/clilk/internal/proc"
)

func newProcCmd(opts *rootOptions) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "proc",
		Aliases: []string{"devtap"},
		Short:   "Manage a supervised local dev server & log ring buffer (alias: devtap)",
	}

	cmd.AddCommand(
		newProcUpCmd(opts),
		newProcDownCmd(opts),
		newProcStatusCmd(opts),
		newProcLogsCmd(opts),
		newProcRestartCmd(opts),
		newProcWaitPortCmd(opts),
	)
	return cmd
}

func newProcUpCmd(opts *rootOptions) *cobra.Command {
	var shellCmd string
	var port int
	var cwd string
	var wait bool
	var timeout time.Duration

	cmd := &cobra.Command{
		Use:   "up [-- <command> [args...]]",
		Short: "Start a supervised local dev process with log ring buffer",
		Args:  cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := opts.projectDir()
			if err != nil {
				return err
			}
			res, err := proc.Up(dir, proc.UpOptions{
				Command:  args,
				ShellCmd: shellCmd,
				Cwd:      cwd,
				Port:     port,
				Wait:     wait,
				Timeout:  timeout,
			})
			if err != nil {
				return err
			}
			if opts.jsonOut {
				return output.WriteJSON(cmd.OutOrStdout(), res)
			}
			out := cmd.OutOrStdout()
			_, _ = fmt.Fprintf(out, "Started proc (%s, child pid %d)\n", res.Command, res.ChildPID)
			if res.Port > 0 {
				ready := "starting"
				if res.PortListening {
					ready = "listening"
				}
				_, _ = fmt.Fprintf(out, "Port %d: %s\n", res.Port, ready)
			}
			return nil
		},
	}

	cmd.Flags().StringVar(&shellCmd, "cmd", "", "Shell command string to execute via /bin/sh -c")
	cmd.Flags().IntVar(&port, "port", 0, "Expected TCP port (used by status and --wait)")
	cmd.Flags().StringVar(&cwd, "cwd", "", "Working directory relative to project root")
	cmd.Flags().BoolVar(&wait, "wait", false, "Wait until --port is accepting TCP connections (fails fast on crash)")
	cmd.Flags().DurationVar(&timeout, "timeout", 15*time.Second, "Timeout when --wait is enabled")
	return cmd
}

func newProcDownCmd(opts *rootOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "down",
		Short: "Stop the managed process group and detach proc context",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := opts.projectDir()
			if err != nil {
				return err
			}
			res, err := proc.Down(dir)
			if err != nil {
				return err
			}
			if opts.jsonOut {
				return output.WriteJSON(cmd.OutOrStdout(), res)
			}
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), res.Message)
			return nil
		},
	}
}

func newProcStatusCmd(opts *rootOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show live status of the managed dev process",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := opts.projectDir()
			if err != nil {
				return err
			}
			client, _, err := proc.ConnectedClient(dir)
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			st, err := client.Status(ctx)
			if err != nil {
				return err
			}
			if opts.jsonOut {
				return output.WriteJSON(cmd.OutOrStdout(), st)
			}
			out := cmd.OutOrStdout()
			stateStr := "exited"
			if st.Running {
				stateStr = fmt.Sprintf("running (pid %d, uptime %.1fs)", st.ChildPID, st.UptimeSec)
			} else if st.ExitCode != nil {
				stateStr = fmt.Sprintf("exited (code %d)", *st.ExitCode)
			}
			_, _ = fmt.Fprintf(out, "Process:    %s\n", stateStr)
			_, _ = fmt.Fprintf(out, "Command:    %s\n", st.Command)
			_, _ = fmt.Fprintf(out, "Generation: %d\n", st.Generation)
			if st.Port > 0 {
				_, _ = fmt.Fprintf(out, "Port %d:  listening=%v\n", st.Port, st.PortListening)
			}
			_, _ = fmt.Fprintf(out, "Logs:       %d total (%d errors)\n", st.LogCount, st.ErrorCount)
			return nil
		},
	}
}

func newProcLogsCmd(opts *rootOptions) *cobra.Command {
	var errorsOnly bool
	var stream string
	var sinceRestart bool
	var limit int
	var clear bool
	var raw bool

	cmd := &cobra.Command{
		Use:   "logs",
		Short: "Read buffered stdout/stderr logs from the managed dev process",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := opts.projectDir()
			if err != nil {
				return err
			}
			client, _, err := proc.ConnectedClient(dir)
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			res, err := client.Logs(ctx, proc.LogQueryRequest{
				ErrorsOnly:   errorsOnly,
				Stream:       stream,
				SinceRestart: sinceRestart,
				Limit:        limit,
				Clear:        clear,
				Raw:          raw,
			})
			if err != nil {
				return err
			}
			if opts.jsonOut {
				return output.WriteJSON(cmd.OutOrStdout(), res)
			}
			out := cmd.OutOrStdout()
			if res.Grouped {
				if len(res.Problems) == 0 {
					_, _ = fmt.Fprintln(out, "No errors in the dev server output.")
					return nil
				}
				for _, p := range res.Problems {
					times := ""
					if p.Count > 1 {
						times = fmt.Sprintf("  (x%d)", p.Count)
					}
					_, _ = fmt.Fprintf(out, "%s [%s] %s%s\n", p.FirstSeen.Local().Format("15:04:05"), p.Kind, p.Text, times)
					if p.Context != "" {
						_, _ = fmt.Fprintf(out, "    while: %s\n", p.Context)
					}
					for _, f := range p.Frames {
						_, _ = fmt.Fprintf(out, "    at %s\n", f)
					}
					if p.OmittedFrames > 0 {
						_, _ = fmt.Fprintf(out, "    (%d library frames omitted, --raw for all)\n", p.OmittedFrames)
					}
				}
				return nil
			}
			if len(res.Entries) == 0 {
				_, _ = fmt.Fprintln(out, "No matching log entries buffered.")
				return nil
			}
			tw := output.NewTabWriter(out)
			for _, e := range res.Entries {
				_, _ = fmt.Fprintf(tw, "%s\t[g%d %s:%s]\t%s\n",
					e.Timestamp.Local().Format("15:04:05"), e.Generation, e.Stream, strings.ToUpper(e.Level), e.Text)
			}
			_ = tw.Flush()
			return nil
		},
	}

	cmd.Flags().BoolVar(&errorsOnly, "errors", false, "Show only errors, folded into problems (one per traceback / stack trace)")
	cmd.Flags().BoolVar(&raw, "raw", false, "With --errors: show error lines one by one instead of problems")
	cmd.Flags().StringVar(&stream, "stream", "", "Filter by stream: stdout or stderr")
	cmd.Flags().BoolVar(&sinceRestart, "since-restart", false, "Show only logs from the current restart generation")
	cmd.Flags().IntVar(&limit, "limit", 100, "Maximum number of recent lines to return (0 for all)")
	cmd.Flags().BoolVar(&clear, "clear", false, "Clear buffered logs after reading")
	return cmd
}

func newProcRestartCmd(opts *rootOptions) *cobra.Command {
	var clearLogs bool
	var wait bool
	var timeout time.Duration

	cmd := &cobra.Command{
		Use:   "restart",
		Short: "Cleanly restart the managed process group and increment generation",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := opts.projectDir()
			if err != nil {
				return err
			}
			client, _, err := proc.ConnectedClient(dir)
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(context.Background(), timeout+10*time.Second)
			defer cancel()

			st, err := client.Restart(ctx, clearLogs)
			if err != nil {
				return err
			}
			if wait && st.Port > 0 {
				if _, werr := client.WaitPort(ctx, st.Port, timeout); werr != nil {
					return werr
				}
				if fresh, ferr := client.Status(ctx); ferr == nil {
					st = fresh
				}
			}

			if opts.jsonOut {
				return output.WriteJSON(cmd.OutOrStdout(), st)
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Restarted proc (generation %d, child pid %d)\n", st.Generation, st.ChildPID)
			return nil
		},
	}

	cmd.Flags().BoolVar(&clearLogs, "clear-logs", false, "Clear buffered logs before restarting")
	cmd.Flags().BoolVar(&wait, "wait", false, "Wait until configured port is accepting connections")
	cmd.Flags().DurationVar(&timeout, "timeout", 15*time.Second, "Timeout when --wait is enabled")
	return cmd
}

func newProcWaitPortCmd(opts *rootOptions) *cobra.Command {
	var timeout time.Duration

	cmd := &cobra.Command{
		Use:   "wait-port [port]",
		Short: "Wait for a TCP port to accept connections (fails fast if managed process crashes)",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := opts.projectDir()
			if err != nil {
				return err
			}
			port := 0
			if len(args) == 1 {
				p, convErr := strconv.Atoi(args[0])
				if convErr != nil || p <= 0 {
					return fmt.Errorf("invalid port %q", args[0])
				}
				port = p
			}
			client, _, err := proc.ConnectedClient(dir)
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(context.Background(), timeout+2*time.Second)
			defer cancel()

			res, err := client.WaitPort(ctx, port, timeout)
			if err != nil {
				return err
			}
			if opts.jsonOut {
				return output.WriteJSON(cmd.OutOrStdout(), res)
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Port %d ready in %.0fms\n", res.Port, res.ElapsedMs)
			return nil
		},
	}

	cmd.Flags().DurationVar(&timeout, "timeout", 15*time.Second, "Maximum time to wait for port")
	return cmd
}
