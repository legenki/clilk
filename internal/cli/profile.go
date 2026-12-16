package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/legenki/clilk/internal/linker"
	"github.com/legenki/clilk/internal/output"
)

func newProfileCmd(opts *rootOptions) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "profile",
		Short: "Manage declarative symlink profiles",
	}

	cmd.AddCommand(
		newProfileApplyCmd(opts),
		newProfileUnlinkCmd(opts),
		newProfileListCmd(opts),
		newProfileStatusCmd(opts),
		newAddCmd(opts),
	)
	return cmd
}

func newProfileApplyCmd(opts *rootOptions) *cobra.Command {
	var dryRun bool
	var force bool
	var allowMissing bool

	cmd := &cobra.Command{
		Use:   "apply <name>",
		Short: "Apply symlinks defined in a profile",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := opts.projectDir()
			if err != nil {
				return err
			}
			res, err := linker.Apply(dir, args[0], linker.ApplyOptions{
				DryRun:       dryRun,
				Force:        force,
				AllowMissing: allowMissing,
			})
			if err != nil {
				return err
			}

			if opts.jsonOut {
				return output.WriteJSON(cmd.OutOrStdout(), res)
			}

			out := cmd.OutOrStdout()
			prefix := "Applied"
			if res.DryRun {
				prefix = "Dry-run"
			}
			_, _ = fmt.Fprintf(out, "%s profile %q (%d link(s)):\n", prefix, res.Profile, len(res.Actions))
			tw := output.NewTabWriter(out)
			for _, a := range res.Actions {
				_, _ = fmt.Fprintf(tw, "  %s\t%s → %s\n", a.Status, a.Local, a.Target)
				if a.Warning != "" {
					_, _ = fmt.Fprintf(tw, "  warn\t%s\n", a.Warning)
				}
			}
			_ = tw.Flush()
			if res.GitExcludeUpdated {
				_, _ = fmt.Fprintln(out, "Updated .git/info/exclude")
			}
			return nil
		},
	}

	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "Preview changes without modifying disk or state")
	cmd.Flags().BoolVar(&force, "force", false, "Replace unmanaged/conflicting symlinks or back up existing real paths")
	cmd.Flags().BoolVar(&allowMissing, "allow-missing", false, "Allow creating symlinks whose targets do not exist yet")
	return cmd
}

func newProfileUnlinkCmd(opts *rootOptions) *cobra.Command {
	var dryRun bool
	var all bool

	cmd := &cobra.Command{
		Use:   "unlink [name]",
		Short: "Safely remove managed symlinks for a profile",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := opts.projectDir()
			if err != nil {
				return err
			}
			profile := ""
			if len(args) == 1 {
				profile = args[0]
			}
			if !all && profile == "" {
				return fmt.Errorf("specify a profile name or pass --all")
			}

			res, err := linker.Unlink(dir, profile, linker.UnlinkOptions{
				DryRun: dryRun,
				All:    all,
			})
			if err != nil {
				return err
			}

			if opts.jsonOut {
				return output.WriteJSON(cmd.OutOrStdout(), res)
			}

			out := cmd.OutOrStdout()
			if len(res.Actions) == 0 {
				_, _ = fmt.Fprintln(out, "No managed links to unlink.")
				return nil
			}
			tw := output.NewTabWriter(out)
			for _, a := range res.Actions {
				line := fmt.Sprintf("%s → %s", a.Local, a.Target)
				if a.Message != "" {
					line += " (" + a.Message + ")"
				}
				_, _ = fmt.Fprintf(tw, "  %s\t%s\n", a.Status, line)
			}
			_ = tw.Flush()
			return nil
		},
	}

	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "Preview removals without modifying disk or state")
	cmd.Flags().BoolVar(&all, "all", false, "Unlink all active profiles")
	return cmd
}

func newProfileListCmd(opts *rootOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List configured profiles",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := opts.projectDir()
			if err != nil {
				return err
			}
			rep, err := linker.Status(dir)
			if err != nil {
				return err
			}

			if opts.jsonOut {
				return output.WriteJSON(cmd.OutOrStdout(), rep.Profiles)
			}

			out := cmd.OutOrStdout()
			if len(rep.Profiles) == 0 {
				_, _ = fmt.Fprintln(out, "No profiles configured. Add links with 'clilk add <local> <target> --profile <name>'.")
				return nil
			}
			tw := output.NewTabWriter(out)
			_, _ = fmt.Fprintln(tw, "PROFILE\tLINKS\tSTATE")
			for _, p := range rep.Profiles {
				st := "inactive"
				if p.Active {
					st = "active"
				}
				_, _ = fmt.Fprintf(tw, "%s\t%d\t%s\n", p.Name, p.LinkCount, st)
			}
			_ = tw.Flush()
			return nil
		},
	}
}

func newProfileStatusCmd(opts *rootOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show active profiles and managed link states",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runStatus(cmd, opts, false)
		},
	}
}
