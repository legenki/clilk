package cli

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/legenki/clilk/internal/browser"
	"github.com/legenki/clilk/internal/linker"
	"github.com/legenki/clilk/internal/output"
	"github.com/legenki/clilk/internal/proc"
)

func newStatusCmd(opts *rootOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show active profiles, managed links, and attached contexts",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runStatus(cmd, opts, true)
		},
	}
}

func runStatus(cmd *cobra.Command, opts *rootOptions, includeContexts bool) error {
	dir, err := opts.projectDir()
	if err != nil {
		return err
	}
	rep, err := linker.Status(dir)
	if err != nil {
		return err
	}

	if opts.jsonOut {
		return output.WriteJSON(cmd.OutOrStdout(), rep)
	}

	out := cmd.OutOrStdout()
	active := "none"
	if len(rep.ActiveProfiles) > 0 {
		active = strings.Join(rep.ActiveProfiles, ", ")
	}
	_, _ = fmt.Fprintf(out, "Active profiles: %s\n", active)

	if len(rep.Links) == 0 {
		_, _ = fmt.Fprintln(out, "Managed links:   none")
	} else {
		_, _ = fmt.Fprintln(out, "\nManaged links:")
		tw := output.NewTabWriter(out)
		_, _ = fmt.Fprintln(tw, "  STATE\tPROFILE\tLINK")
		for _, l := range rep.Links {
			target := l.ExpectedTarget
			if l.ActualTarget != "" && l.ActualTarget != l.ExpectedTarget {
				target = fmt.Sprintf("%s (actual: %s)", l.ExpectedTarget, l.ActualTarget)
			}
			_, _ = fmt.Fprintf(tw, "  %s\t%s\t%s → %s\n", l.State, l.Profile, l.Local, target)
		}
		_ = tw.Flush()
	}

	if includeContexts {
		if len(rep.Contexts) == 0 {
			_, _ = fmt.Fprintln(out, "\nAttached contexts: none")
		} else {
			_, _ = fmt.Fprintln(out, "\nAttached contexts:")
			names := make([]string, 0, len(rep.Contexts))
			for k := range rep.Contexts {
				names = append(names, k)
			}
			sort.Strings(names)
			tw := output.NewTabWriter(out)
			for _, name := range names {
				c := rep.Contexts[name]
				detail := c.Type
				if c.Socket != "" {
					if c.Name == "proc" || c.Type == "devtap" {
						pc := proc.NewClient(c.Socket)
						hctx, cancel := context.WithTimeout(context.Background(), 1200*time.Millisecond)
						stResp, serr := pc.Status(hctx)
						cancel()
						if serr == nil && stResp.OK {
							stateLabel := "exited"
							if stResp.Running {
								stateLabel = fmt.Sprintf("running pid %d", stResp.ChildPID)
							}
							detail = fmt.Sprintf("%s (%s, gen %d, %d errors)", c.Type, stateLabel, stResp.Generation, stResp.ErrorCount)
						} else {
							detail = fmt.Sprintf("%s (stale)", c.Type)
						}
					} else {
						client := browser.NewBridgeClient(c.Socket)
						hctx, cancel := context.WithTimeout(context.Background(), 1200*time.Millisecond)
						h, herr := client.Health(hctx)
						cancel()
						if herr == nil && h.OK {
							if h.SelectedURL != "" {
								detail = fmt.Sprintf("%s (alive → %s)", c.Type, h.SelectedURL)
							} else {
								detail = fmt.Sprintf("%s (alive)", c.Type)
							}
						} else {
							detail = fmt.Sprintf("%s (stale)", c.Type)
						}
					}
				} else if c.Meta != nil && c.Meta["mode"] == "cli" {
					if m := c.Meta["model"]; m != "" {
						detail = fmt.Sprintf("%s (cli, model: %s)", c.Type, m)
					} else {
						detail = fmt.Sprintf("%s (cli)", c.Type)
					}
				} else if c.Meta != nil && c.Meta["model"] != "" {
					detail = fmt.Sprintf("%s (model: %s)", c.Type, c.Meta["model"])
				}
				_, _ = fmt.Fprintf(tw, "  %s\t%s\n", c.Name, detail)
			}
			_ = tw.Flush()
		}
	}
	return nil
}
