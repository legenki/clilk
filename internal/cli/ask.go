package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"clilk/internal/agent"
	"clilk/internal/output"
)

func newAskCmd(opts *rootOptions) *cobra.Command {
	var provider string
	var model string
	var baseURL string
	var apiKeyEnv string
	var withTools bool
	var noContext bool

	cmd := &cobra.Command{
		Use:   "ask <prompt>",
		Short: "Ask an attached or configured LLM a quick question with CLILK workspace & browser context",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := opts.projectDir()
			if err != nil {
				return err
			}
			prompt := strings.Join(args, " ")
			res, err := agent.Ask(context.Background(), dir, prompt, agent.AskOptions{
				Provider:  provider,
				Model:     model,
				BaseURL:   baseURL,
				APIKeyEnv: apiKeyEnv,
				WithTools: withTools,
				NoContext: noContext,
			})
			if err != nil {
				return err
			}
			if opts.jsonOut {
				return output.WriteJSON(cmd.OutOrStdout(), res)
			}
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), res.Answer)
			return nil
		},
	}

	cmd.Flags().StringVar(&provider, "provider", "", "Agent provider (grok, local, openai)")
	cmd.Flags().StringVar(&model, "model", "", "Model name override")
	cmd.Flags().StringVar(&baseURL, "base-url", "", "OpenAI-compatible API base URL override")
	cmd.Flags().StringVar(&apiKeyEnv, "api-key-env", "", "Environment variable holding the API key")
	cmd.Flags().BoolVar(&withTools, "with-tools", false, "Allow up to 4 read-only CLILK tool calls during answering")
	cmd.Flags().BoolVar(&noContext, "no-context", false, "Do not inject CLILK workspace/browser snapshot into prompt")
	return cmd
}
