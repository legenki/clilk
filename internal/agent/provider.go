package agent

import (
	"fmt"
	"os"
	"strings"
	"time"

	"clilk/internal/config"
	"clilk/internal/gitexclude"
	"clilk/internal/state"
)

type ProviderPreset struct {
	Name            string
	BaseURL         string
	Model           string
	APIKeyEnv       string
	FallbackKeyEnvs []string
	RequiresKey     bool
}

var presets = map[string]ProviderPreset{
	"grok": {
		Name:            "grok",
		BaseURL:         "https://api.x.ai/v1",
		Model:           "grok-3-mini",
		APIKeyEnv:       "XAI_API_KEY",
		FallbackKeyEnvs: []string{"GROK_API_KEY", "CLILK_API_KEY"},
		RequiresKey:     true,
	},
	"local": {
		Name:            "local",
		BaseURL:         "http://127.0.0.1:11434/v1",
		Model:           "llama3.2",
		APIKeyEnv:       "CLILK_LOCAL_API_KEY",
		FallbackKeyEnvs: []string{"CLILK_API_KEY"},
		RequiresKey:     false,
	},
	"openai": {
		Name:            "openai",
		BaseURL:         "https://api.openai.com/v1",
		Model:           "gpt-4o-mini",
		APIKeyEnv:       "OPENAI_API_KEY",
		FallbackKeyEnvs: []string{"CLILK_API_KEY"},
		RequiresKey:     true,
	},
}

type ResolveOptions struct {
	Provider  string
	Model     string
	BaseURL   string
	APIKeyEnv string
}

type Settings struct {
	Provider    string `json:"provider"`
	Model       string `json:"model"`
	BaseURL     string `json:"base_url"`
	APIKeyEnv   string `json:"api_key_env,omitempty"`
	RequiresKey bool   `json:"requires_key"`
	APIKeySet   bool   `json:"api_key_set"`
	apiKey      string // never serialized
}

func (s *Settings) APIKey() string {
	return s.apiKey
}

type AttachOptions struct {
	Provider  string
	Model     string
	BaseURL   string
	APIKeyEnv string
}

type AttachResult struct {
	Context   string `json:"context"`
	Provider  string `json:"provider"`
	Model     string `json:"model"`
	BaseURL   string `json:"base_url"`
	APIKeyEnv string `json:"api_key_env,omitempty"`
	APIKeySet bool   `json:"api_key_set"`
	Warning   string `json:"warning,omitempty"`
}

type DetachResult struct {
	Context  string `json:"context"`
	Detached bool   `json:"detached"`
	Message  string `json:"message,omitempty"`
}

