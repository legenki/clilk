package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/legenki/clilk/internal/output"
)

var Version = "0.1.0-dev"

// ExitError signals a non-zero exit code when the command has already printed its output.
type ExitError struct {
	Code int
	Err  error
}

func (e *ExitError) Error() string {
	if e.Err != nil {
		return e.Err.Error()
	}
	return fmt.Sprintf("exit status %d", e.Code)
}

type rootOptions struct {
	jsonOut bool
	dir     string
}

func (o *rootOptions) projectDir() (string, error) {
	if o.dir != "" {
		return filepath.Abs(o.dir)
	}
	return os.Getwd()
}

func NewRootCmd() (*cobra.Command, *rootOptions) {
	opts := &rootOptions{}

	cmd := &cobra.Command{
		Use:           "clilk",
		Short:         "Command-Line Interface Linking Kit — declarative context & asset linking",
		Version:       Version,
		SilenceUsage:  true,
		SilenceErrors: true,
	}

	cmd.PersistentFlags().BoolVar(&opts.jsonOut, "json", false, "Output structured JSON")
	cmd.PersistentFlags().StringVarP(&opts.dir, "dir", "C", "", "Run as if started in this project directory")

	cmd.AddCommand(
		newInitCmd(opts),
		newAddCmd(opts),
		newProfileCmd(opts),
		newStatusCmd(opts),
		newDoctorCmd(opts),
		newCtxCmd(opts),
		newPageCmd(opts),
		newProcCmd(opts),
		newMCPCmd(opts),
		newAskCmd(opts),
		newBridgeCmd(opts),
	)

	return cmd, opts
}

// NormalizeArgs converts standalone "->" arrow tokens to "→" so pflag does not
// misinterpret "->" as a shorthand flag.
func NormalizeArgs(args []string) []string {
	out := make([]string, len(args))
	afterDashDash := false
	for i, a := range args {
		if a == "--" {
			afterDashDash = true
			out[i] = a
			continue
		}
		if !afterDashDash && a == "->" {
			out[i] = "→"
			continue
		}
		out[i] = a
	}
	return out
}

func Execute() int {
	cmd, opts := NewRootCmd()
	cmd.SetArgs(NormalizeArgs(os.Args[1:]))
	if err := cmd.Execute(); err != nil {
		var exitErr *ExitError
		if errors.As(err, &exitErr) {
			if exitErr.Err != nil {
				output.WriteError(cmd.OutOrStdout(), cmd.ErrOrStderr(), opts.jsonOut, exitErr.Err)
			}
			return exitErr.Code
		}
		output.WriteError(cmd.OutOrStdout(), cmd.ErrOrStderr(), opts.jsonOut, err)
		return 1
	}
	return 0
}
