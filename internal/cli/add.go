package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/legenki/clilk/internal/config"
	"github.com/legenki/clilk/internal/output"
)

type addResult struct {
	Profile string `json:"profile"`
	Local   string `json:"local"`
	Target  string `json:"target"`
}

func newAddCmd(opts *rootOptions) *cobra.Command {
	var profile string

	cmd := &cobra.Command{
		Use:   "add <local> [->] <target>",
		Short: "Add a declarative link to a profile in clilk.yaml",
		Args:  cobra.RangeArgs(2, 3),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := opts.projectDir()
			if err != nil {
				return err
			}

			rawLocal, target, err := config.ParseAddArgs(args)
			if err != nil {
				return err
			}
			normLocal, err := config.NormalizeLocalPath(rawLocal)
			if err != nil {
				return err
			}
			if err := config.ValidateProfileName(profile); err != nil {
				return err
			}

			cfg, err := config.Load(dir)
			if err != nil {
				return err
			}
			if cfg.Profiles[profile] == nil {
				cfg.Profiles[profile] = map[string]string{}
			}
			cfg.Profiles[profile][normLocal] = target

			if err := config.Save(dir, cfg); err != nil {
				return err
			}

			res := addResult{
				Profile: profile,
				Local:   normLocal,
				Target:  target,
			}
			if opts.jsonOut {
				return output.WriteJSON(cmd.OutOrStdout(), res)
			}

			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Added [%s] %s → %s\n", res.Profile, res.Local, res.Target)
			return nil
		},
	}

	cmd.Flags().StringVarP(&profile, "profile", "p", "default", "Profile name")
	return cmd
}
