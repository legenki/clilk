package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/legenki/clilk/internal/doctor"
	"github.com/legenki/clilk/internal/output"
)

func newDoctorCmd(opts *rootOptions) *cobra.Command {
	var fix bool

	cmd := &cobra.Command{
		Use:   "doctor",
		Short: "Diagnose symlinks, git exclude, Vite/Docker compatibility, and config health",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := opts.projectDir()
			if err != nil {
				return err
			}
			rep, err := doctor.Run(dir, fix)
			if err != nil {
				return err
			}

			if opts.jsonOut {
				if err := output.WriteJSON(cmd.OutOrStdout(), rep); err != nil {
					return err
				}
			} else {
				out := cmd.OutOrStdout()
				tw := output.NewTabWriter(out)
				for _, iss := range rep.Issues {
					tag := iss.Severity
					if iss.Fixed {
						tag = "fixed"
					}
					loc := iss.Check
					if iss.Path != "" {
						loc = fmt.Sprintf("%s (%s)", iss.Check, iss.Path)
					}
					_, _ = fmt.Fprintf(tw, "  [%s]\t%s\t%s\n", tag, loc, iss.Message)
					if iss.Suggestion != "" && !iss.Fixed && iss.Severity != doctor.SeverityOK {
						_, _ = fmt.Fprintf(tw, "  \t\t→ %s\n", iss.Suggestion)
					}
				}
				_ = tw.Flush()
				_, _ = fmt.Fprintf(out, "\nSummary: %d ok, %d warn, %d error, %d fixed\n",
					rep.Summary.OK, rep.Summary.Warn, rep.Summary.Error, rep.Summary.Fixed)
			}

			if !rep.Healthy {
				return &ExitError{Code: 1}
			}
			return nil
		},
	}

	cmd.Flags().BoolVar(&fix, "fix", false, "Attempt safe automatic fixes for repairable issues")
	return cmd
}
