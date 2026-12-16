package cli

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/spf13/cobra"

	"github.com/legenki/clilk/internal/agent"
	"github.com/legenki/clilk/internal/browser"
	"github.com/legenki/clilk/internal/config"
	"github.com/legenki/clilk/internal/output"
	"github.com/legenki/clilk/internal/proc"
	"github.com/legenki/clilk/internal/state"
)

type ctxListItem struct {
	Name        string            `json:"name"`
	Type        string            `json:"type"`
	State       string            `json:"state"`
	PID         int               `json:"pid,omitempty"`
	Socket      string            `json:"socket,omitempty"`
	SelectedURL string            `json:"selected_url,omitempty"`
	Meta        map[string]string `json:"meta,omitempty"`
}

func newCtxCmd(opts *rootOptions) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "ctx",
		Short: "Manage live session contexts (browser, agent, proc)",
	}

	cmd.AddCommand(
		newCtxListCmd(opts),
		newCtxAttachCmd(opts),
		newCtxDetachCmd(opts),
	)
	return cmd
}

func newCtxListCmd(opts *rootOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List currently attached contexts",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := opts.projectDir()
			if err != nil {
				return err
			}
			st, err := state.Load(dir)
			if err != nil {
				return err
			}

			names := make([]string, 0, len(st.Contexts))
			for k := range st.Contexts {
				names = append(names, k)
			}
			sort.Strings(names)

			items := make([]ctxListItem, 0, len(names))
			for _, name := range names {
				c := st.Contexts[name]
				item := ctxListItem{
					Name:   c.Name,
					Type:   c.Type,
					State:  "attached",
					PID:    c.PID,
					Socket: c.Socket,
					Meta:   c.Meta,
				}
				if c.Socket != "" {
					if c.Name == "proc" || c.Type == "devtap" {
						pc := proc.NewClient(c.Socket)
						hctx, cancel := context.WithTimeout(context.Background(), 1200*time.Millisecond)
						stResp, serr := pc.Status(hctx)
						cancel()
						if serr == nil && stResp.OK {
							if stResp.Running {
								item.State = "alive"
							} else {
								item.State = "exited"
							}
							item.SelectedURL = fmt.Sprintf("pid=%d gen=%d cmd=%s", stResp.ChildPID, stResp.Generation, stResp.Command)
						} else {
							item.State = "stale"
						}
					} else {
						client := browser.NewBridgeClient(c.Socket)
						hctx, cancel := context.WithTimeout(context.Background(), 1200*time.Millisecond)
						h, herr := client.Health(hctx)
						cancel()
						if herr == nil && h.OK {
							item.State = "alive"
							item.SelectedURL = h.SelectedURL
						} else {
							item.State = "stale"
						}
					}
				}
				items = append(items, item)
			}

			if opts.jsonOut {
				return output.WriteJSON(cmd.OutOrStdout(), items)
			}
			out := cmd.OutOrStdout()
			if len(items) == 0 {
				_, _ = fmt.Fprintln(out, "No contexts attached.")
				return nil
			}
			tw := output.NewTabWriter(out)
			_, _ = fmt.Fprintln(tw, "CONTEXT\tTYPE\tSTATE\tDETAIL")
			for _, it := range items {
				detail := it.SelectedURL
				if detail == "" && it.Meta != nil {
					switch {
					case it.Meta["mode"] == agent.ModeCLI:
						bin := it.Meta["binary"]
						if bin == "" {
							bin = it.Type
						}
						if m := it.Meta["model"]; m != "" {
							detail = fmt.Sprintf("cli (%s, model=%s)", bin, m)
						} else {
							detail = fmt.Sprintf("cli (%s)", bin)
						}
					case it.Meta["model"] != "":
						detail = fmt.Sprintf("model=%s (%s)", it.Meta["model"], it.Meta["base_url"])
					default:
						detail = it.Meta["ws_url"]
					}
				}
				_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", it.Name, it.Type, it.State, detail)
			}
			_ = tw.Flush()
			return nil
		},
	}
}