func ResolveSettings(projectRoot string, override ResolveOptions) (*Settings, error) {
	st, _ := state.Load(projectRoot)
	cfg, _ := config.Load(projectRoot)

	// 1. Determine provider: override > attached state > clilk.yaml > "grok"
	provider := strings.ToLower(strings.TrimSpace(override.Provider))
	if provider == "" && st != nil {
		if attached, ok := st.Contexts["agent"]; ok {
			if p := attached.Meta["provider"]; p != "" {
				provider = strings.ToLower(p)
			} else if attached.Type != "" {
				provider = strings.ToLower(attached.Type)
			}
		}
	}
	if provider == "" && cfg != nil && cfg.Contexts.Agent != nil && cfg.Contexts.Agent.Default != "" {
		provider = strings.ToLower(strings.TrimSpace(cfg.Contexts.Agent.Default))
	}
	if provider == "" {
		provider = "grok"
	}

	preset, known := presets[provider]

	// Collect layered config values
	var cfgModel, cfgBaseURL, cfgKeyEnv string
	if cfg != nil && cfg.Contexts.Agent != nil {
		cfgModel = cfg.Contexts.Agent.Model
		cfgBaseURL = cfg.Contexts.Agent.BaseURL
		cfgKeyEnv = cfg.Contexts.Agent.APIKeyEnv
	}

	var stModel, stBaseURL, stKeyEnv string
	if st != nil {
		if attached, ok := st.Contexts["agent"]; ok {
			if attached.Meta["provider"] == "" || strings.EqualFold(attached.Meta["provider"], provider) {
				stModel = attached.Meta["model"]
				stBaseURL = attached.Meta["base_url"]
				stKeyEnv = attached.Meta["api_key_env"]
			}
		}
	}

	baseURL := firstNonEmpty(override.BaseURL, stBaseURL, cfgBaseURL, os.Getenv("CLILK_AGENT_BASE_URL"), preset.BaseURL)
	if !known && baseURL == "" {
		return nil, fmt.Errorf("unknown agent provider %q (supported: grok, local, openai; or pass --base-url)", provider)
	}
	baseURL = strings.TrimRight(baseURL, "/")

	model := firstNonEmpty(override.Model, stModel, cfgModel, os.Getenv("CLILK_AGENT_MODEL"), preset.Model)
	if model == "" {
		return nil, fmt.Errorf("no model specified for provider %q (pass --model or set contexts.agent.model)", provider)
	}

	apiKeyEnv := firstNonEmpty(override.APIKeyEnv, stKeyEnv, cfgKeyEnv, preset.APIKeyEnv)
	requiresKey := true
	if known {
		requiresKey = preset.RequiresKey
	} else if strings.Contains(baseURL, "127.0.0.1") || strings.Contains(baseURL, "localhost") {
		requiresKey = false
	}

	key := ""
	if apiKeyEnv != "" {
		key = os.Getenv(apiKeyEnv)
	}
	if key == "" && known {
		for _, fb := range preset.FallbackKeyEnvs {
			if v := os.Getenv(fb); v != "" {
				key = v
				break
			}
		}
	}

	return &Settings{
		Provider:    provider,
		Model:       model,
		BaseURL:     baseURL,
		APIKeyEnv:   apiKeyEnv,
		RequiresKey: requiresKey,
		APIKeySet:   key != "",
		apiKey:      key,
	}, nil
}

func Attach(projectRoot string, opts AttachOptions) (*AttachResult, error) {
	settings, err := ResolveSettings(projectRoot, ResolveOptions{
		Provider:  opts.Provider,
		Model:     opts.Model,
		BaseURL:   opts.BaseURL,
		APIKeyEnv: opts.APIKeyEnv,
	})
	if err != nil {
		return nil, err
	}

	st, err := state.Load(projectRoot)
	if err != nil {
		return nil, err
	}

	// Never store raw API key values — only the env var name.
	st.Contexts["agent"] = state.AttachedContext{
		Name:       "agent",
		Type:       settings.Provider,
		AttachedAt: time.Now().UTC(),
		Meta: map[string]string{
			"provider":    settings.Provider,
			"model":       settings.Model,
			"base_url":    settings.BaseURL,
			"api_key_env": settings.APIKeyEnv,
		},
	}
	if err := state.Save(projectRoot, st); err != nil {
		return nil, err
	}
	_, _, _ = gitexclude.Sync(projectRoot, st.ManagedLocalPaths())

	res := &AttachResult{
		Context:   "agent",
		Provider:  settings.Provider,
		Model:     settings.Model,
		BaseURL:   settings.BaseURL,
		APIKeyEnv: settings.APIKeyEnv,
		APIKeySet: settings.APIKeySet,
	}
	if settings.RequiresKey && !settings.APIKeySet && settings.APIKeyEnv != "" {
		res.Warning = fmt.Sprintf("environment variable %s is not set; export it before running 'clilk ask'", settings.APIKeyEnv)
	}
	return res, nil
}

func Detach(projectRoot string) (*DetachResult, error) {
	st, err := state.Load(projectRoot)
	if err != nil {
		return nil, err
	}
	if _, ok := st.Contexts["agent"]; !ok {
		return &DetachResult{
			Context:  "agent",
			Detached: false,
			Message:  "agent context is not attached",
		}, nil
	}
	delete(st.Contexts, "agent")
	if err := state.Save(projectRoot, st); err != nil {
		return nil, err
	}
	return &DetachResult{
		Context:  "agent",
		Detached: true,
		Message:  "detached agent context",
	}, nil
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
