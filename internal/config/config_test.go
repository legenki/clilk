package config

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestSaveAndLoadRoundtrip(t *testing.T) {
	dir := t.TempDir()
	orig := &Config{
		Version: CurrentVersion,
		Vars: map[string]string{
			"SHARED_ROOT": "/data/shared",
		},
		Profiles: map[string]map[string]string{
			"sketch": {
				"assets/fonts":  "~/Creative/Shared/Fonts",
				"assets/images": "${SHARED_ROOT}/Images",
			},
		},
		Contexts: ContextsConfig{
			Browser: &BrowserContextConfig{
				Enabled:  true,
				Protocol: "bidi",
				Port:     9222,
			},
			Agent: &AgentContextConfig{
				Default: "grok",
			},
		},
	}

	if err := Save(dir, orig); err != nil {
		t.Fatalf("Save failed: %v", err)
	}

	loaded, err := Load(dir)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}

	if !reflect.DeepEqual(orig, loaded) {
		t.Fatalf("roundtrip mismatch:\ngot:  %+v\nwant: %+v", loaded, orig)
	}
}

func TestReservedProfileNamesRejected(t *testing.T) {
	for _, name := range []string{"browser", "agent", "vps", "ctx", "profile", "page", "doctor", "status", "init", "mcp", "Browser"} {
		if !IsReservedProfileName(name) {
			t.Errorf("expected %q to be reserved", name)
		}
		if err := ValidateProfileName(name); err == nil {
			t.Errorf("expected ValidateProfileName(%q) to fail", name)
		}
	}

	dir := t.TempDir()
	raw := "version: 1\nprofiles:\n  browser:\n    a: /tmp/a\n"
	if err := os.WriteFile(filepath.Join(dir, ConfigFileName), []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(dir); err == nil {
		t.Fatalf("expected Load to reject reserved profile name 'browser'")
	}
}

func TestVarPrecedenceAndExpansion(t *testing.T) {
	dir := t.TempDir()
	cfg := &Config{
		Version: 1,
		Vars: map[string]string{
			"A": "project",
			"B": "project",
			"C": "project",
			"D": "project",
		},
	}
	globalVars := map[string]string{
		"B": "global",
		"C": "global",
		"D": "global",
	}
	local := &LocalConfig{
		Vars: map[string]string{
			"C": "local",
			"D": "local",
		},
	}

	t.Setenv("D", "env")
	vars := CollectVars(cfg, local, globalVars)

	resolved, missing, err := ExpandTarget(dir, "/base/${A}/${B}/${C}/$D", vars)
	if err != nil {
		t.Fatalf("ExpandTarget failed: %v", err)
	}
	if len(missing) != 0 {
		t.Fatalf("expected no missing vars, got %v", missing)
	}
	want := "/base/project/global/local/env"
	if resolved != want {
		t.Fatalf("got %q, want %q", resolved, want)
	}
}

func TestExpandTargetMissingVars(t *testing.T) {
	dir := t.TempDir()
	_, missing, err := ExpandTarget(dir, "${MODELS_DIR}/$MODEL_NAME/weights", map[string]string{})
	if err == nil {
		t.Fatalf("expected error for missing vars")
	}
	want := []string{"MODELS_DIR", "MODEL_NAME"}
	if !reflect.DeepEqual(missing, want) {
		t.Fatalf("missing vars = %v, want %v", missing, want)
	}
}

func TestExpandTargetTildeAndRelative(t *testing.T) {
	dir := t.TempDir()
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip("no home dir")
	}

	got, _, err := ExpandTarget(dir, "~/Creative/My Fonts", nil)
	if err != nil {
		t.Fatalf("ExpandTarget tilde failed: %v", err)
	}
	want := filepath.Join(home, "Creative/My Fonts")
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}

	rel, _, err := ExpandTarget(dir, "../shared/fonts", nil)
	if err != nil {
		t.Fatalf("ExpandTarget relative failed: %v", err)
	}
	wantRel := filepath.Clean(filepath.Join(dir, "../shared/fonts"))
	if rel != wantRel {
		t.Fatalf("got %q, want %q", rel, wantRel)
	}
}

func TestLoadGlobalVarsFormats(t *testing.T) {
	dir := t.TempDir()

	flatPath := filepath.Join(dir, "flat.yaml")
	if err := os.WriteFile(flatPath, []byte("MODELS_DIR: /mnt/models\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := LoadGlobalVarsFrom(flatPath)
	if err != nil || got["MODELS_DIR"] != "/mnt/models" {
		t.Fatalf("flat global vars failed: got=%v err=%v", got, err)
	}

	nestedPath := filepath.Join(dir, "nested.yaml")
	if err := os.WriteFile(nestedPath, []byte("vars:\n  MODELS_DIR: /data/models\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err = LoadGlobalVarsFrom(nestedPath)
	if err != nil || got["MODELS_DIR"] != "/data/models" {
		t.Fatalf("nested global vars failed: got=%v err=%v", got, err)
	}
}

func TestNormalizeLocalPath(t *testing.T) {
	valid := map[string]string{
		"assets/fonts":    "assets/fonts",
		"./assets/fonts/": "assets/fonts",
		"a/b/../c":        "a/c",
	}
	for in, want := range valid {
		got, err := NormalizeLocalPath(in)
		if err != nil {
			t.Errorf("NormalizeLocalPath(%q) unexpected error: %v", in, err)
		}
		if got != want {
			t.Errorf("NormalizeLocalPath(%q) = %q, want %q", in, got, want)
		}
	}

	invalid := []string{"", ".", "..", "../outside", "/abs/path", ".git/hooks", ".clilk/state.json"}
	for _, in := range invalid {
		if got, err := NormalizeLocalPath(in); err == nil {
			t.Errorf("NormalizeLocalPath(%q) expected error, got %q", in, got)
		}
	}
}

func TestParseAddArgs(t *testing.T) {
	l, tgt, err := ParseAddArgs([]string{"assets/fonts", "~/Fonts"})
	if err != nil || l != "assets/fonts" || tgt != "~/Fonts" {
		t.Fatalf("2-arg failed: %q %q %v", l, tgt, err)
	}

	l, tgt, err = ParseAddArgs([]string{"assets/fonts", "->", "~/Fonts"})
	if err != nil || l != "assets/fonts" || tgt != "~/Fonts" {
		t.Fatalf("ascii arrow failed: %q %q %v", l, tgt, err)
	}

	l, tgt, err = ParseAddArgs([]string{"assets/fonts", "→", "~/Fonts"})
	if err != nil || l != "assets/fonts" || tgt != "~/Fonts" {
		t.Fatalf("unicode arrow failed: %q %q %v", l, tgt, err)
	}

	if _, _, err := ParseAddArgs([]string{"assets/fonts", "to", "~/Fonts"}); err == nil {
		t.Fatalf("expected error for invalid separator")
	}
}
