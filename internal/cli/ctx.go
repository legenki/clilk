package cli

import (
	"fmt"
	"sort"

	"github.com/spf13/cobra"

	"clilk/internal/output"
	"clilk/internal/state"
)

func newCtxCmd(opts *rootOptions) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "ctx",
		Short: "Manage live session contexts (browser, agent)",
	}

	listCmd := &cobra.Command{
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
			list := make([]state.AttachedContext, 0, len(names))
			for _, name := range names {
				list = append(list, st.Contexts[name])
			}

			if opts.jsonOut {
				return output.WriteJSON(cmd.OutOrStdout(), list)
			}
			out := cmd.OutOrStdout()
			if len(list) == 0 {
				_, _ = fmt.Fprintln(out, "No contexts attached.")
				return nil
			}
			tw := output.NewTabWriter(out)
			_, _ = fmt.Fprintln(tw, "CONTEXT\tTYPE\tSOCKET")
			for _, c := range list {
				_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\n", c.Name, c.Type, c.Socket)
			}
			_ = tw.Flush()
			return nil
		},
	}

	attachCmd := &cobra.Command{
		Use:   "attach <browser|agent> [args...]",
		Short: "Attach a live session context (Phase 2)",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return fmt.Errorf("ctx attach %q is planned for Phase 2 (Firefox WebDriver BiDi bridge / agent context)", args[0])
		},
	}

	detachCmd := &cobra.Command{
		Use:   "detach <name>",
		Short: "Detach a live session context (Phase 2)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return fmt.Errorf("ctx detach %q is planned for Phase 2 (Firefox WebDriver BiDi bridge / agent context)", args[0])
		},
	}

	cmd.AddCommand(listCmd, attachCmd, detachCmd)
	return cmd
}
