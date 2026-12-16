package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
)

func buildCLISystemPrompt(ctx context.Context, projectRoot, provider string, noContext bool) string {
	base := "You are CLILK's concise technical assistant for declarative workspace links and live Firefox inspection. Be direct and concrete."
	if noContext {
		return base
	}
	consoleLimit := 50
	maxChars := 16000
	if provider == "fm" {
		consoleLimit = 15
		maxChars = 3500
	}
	snap := CollectSnapshotWithLimit(ctx, projectRoot, consoleLimit)
	return base + "\n\nCurrent CLILK workspace snapshot (JSON):\n" + snap.RenderCompact(maxChars)
}

func writeTempClaudeMCPConfig(projectRoot string) (string, error) {
	exe, err := os.Executable()
	if err != nil {
		exe = "clilk"
	}
	payload := map[string]any{
		"mcpServers": map[string]any{
			"clilk": map[string]any{
				"command": exe,
				"args":    []string{"mcp", "-C", projectRoot},
			},
		},
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	f, err := os.CreateTemp("", "clilk-mcp-*.json")
	if err != nil {
		return "", err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(f.Name())
		return "", err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

func askCLI(ctx context.Context, projectRoot string, settings *Settings, prompt string, opts AskOptions) (*AskResult, error) {
	if settings.Binary == "" {
		return nil, fmt.Errorf("CLI binary for provider %q not found in PATH", settings.Provider)
	}

	sysPrompt := buildCLISystemPrompt(ctx, projectRoot, settings.Provider, opts.NoContext)

	var args []string
	var cleanupPaths []string
	defer func() {
		for _, p := range cleanupPaths {
			_ = os.Remove(p)
		}
	}()

	switch settings.Provider {
	case "agy":
		fullPrompt := prompt
		if !opts.NoContext {
			fullPrompt = sysPrompt + "\n\nUser request:\n" + prompt
		}
		args = append(args, "--output-format", "text", "--disable-slash-commands")
		if settings.Model != "" {
			args = append(args, "--model", settings.Model)
		}
		args = append(args, "--print", fullPrompt)

	case "claude":
		args = append(args, "-p", "--output-format", "text", "--no-session-persistence")
		if settings.Model != "" {
			args = append(args, "--model", settings.Model)
		}
		if !opts.NoContext {
			args = append(args, "--append-system-prompt", sysPrompt)
		}
		if opts.WithTools {
			cfgPath, err := writeTempClaudeMCPConfig(projectRoot)
			if err != nil {
				return nil, fmt.Errorf("prepare claude MCP config: %w", err)
			}
			cleanupPaths = append(cleanupPaths, cfgPath)
			args = append(args, "--mcp-config", cfgPath)
		}
		args = append(args, "--", prompt)

	case "fm":
		args = append(args, "respond", "--no-stream")
		if settings.Model != "" {
			args = append(args, "--model", settings.Model)
		}
		if !opts.NoContext {
			args = append(args, "-i", sysPrompt)
		}
		args = append(args, prompt)

	default:
		return nil, fmt.Errorf("unsupported CLI provider %q", settings.Provider)
	}

	cmd := exec.CommandContext(ctx, settings.Binary, args...)
	cmd.Dir = projectRoot
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = strings.TrimSpace(stdout.String())
		}
		if msg != "" {
			return nil, fmt.Errorf("%s CLI failed: %s", settings.Provider, msg)
		}
		return nil, fmt.Errorf("%s CLI failed: %w", settings.Provider, err)
	}

	return &AskResult{
		Provider: settings.Provider,
		Mode:     ModeCLI,
		Model:    settings.Model,
		Binary:   settings.Binary,
		Answer:   strings.TrimSpace(stdout.String()),
	}, nil
}

// Interactive launches an interactive terminal session for CLI-backed providers (agy, claude, fm).
func Interactive(ctx context.Context, projectRoot string, opts AskOptions, in io.Reader, out, errOut io.Writer) error {
	settings, err := ResolveSettings(projectRoot, ResolveOptions{
		Provider:  opts.Provider,
		Model:     opts.Model,
		BaseURL:   opts.BaseURL,
		APIKeyEnv: opts.APIKeyEnv,
		Binary:    opts.Binary,
	})
	if err != nil {
		return err
	}
	if settings.Mode != ModeCLI {
		return fmt.Errorf("prompt required for API provider %q (example: clilk ask %s \"check console\")", settings.Provider, settings.Provider)
	}
	if settings.Binary == "" {
		return fmt.Errorf("CLI binary for provider %q not found in PATH", settings.Provider)
	}

	sysPrompt := buildCLISystemPrompt(ctx, projectRoot, settings.Provider, opts.NoContext)

	var args []string
	var cleanupPaths []string
	defer func() {
		for _, p := range cleanupPaths {
			_ = os.Remove(p)
		}
	}()

	switch settings.Provider {
	case "agy":
		if settings.Model != "" {
			args = append(args, "--model", settings.Model)
		}
	case "claude":
		if settings.Model != "" {
			args = append(args, "--model", settings.Model)
		}
		if !opts.NoContext {
			args = append(args, "--append-system-prompt", sysPrompt)
		}
		if opts.WithTools {
			cfgPath, err := writeTempClaudeMCPConfig(projectRoot)
			if err != nil {
				return fmt.Errorf("prepare claude MCP config: %w", err)
			}
			cleanupPaths = append(cleanupPaths, cfgPath)
			args = append(args, "--mcp-config", cfgPath)
		}
	case "fm":
		args = append(args, "chat")
		if settings.Model != "" {
			args = append(args, "--model", settings.Model)
		}
		if !opts.NoContext {
			args = append(args, "-i", sysPrompt)
		}
	default:
		return fmt.Errorf("interactive mode not supported for provider %q", settings.Provider)
	}

	cmd := exec.CommandContext(ctx, settings.Binary, args...)
	cmd.Dir = projectRoot
	cmd.Stdin = in
	cmd.Stdout = out
	cmd.Stderr = errOut
	return cmd.Run()
}
