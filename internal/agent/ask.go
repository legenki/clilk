package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/legenki/clilk/internal/browser"
	"github.com/legenki/clilk/internal/doctor"
	"github.com/legenki/clilk/internal/linker"
)

const maxToolRounds = 4

type AskOptions struct {
	Provider  string
	Model     string
	BaseURL   string
	APIKeyEnv string
	Binary    string
	WithTools bool
	NoContext bool
}

type ToolCallRecord struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments,omitempty"`
}

type TokenUsage struct {
	PromptTokens     int `json:"prompt_tokens,omitempty"`
	CompletionTokens int `json:"completion_tokens,omitempty"`
	TotalTokens      int `json:"total_tokens,omitempty"`
}

type AskResult struct {
	Provider  string           `json:"provider"`
	Mode      string           `json:"mode,omitempty"`
	Model     string           `json:"model,omitempty"`
	Binary    string           `json:"binary,omitempty"`
	BaseURL   string           `json:"base_url,omitempty"`
	Answer    string           `json:"answer"`
	ToolCalls []ToolCallRecord `json:"tool_calls,omitempty"`
	Usage     *TokenUsage      `json:"usage,omitempty"`
}

type chatMessage struct {
	Role       string         `json:"role"`
	Content    string         `json:"content,omitempty"`
	ToolCallID string         `json:"tool_call_id,omitempty"`
	ToolCalls  []chatToolCall `json:"tool_calls,omitempty"`
}

type chatToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type chatRequest struct {
	Model    string        `json:"model"`
	Messages []chatMessage `json:"messages"`
	Tools    []any         `json:"tools,omitempty"`
}

