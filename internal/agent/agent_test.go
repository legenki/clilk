package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/legenki/clilk/internal/config"
	"github.com/legenki/clilk/internal/linker"
	"github.com/legenki/clilk/internal/state"
)

func TestAttachDoesNotPersistSecretKey(t *testing.T) {
	proj := t.TempDir()
	t.Setenv("XAI_API_KEY", "xai-super-secret-value")

	res, err := Attach(proj, AttachOptions{Provider: "grok"})
	if err != nil {
		t.Fatalf("Attach failed: %v", err)
	}
	if !res.APIKeySet || res.Provider != "grok" {
		t.Fatalf("unexpected attach result: %+v", res)
	}

	rawState, err := os.ReadFile(state.Path(proj))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rawState), "xai-super-secret-value") {
		t.Fatalf("raw API key must NEVER be persisted in state.json:\n%s", string(rawState))
	}
	if !strings.Contains(string(rawState), "XAI_API_KEY") {
		t.Fatalf("expected api_key_env name in state.json:\n%s", string(rawState))
	}
}

func TestAskSingleShotWithSnapshotAndAuth(t *testing.T) {
	proj := t.TempDir()
	sharedFonts := filepath.Join(t.TempDir(), "Fonts")
	_ = os.MkdirAll(sharedFonts, 0o755)
	_ = config.Save(proj, &config.Config{
		Version: 1,
		Profiles: map[string]map[string]string{
			"sketch": {"assets/fonts": sharedFonts},
		},
	})
	_, _ = linker.Apply(proj, "sketch", linker.ApplyOptions{})

	t.Setenv("XAI_API_KEY", "test-token-123")

	var gotAuth string
	var gotSysPrompt string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		var req chatRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		if len(req.Messages) > 0 {
			gotSysPrompt = req.Messages[0].Content
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]any{"role": "assistant", "content": "Fonts are linked cleanly."}},
			},
			"usage": map[string]any{"total_tokens": 42},
		})
	}))
	defer srv.Close()

	res, err := Ask(context.Background(), proj, "check my links", AskOptions{
		Provider: "grok",
		BaseURL:  srv.URL,
	})
	if err != nil {
		t.Fatalf("Ask failed: %v", err)
	}
	if gotAuth != "Bearer test-token-123" {
		t.Fatalf("expected Bearer auth header, got %q", gotAuth)
	}
	if !strings.Contains(gotSysPrompt, "assets/fonts") {
		t.Fatalf("expected workspace snapshot in system prompt, got:\n%s", gotSysPrompt)
	}
	if res.Answer != "Fonts are linked cleanly." || res.Usage == nil || res.Usage.TotalTokens != 42 {
		t.Fatalf("unexpected AskResult: %+v", res)
	}
}

func TestAskWithToolsLoopAndLocalNoKey(t *testing.T) {
	proj := t.TempDir()
	_ = config.Save(proj, config.DefaultConfig())

	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		var req chatRequest
		_ = json.NewDecoder(r.Body).Decode(&req)

		if n == 1 {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{
					{
						"message": map[string]any{
							"role": "assistant",
							"tool_calls": []map[string]any{
								{
									"id":   "call_1",
									"type": "function",
									"function": map[string]any{
										"name":      "linked_status",
										"arguments": "{}",
									},
								},
							},
						},
					},
				},
			})
			return
		}

		// Verify tool output was sent back on round 2
		last := req.Messages[len(req.Messages)-1]
		if last.Role != "tool" || last.ToolCallID != "call_1" || !strings.Contains(last.Content, "project_root") {
			t.Errorf("unexpected tool reply message: %+v", last)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]any{"role": "assistant", "content": "Inspected status via tool."}},
			},
		})
	}))
	defer srv.Close()

	res, err := Ask(context.Background(), proj, "inspect workspace", AskOptions{
		Provider:  "local",
		BaseURL:   srv.URL,
		WithTools: true,
		NoContext: true,
	})
	if err != nil {
		t.Fatalf("Ask with tools failed: %v", err)
	}
	if res.Answer != "Inspected status via tool." || len(res.ToolCalls) != 1 || res.ToolCalls[0].Name != "linked_status" {
		t.Fatalf("unexpected AskResult: %+v", res)
	}
}

func TestAskMissingKeyErrorsForCloudProvider(t *testing.T) {
	proj := t.TempDir()
	t.Setenv("XAI_API_KEY", "")
	t.Setenv("GROK_API_KEY", "")
	t.Setenv("CLILK_API_KEY", "")

	if _, err := Ask(context.Background(), proj, "hello", AskOptions{Provider: "grok"}); err == nil {
		t.Fatalf("expected error when XAI_API_KEY is missing")
	}
}