func newCtxAttachCmd(opts *rootOptions) *cobra.Command {
	var host string
	var port int
	var match string
	var launch bool
	var firefoxProfile string

	var model string
	var baseURL string
	var apiKeyEnv string

	var procCmdStr string
	var procCwd string
	var procWait bool
	var procTimeout time.Duration

	cmd := &cobra.Command{
		Use:   "attach <browser|agent|proc> [args...]",
		Short: "Attach a live session context (browser, agent, or proc/devtap)",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := opts.projectDir()
			if err != nil {
				return err
			}

			switch args[0] {
			case "browser":
				profile := firefoxProfile
				if profile == "" {
					if cfg, cerr := config.Load(dir); cerr == nil && cfg.Contexts.Browser != nil {
						profile = cfg.Contexts.Browser.Profile
					}
				}
				res, err := browser.Attach(dir, browser.AttachOptions{
					Host:    host,
					Port:    port,
					Match:   match,
					Launch:  launch,
					Profile: profile,
				})
				if err != nil {
					return err
				}
				if opts.jsonOut {
					return output.WriteJSON(cmd.OutOrStdout(), res)
				}
				out := cmd.OutOrStdout()
				if res.AlreadyAttached {
					_, _ = fmt.Fprintf(out, "Browser context already attached (%s, pid %d)\n", res.WSURL, res.PID)
				} else {
					_, _ = fmt.Fprintf(out, "Attached browser context (%s, pid %d)\n", res.WSURL, res.PID)
				}
				if res.SelectedTab != nil && res.SelectedTab.URL != "" {
					_, _ = fmt.Fprintf(out, "Selected tab: %s\n", res.SelectedTab.URL)
				}
				return nil

			case "agent":
				provider := ""
				if len(args) == 2 {
					provider = args[1]
				}
				res, err := agent.Attach(dir, agent.AttachOptions{
					Provider:  provider,
					Model:     model,
					BaseURL:   baseURL,
					APIKeyEnv: apiKeyEnv,
				})
				if err != nil {
					return err
				}
				if opts.jsonOut {
					return output.WriteJSON(cmd.OutOrStdout(), res)
				}
				out := cmd.OutOrStdout()
				if res.Mode == agent.ModeCLI {
					if res.Model != "" {
						_, _ = fmt.Fprintf(out, "Attached agent context: %s (cli: %s, model: %s)\n", res.Provider, res.Binary, res.Model)
					} else {
						_, _ = fmt.Fprintf(out, "Attached agent context: %s (cli: %s)\n", res.Provider, res.Binary)
					}
				} else {
					_, _ = fmt.Fprintf(out, "Attached agent context: %s (model: %s, base_url: %s)\n", res.Provider, res.Model, res.BaseURL)
				}
				if res.Warning != "" {
					_, _ = fmt.Fprintf(out, "warn: %s\n", res.Warning)
				}
				return nil

			case "proc", "devtap":
				res, err := proc.Up(dir, proc.UpOptions{
					Command:  args[1:],
					ShellCmd: procCmdStr,
					Cwd:      procCwd,
					Port:     port,
					Wait:     procWait,
					Timeout:  procTimeout,
				})
				if err != nil {
					return err
				}
				if opts.jsonOut {
					return output.WriteJSON(cmd.OutOrStdout(), res)
				}
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Attached proc context (%s, child pid %d)\n", res.Command, res.ChildPID)
				return nil

			default:
				return fmt.Errorf("unknown context %q (supported: browser, agent, proc)", args[0])
			}
		},
	}

	cmd.Flags().StringVar(&host, "host", "", "Firefox remote debugging host (default 127.0.0.1)")
	cmd.Flags().IntVar(&port, "port", 0, "Remote debugging port (browser) or expected TCP port (proc)")
	cmd.Flags().StringVar(&match, "match", "", "Immediately select tab matching URL or title substring")
	cmd.Flags().BoolVar(&launch, "launch", false, "Launch Firefox with --remote-debugging-port if not running (uses a dedicated dev profile)")
	cmd.Flags().StringVar(&firefoxProfile, "firefox-profile", "", "Profile for --launch: a directory, or 'default' for your everyday profile (not recommended)")

	cmd.Flags().StringVar(&model, "model", "", "Agent model name override")
	cmd.Flags().StringVar(&baseURL, "base-url", "", "Agent OpenAI-compatible API base URL override")
	cmd.Flags().StringVar(&apiKeyEnv, "api-key-env", "", "Environment variable name holding the agent API key")

	cmd.Flags().StringVar(&procCmdStr, "cmd", "", "Shell command string for proc context")
	cmd.Flags().StringVar(&procCwd, "cwd", "", "Working directory for proc context")
	cmd.Flags().BoolVar(&procWait, "wait", false, "Wait for proc --port to become ready")
	cmd.Flags().DurationVar(&procTimeout, "timeout", 15*time.Second, "Timeout when waiting for proc port")
	return cmd
}

func newCtxDetachCmd(opts *rootOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "detach <name>",
		Short: "Detach a live session context",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := opts.projectDir()
			if err != nil {
				return err
			}

			switch args[0] {
			case "browser":
				res, err := browser.Detach(dir)
				if err != nil {
					return err
				}
				if opts.jsonOut {
					return output.WriteJSON(cmd.OutOrStdout(), res)
				}
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), res.Message)
				return nil

			case "agent":
				res, err := agent.Detach(dir)
				if err != nil {
					return err
				}
				if opts.jsonOut {
					return output.WriteJSON(cmd.OutOrStdout(), res)
				}
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), res.Message)
				return nil

			case "proc", "devtap":
				res, err := proc.Down(dir)
				if err != nil {
					return err
				}
				if opts.jsonOut {
					return output.WriteJSON(cmd.OutOrStdout(), res)
				}
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), res.Message)
				return nil

			default:
				return fmt.Errorf("unknown context %q (supported: browser, agent, proc)", args[0])
			}
		},
	}
}
