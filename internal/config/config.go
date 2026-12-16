package config

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	ConfigFileName      = "clilk.yaml"
	LocalConfigFileName = "clilk.local.yaml"
	CurrentVersion      = 1
)

var ErrConfigNotFound = errors.New("clilk.yaml not found")

var reservedProfileNames = map[string]struct{}{
	"browser": {},
	"agent":   {},
	"vps":     {},
	"ctx":     {},
	"profile": {},
	"page":    {},
	"doctor":  {},
	"status":  {},
	"init":    {},
	"mcp":     {},
	"proc":    {},
	"devtap":  {},
}

var varPattern = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}|\$([A-Za-z_][A-Za-z0-9_]*)`)

type Config struct {
	Version  int                          `yaml:"version"`
	Vars     map[string]string            `yaml:"vars,omitempty"`
	Profiles map[string]map[string]string `yaml:"profiles,omitempty"`
	Contexts ContextsConfig               `yaml:"contexts,omitempty"`
}

type LocalConfig struct {
	Vars     map[string]string            `yaml:"vars,omitempty"`
	Profiles map[string]map[string]string `yaml:"profiles,omitempty"`
}

type ContextsConfig struct {
	Browser *BrowserContextConfig `yaml:"browser,omitempty"`
	Agent   *AgentContextConfig   `yaml:"agent,omitempty"`
	Proc    *ProcContextConfig    `yaml:"proc,omitempty"`
}

type ProcContextConfig struct {
	Command string            `yaml:"command,omitempty"`
	Port    int               `yaml:"port,omitempty"`
	Cwd     string            `yaml:"cwd,omitempty"`
	Env     map[string]string `yaml:"env,omitempty"`
}

type BrowserContextConfig struct {
	Enabled  bool   `yaml:"enabled"`
	Protocol string `yaml:"protocol,omitempty"`
	Port     int    `yaml:"port,omitempty"`
	// EvalAllow limits page eval/screenshot to these origins
	// (default: local dev hosts only; "*" disables the guard).
	EvalAllow []string `yaml:"eval_allow,omitempty"`
	// Cache is "bypass" (default: the bridge disables the browser cache, like
	// DevTools' "Disable cache") or "default" to keep normal caching.
	Cache string `yaml:"cache,omitempty"`
	// Profile is the Firefox profile directory used by --launch.
	// Empty means a dedicated CLILK dev profile; "default" means your normal profile.
	Profile string `yaml:"profile,omitempty"`
}

type AgentContextConfig struct {
	Default   string `yaml:"default,omitempty"`
	Model     string `yaml:"model,omitempty"`
	BaseURL   string `yaml:"base_url,omitempty"`
	APIKeyEnv string `yaml:"api_key_env,omitempty"`
}

func IsReservedProfileName(name string) bool {
	_, ok := reservedProfileNames[strings.ToLower(strings.TrimSpace(name))]
	return ok
}

func ValidateProfileName(name string) error {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return errors.New("profile name cannot be empty")
	}
	if strings.ContainsAny(trimmed, " \t\r\n/\\") {
		return fmt.Errorf("invalid profile name %q: must not contain whitespace or path separators", name)
	}
	if IsReservedProfileName(trimmed) {
		return fmt.Errorf("profile name %q is reserved", trimmed)
	}
	return nil
}

func DefaultConfig() *Config {
	return &Config{
		Version:  CurrentVersion,
		Profiles: map[string]map[string]string{},
		Contexts: ContextsConfig{
			Browser: &BrowserContextConfig{
				Enabled:  true,
				Protocol: "bidi",
				Port:     9222,
			},
		},
	}
}

func Load(projectRoot string) (*Config, error) {
	path := filepath.Join(projectRoot, ConfigFileName)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("%w in %s (run 'clilk init' first)", ErrConfigNotFound, projectRoot)
		}
		return nil, fmt.Errorf("read %s: %w", path, err)
	}

	var cfg Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	if cfg.Version == 0 {
		cfg.Version = CurrentVersion
	}
	if cfg.Version != CurrentVersion {
		return nil, fmt.Errorf("unsupported clilk.yaml version %d (expected %d)", cfg.Version, CurrentVersion)
	}
	if cfg.Profiles == nil {
		cfg.Profiles = map[string]map[string]string{}
	}
	for name := range cfg.Profiles {
		if err := ValidateProfileName(name); err != nil {
			return nil, fmt.Errorf("invalid config %s: %w", path, err)
		}
	}
	return &cfg, nil
}

func Save(projectRoot string, cfg *Config) error {
	if cfg.Version == 0 {
		cfg.Version = CurrentVersion
	}
	for name := range cfg.Profiles {
		if err := ValidateProfileName(name); err != nil {
			return err
		}
	}
	return writeYAMLAtomic(filepath.Join(projectRoot, ConfigFileName), cfg)
}

func LoadLocal(projectRoot string) (*LocalConfig, error) {
	path := filepath.Join(projectRoot, LocalConfigFileName)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return &LocalConfig{
				Vars:     map[string]string{},
				Profiles: map[string]map[string]string{},
			}, nil
		}
		return nil, fmt.Errorf("read %s: %w", path, err)
	}

	var cfg LocalConfig
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	if cfg.Vars == nil {
		cfg.Vars = map[string]string{}
	}
	if cfg.Profiles == nil {
		cfg.Profiles = map[string]map[string]string{}
	}
	return &cfg, nil
}

func SaveLocal(projectRoot string, cfg *LocalConfig) error {
	return writeYAMLAtomic(filepath.Join(projectRoot, LocalConfigFileName), cfg)
}

func LoadGlobalVars() (map[string]string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return map[string]string{}, nil
	}
	return LoadGlobalVarsFrom(filepath.Join(home, ".config", "clilk", "vars.yaml"))
}

func LoadGlobalVarsFrom(path string) (map[string]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return map[string]string{}, nil
		}
		return nil, fmt.Errorf("read %s: %w", path, err)
	}

	var raw map[string]any
	if err := yaml.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	result := map[string]string{}
	if nested, ok := raw["vars"].(map[string]any); ok {
		for k, v := range nested {
			if s, ok := v.(string); ok {
				result[k] = s
			} else if v != nil {
				result[k] = fmt.Sprint(v)
			}
		}
		return result, nil
	}
	for k, v := range raw {
		if s, ok := v.(string); ok {
			result[k] = s
		} else if v != nil {
			result[k] = fmt.Sprint(v)
		}
	}
	return result, nil
}

func EffectiveProfileLinks(cfg *Config, local *LocalConfig, profile string) (map[string]string, error) {
	if err := ValidateProfileName(profile); err != nil {
		return nil, err
	}
	base, ok := cfg.Profiles[profile]
	var localOverrides map[string]string
	if local != nil {
		localOverrides = local.Profiles[profile]
	}
	if !ok && len(localOverrides) == 0 {
		return nil, fmt.Errorf("profile %q not found in %s", profile, ConfigFileName)
	}
	merged := make(map[string]string, len(base)+len(localOverrides))
	for k, v := range base {
		merged[k] = v
	}
	for k, v := range localOverrides {
		merged[k] = v
	}
	return merged, nil
}

func CollectVars(cfg *Config, local *LocalConfig, globalVars map[string]string) map[string]string {
	merged := map[string]string{}
	if cfg != nil {
		for k, v := range cfg.Vars {
			merged[k] = v
		}
	}
	for k, v := range globalVars {
		merged[k] = v
	}
	if local != nil {
		for k, v := range local.Vars {
			merged[k] = v
		}
	}
	return merged
}

func ExpandTarget(projectRoot, rawTarget string, vars map[string]string) (string, []string, error) {
	if strings.TrimSpace(rawTarget) == "" {
		return "", nil, errors.New("target path cannot be empty")
	}

	missingSet := map[string]struct{}{}
	expanded := varPattern.ReplaceAllStringFunc(rawTarget, func(match string) string {
		sub := varPattern.FindStringSubmatch(match)
		name := sub[1]
		if name == "" {
			name = sub[2]
		}
		if val, ok := os.LookupEnv(name); ok {
			return val
		}
		if vars != nil {
			if val, ok := vars[name]; ok {
				return val
			}
		}
		missingSet[name] = struct{}{}
		return match
	})

	if len(missingSet) > 0 {
		missing := make([]string, 0, len(missingSet))
		for k := range missingSet {
			missing = append(missing, k)
		}
		sort.Strings(missing)
		return "", missing, fmt.Errorf(
			"unresolved variable(s) %s in target %q (set in %s, ~/.config/clilk/vars.yaml, or environment)",
			strings.Join(missing, ", "), rawTarget, LocalConfigFileName,
		)
	}

	if expanded == "~" || strings.HasPrefix(expanded, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", nil, fmt.Errorf("resolve home dir for %q: %w", rawTarget, err)
		}
		if expanded == "~" {
			expanded = home
		} else {
			expanded = filepath.Join(home, expanded[2:])
		}
	}

	if !filepath.IsAbs(expanded) {
		expanded = filepath.Join(projectRoot, expanded)
	}
	return filepath.Clean(expanded), nil, nil
}

func NormalizeLocalPath(local string) (string, error) {
	trimmed := strings.TrimSpace(local)
	if trimmed == "" {
		return "", errors.New("local path cannot be empty")
	}
	if filepath.IsAbs(trimmed) || strings.HasPrefix(trimmed, "/") {
		return "", fmt.Errorf("local path %q must be relative to project root", local)
	}

	cleaned := filepath.ToSlash(filepath.Clean(trimmed))
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", fmt.Errorf("local path %q must stay inside project root", local)
	}
	if cleaned == ".git" || strings.HasPrefix(cleaned, ".git/") {
		return "", fmt.Errorf("local path %q cannot target .git directory", local)
	}
	if cleaned == ".clilk" || strings.HasPrefix(cleaned, ".clilk/") {
		return "", fmt.Errorf("local path %q cannot target .clilk directory", local)
	}
	return cleaned, nil
}

func ParseAddArgs(args []string) (string, string, error) {
	switch len(args) {
	case 2:
		return args[0], args[1], nil
	case 3:
		if args[1] == "->" || args[1] == "→" {
			return args[0], args[2], nil
		}
		return "", "", fmt.Errorf("unexpected second argument %q; expected '->' or '→' (usage: clilk add <local> [->] <target>)", args[1])
	default:
		return "", "", errors.New("usage: clilk add <local> [->] <target> [--profile <name>]")
	}
}

func writeYAMLAtomic(path string, v any) error {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(v); err != nil {
		return fmt.Errorf("marshal %s: %w", path, err)
	}
	if err := enc.Close(); err != nil {
		return fmt.Errorf("close yaml encoder for %s: %w", path, err)
	}

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create dir %s: %w", dir, err)
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, buf.Bytes(), 0o644); err != nil {
		return fmt.Errorf("write %s: %w", tmp, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("rename %s -> %s: %w", tmp, path, err)
	}
	return nil
}
