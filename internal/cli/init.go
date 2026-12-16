package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/legenki/clilk/internal/config"
	"github.com/legenki/clilk/internal/gitexclude"
	"github.com/legenki/clilk/internal/output"
	"github.com/legenki/clilk/internal/state"
)

type initResult struct {
	ProjectRoot       string            `json:"project_root"`
	ConfigPath        string            `json:"config_path"`
	LocalConfigPath   string            `json:"local_config_path,omitempty"`
	VarsWritten       map[string]string `json:"vars_written,omitempty"`
	GitExcludeUpdated bool              `json:"git_exclude_updated"`
}

func newInitCmd(opts *rootOptions) *cobra.Command {
	var force bool
	var varPairs []string

	cmd := &cobra.Command{
		Use:   "init",
		Short: "Initialize clilk.yaml in the current project",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := opts.projectDir()
			if err != nil {
				return err
			}

			cfgPath := filepath.Join(dir, config.ConfigFileName)
			if _, statErr := os.Stat(cfgPath); statErr == nil && !force {
				return fmt.Errorf("%s already exists (pass --force to overwrite)", config.ConfigFileName)
			}

			cfg := config.DefaultConfig()
			if err := config.Save(dir, cfg); err != nil {
				return err
			}

			res := initResult{
				ProjectRoot: dir,
				ConfigPath:  cfgPath,
			}

			if len(varPairs) > 0 {
				localCfg, err := config.LoadLocal(dir)
				if err != nil {
					return err
				}
				written := map[string]string{}
				for _, pair := range varPairs {
					k, v, ok := strings.Cut(pair, "=")
					k = strings.TrimSpace(k)
					if !ok || k == "" {
						return fmt.Errorf("invalid --var %q: expected KEY=VALUE", pair)
					}
					localCfg.Vars[k] = v
					written[k] = v
				}
				if err := config.SaveLocal(dir, localCfg); err != nil {
					return err
				}
				res.LocalConfigPath = filepath.Join(dir, config.LocalConfigFileName)
				res.VarsWritten = written
			}

			st, err := state.Load(dir)
			if err != nil {
				return err
			}
			updated, _, err := gitexclude.Sync(dir, st.ManagedLocalPaths())
			if err != nil {
				return err
			}
			res.GitExcludeUpdated = updated

			if opts.jsonOut {
				return output.WriteJSON(cmd.OutOrStdout(), res)
			}

			out := cmd.OutOrStdout()
			_, _ = fmt.Fprintf(out, "Initialized %s\n", config.ConfigFileName)
			if res.LocalConfigPath != "" {
				_, _ = fmt.Fprintf(out, "Saved local vars to %s\n", config.LocalConfigFileName)
			}
			if res.GitExcludeUpdated {
				_, _ = fmt.Fprintln(out, "Updated .git/info/exclude (.clilk/, clilk.local.yaml)")
			}
			_, _ = fmt.Fprintln(out, "Next: clilk add <local> <target> --profile <name>")
			return nil
		},
	}

	cmd.Flags().BoolVar(&force, "force", false, "Overwrite existing clilk.yaml")
	cmd.Flags().StringArrayVar(&varPairs, "var", nil, "Save machine-local variable KEY=VALUE to clilk.local.yaml (repeatable)")
	return cmd
}
