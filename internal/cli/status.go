package cli

import (
	"fmt"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"clilk/internal/linker"
	"clilk/internal/output"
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
				_, _ = fmt.Fprintf(tw, "  %s\t%s\n", c.Name, c.Type)
			}
			_ = tw.Flush()
		}
	}
	return nil
}
