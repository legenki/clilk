package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/legenki/clilk/internal/agent"
	"github.com/legenki/clilk/internal/output"
)

// ParseAskArgs supports both:
//   - clilk ask agy "check console"
//   - clilk ask claude check console
//   - clilk ask fm
//   - clilk ask "check console" (uses attached/default agent)
func ParseAskArgs(explicitProvider string, args []string) (provider string, prompt string) {
	if explicitProvider == "" && len(args) >= 1 && agent.IsKnownProvider(args[0]) {
		return strings.ToLower(strings.TrimSpace(args[0])), strings.TrimSpace(strings.Join(args[1:], " "))
	}
	return explicitProvider, strings.TrimSpace(strings.Join(args, " "))
}

func readPipedInput(in io.Reader) (string, bool, error) {
	if in == nil {
		return "", false, nil
	}
	if f, ok := in.(*os.File); ok {
		stat, err := f.Stat()
		if err != nil {
			return "", false, nil
		}
		if stat.Mode()&os.ModeCharDevice != 0 {
			return "", false, nil
		}
	}
	data, err := io.ReadAll(in)
	if err != nil {
		return "", true, err
	}
	return strings.TrimSpace(string(data)), true, nil
}

func newAskCmd(opts *rootOptions) *cobra.Command {
	var providerFlag string
	var model string
	var baseURL string
	var apiKeyEnv string
	var withTools bool
	var noContext bool

	cmd := &cobra.Command{
		Use:   "ask [agy|claude|fm|grok|local|openai] [prompt...]",
		Short: "Ask a local CLI agent (agy, claude, fm) or API model (grok, local, openai) with CLILK context",
		Args:  cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := opts.projectDir()
			if err != nil {
				return err
			}

			provider, prompt := ParseAskArgs(providerFlag, args)
			askOpts := agent.AskOptions{
				Provider:  provider,
				Model:     model,
				BaseURL:   baseURL,
				APIKeyEnv: apiKeyEnv,
				WithTools: withTools,
				NoContext: noContext,
			}

			if prompt == "" {
				pipedText, isPiped, readErr := readPipedInput(cmd.InOrStdin())
				if readErr != nil {
					return readErr
				}
				if isPiped && pipedText != "" {
					prompt = pipedText
				} else if !isPiped {
					if opts.jsonOut {
						return errors.New("prompt is required in --json mode")
					}
					return agent.Interactive(context.Background(), dir, askOpts, cmd.InOrStdin(), cmd.OutOrStdout(), cmd.ErrOrStderr())
				} else {
					return errors.New("prompt cannot be empty")
				}
			}

			res, err := agent.Ask(context.Background(), dir, prompt, askOpts)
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

	cmd.Flags().StringVar(&providerFlag, "provider", "", "Agent provider (agy, claude, fm, grok, local, openai)")
	cmd.Flags().StringVar(&model, "model", "", "Model name override")
	cmd.Flags().StringVar(&baseURL, "base-url", "", "OpenAI-compatible API base URL override")
	cmd.Flags().StringVar(&apiKeyEnv, "api-key-env", "", "Environment variable holding the API key")
	cmd.Flags().BoolVar(&withTools, "with-tools", false, "Enable CLILK tools (MCP for claude, read-only tool loop for API providers)")
	cmd.Flags().BoolVar(&noContext, "no-context", false, "Do not inject CLILK workspace/browser snapshot into prompt")
	return cmd
}