type chatResponse struct {
	Choices []struct {
		Message      chatMessage `json:"message"`
		FinishReason string      `json:"finish_reason"`
	} `json:"choices"`
	Usage *TokenUsage `json:"usage,omitempty"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

func Ask(ctx context.Context, projectRoot, prompt string, opts AskOptions) (*AskResult, error) {
	if strings.TrimSpace(prompt) == "" {
		return nil, errors.New("prompt cannot be empty")
	}

	settings, err := ResolveSettings(projectRoot, ResolveOptions{
		Provider:  opts.Provider,
		Model:     opts.Model,
		BaseURL:   opts.BaseURL,
		APIKeyEnv: opts.APIKeyEnv,
		Binary:    opts.Binary,
	})
	if err != nil {
		return nil, err
	}

	if settings.Mode == ModeCLI {
		return askCLI(ctx, projectRoot, settings, prompt, opts)
	}

	if settings.RequiresKey && settings.APIKey() == "" {
		return nil, fmt.Errorf("missing %s environment variable for provider %q", settings.APIKeyEnv, settings.Provider)
	}

	sysPrompt := "You are CLILK's concise technical assistant for declarative workspace links and live Firefox inspection. Be direct and concrete."
	if !opts.NoContext {
		snap := CollectSnapshot(ctx, projectRoot)
		sysPrompt += "\n\nCurrent CLILK workspace snapshot (JSON):\n" + snap.RenderJSON()
	}

	messages := []chatMessage{
		{Role: "system", Content: sysPrompt},
		{Role: "user", Content: prompt},
	}

	var tools []any
	if opts.WithTools {
		tools = readOnlyOpenAITools()
	}

	httpClient := &http.Client{Timeout: 60 * time.Second}
	endpoint := settings.BaseURL + "/chat/completions"

	var recordedCalls []ToolCallRecord
	var lastUsage *TokenUsage

	rounds := 1
	if opts.WithTools {
		rounds = maxToolRounds + 1
	}

	for round := 0; round < rounds; round++ {
		reqPayload := chatRequest{
			Model:    settings.Model,
			Messages: messages,
			Tools:    tools,
		}
		resp, err := doChatCompletion(ctx, httpClient, endpoint, settings.APIKey(), reqPayload)
		if err != nil {
			return nil, err
		}
		if resp.Usage != nil {
			lastUsage = resp.Usage
		}
		if len(resp.Choices) == 0 {
			return nil, errors.New("empty response from model (no choices)")
		}

		msg := resp.Choices[0].Message
		if !opts.WithTools || len(msg.ToolCalls) == 0 || round == maxToolRounds {
			return &AskResult{
				Provider:  settings.Provider,
				Mode:      ModeAPI,
				Model:     settings.Model,
				BaseURL:   settings.BaseURL,
				Answer:    strings.TrimSpace(msg.Content),
				ToolCalls: recordedCalls,
				Usage:     lastUsage,
			}, nil
		}

		messages = append(messages, msg)
		for _, tc := range msg.ToolCalls {
			recordedCalls = append(recordedCalls, ToolCallRecord{
				Name:      tc.Function.Name,
				Arguments: tc.Function.Arguments,
			})
			toolOut := executeReadOnlyTool(ctx, projectRoot, tc.Function.Name, tc.Function.Arguments)
			messages = append(messages, chatMessage{
				Role:       "tool",
				ToolCallID: tc.ID,
				Content:    toolOut,
			})
		}
	}

	return nil, errors.New("exceeded maximum tool-calling rounds")
}

func doChatCompletion(ctx context.Context, client *http.Client, endpoint, apiKey string, payload chatRequest) (*chatResponse, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request %s: %w", endpoint, err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}

	var parsed chatResponse
	if err := json.Unmarshal(raw, &parsed); err != nil {
		if resp.StatusCode >= 400 {
			return nil, fmt.Errorf("model API status %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
		}
		return nil, fmt.Errorf("parse model response: %w", err)
	}
	if resp.StatusCode >= 400 {
		if parsed.Error != nil && parsed.Error.Message != "" {
			return nil, fmt.Errorf("model API status %d: %s", resp.StatusCode, parsed.Error.Message)
		}
		return nil, fmt.Errorf("model API status %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	return &parsed, nil
}

func readOnlyOpenAITools() []any {
	makeTool := func(name, desc string, props map[string]any, req []string) map[string]any {
		params := map[string]any{
			"type":       "object",
			"properties": props,
		}
		if len(req) > 0 {
			params["required"] = req
		}
		return map[string]any{
			"type": "function",
			"function": map[string]any{
				"name":        name,
				"description": desc,
				"parameters":  params,
			},
		}
	}
	return []any{
		makeTool("linked_status", "Inspect active profiles, managed symlink states, and attached contexts.", map[string]any{}, nil),
		makeTool("linked_doctor", "Run read-only CLILK diagnostics on symlinks, git exclude, Vite/Docker compatibility, and browser bridge.", map[string]any{}, nil),
		makeTool("linked_page_tabs", "List open tabs in the attached Firefox browser.", map[string]any{}, nil),
		makeTool("linked_page_console", "Read buffered console logs and failed 4xx/5xx/fetchError asset requests.", map[string]any{
			"errors_only":  map[string]any{"type": "boolean"},
			"network_only": map[string]any{"type": "boolean"},
			"limit":        map[string]any{"type": "integer"},
		}, nil),
		makeTool("linked_page_eval", "Evaluate a JavaScript expression in the selected Firefox tab to inspect page state. Only works on tabs allowed by contexts.browser.eval_allow (local dev origins by default). Do not use it to modify the page.", map[string]any{
			"expression": map[string]any{"type": "string"},
		}, []string{"expression"}),
	}
}

func executeReadOnlyTool(ctx context.Context, projectRoot, name, rawArgs string) string {
	marshal := func(v any, err error) string {
		if err != nil {
			b, _ := json.Marshal(map[string]string{"error": err.Error()})
			return string(b)
		}
		b, _ := json.Marshal(v)
		return string(b)
	}

	switch name {
	case "linked_status":
		return marshal(linker.Status(projectRoot))
	case "linked_doctor":
		return marshal(doctor.Run(projectRoot, false))
	case "linked_page_tabs":
		client, _, err := browser.ConnectedClient(projectRoot)
		if err != nil {
			return marshal(nil, err)
		}
		tctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		return marshal(client.Tabs(tctx))
	case "linked_page_console":
		var req browser.ConsoleRequest
		req.Limit = 50
		_ = json.Unmarshal([]byte(rawArgs), &req)
		req.Clear = false // strictly read-only
		client, _, err := browser.ConnectedClient(projectRoot)
		if err != nil {
			return marshal(nil, err)
		}
		tctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		return marshal(client.Console(tctx, req))
	case "linked_page_eval":
		var args struct {
			Expression string `json:"expression"`
		}
		_ = json.Unmarshal([]byte(rawArgs), &args)
		client, _, err := browser.ConnectedClient(projectRoot)
		if err != nil {
			return marshal(nil, err)
		}
		tctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		return marshal(client.Eval(tctx, browser.EvalRequest{
			Expression:   args.Expression,
			AwaitPromise: true,
		}))
	default:
		return marshal(nil, fmt.Errorf("tool %q is not available in read-only ask mode", name))
	}
}
