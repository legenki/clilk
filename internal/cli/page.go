package cli

import (
	"fmt"

	"github.com/spf13/cobra"
)

func newPageCmd(opts *rootOptions) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "page",
		Short: "Inspect and control an attached Firefox browser tab (Phase 2)",
	}

	phase2Stub := func(use, short string) *cobra.Command {
		return &cobra.Command{
			Use:   use,
			Short: short,
			RunE: func(cmd *cobra.Command, args []string) error {
				return fmt.Errorf("page %s is planned for Phase 2 (requires Firefox WebDriver BiDi bridge)", cmd.Name())
			},
		}
	}

	cmd.AddCommand(
		phase2Stub("tabs", "List open tabs in the attached browser (Phase 2)"),
		phase2Stub("use", "Select active tab by index, --active, or --match (Phase 2)"),
		phase2Stub("eval <js>", "Evaluate JavaScript in the selected tab (Phase 2)"),
		phase2Stub("console", "Show console logs and failed asset requests (Phase 2)"),
		phase2Stub("reload", "Reload the selected tab (Phase 2)"),
		phase2Stub("screenshot [file]", "Capture a PNG screenshot of the selected tab (Phase 2)"),
	)
	return cmd
}
