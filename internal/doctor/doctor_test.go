package doctor

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/legenki/clilk/internal/config"
	"github.com/legenki/clilk/internal/linker"
	"github.com/legenki/clilk/internal/state"
)

func hasCheck(rep *Report, check, severity string) bool {
	for _, iss := range rep.Issues {
		if iss.Check == check && (severity == "" || iss.Severity == severity) {
			return true
		}
	}
	return false
}

func TestDoctorHealthyWorkspace(t *testing.T) {
	shared := filepath.Join(t.TempDir(), "Fonts")
	_ = os.MkdirAll(shared, 0o755)

	proj := t.TempDir()
	_ = os.MkdirAll(filepath.Join(proj, ".git", "info"), 0o755)
	_ = config.Save(proj, &config.Config{
		Version: 1,
		Profiles: map[string]map[string]string{
			"sketch": {"assets/fonts": shared},
		},
	})
	if _, err := linker.Apply(proj, "sketch", linker.ApplyOptions{}); err != nil {
		t.Fatal(err)
	}

	rep, err := Run(proj, false)
	if err != nil {
		t.Fatalf("doctor.Run failed: %v", err)
	}
	if !rep.Healthy || rep.Summary.Error != 0 || rep.Summary.Warn != 0 {
		t.Fatalf("expected healthy workspace with 0 warnings/errors, got %+v", rep)
	}
}

func TestDoctorDetectsBrokenSymlinkAndFixesMissingLinkAndGitExclude(t *testing.T) {
	shared := filepath.Join(t.TempDir(), "Fonts")
	brokenTarget := filepath.Join(t.TempDir(), "Gone")
	_ = os.MkdirAll(shared, 0o755)
	_ = os.MkdirAll(brokenTarget, 0o755)

	proj := t.TempDir()
	_ = os.MkdirAll(filepath.Join(proj, ".git", "info"), 0o755)
	_ = config.Save(proj, &config.Config{
		Version: 1,
		Profiles: map[string]map[string]string{
			"sketch": {
				"assets/fonts": shared,
				"assets/gone":  brokenTarget,
			},
		},
	})
	if _, err := linker.Apply(proj, "sketch", linker.ApplyOptions{}); err != nil {
		t.Fatal(err)
	}

	// Break one target, remove one symlink, wipe git exclude
	_ = os.RemoveAll(brokenTarget)
	_ = os.Remove(filepath.Join(proj, "assets/fonts"))
	_ = os.WriteFile(filepath.Join(proj, ".git", "info", "exclude"), []byte(""), 0o644)

	rep, err := Run(proj, false)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Healthy {
		t.Fatalf("expected unhealthy report")
	}
	if !hasCheck(rep, "broken_symlink", SeverityError) {
		t.Fatalf("expected broken_symlink error, got %+v", rep.Issues)
	}
	if !hasCheck(rep, "managed_links", SeverityError) {
		t.Fatalf("expected missing managed_links error, got %+v", rep.Issues)
	}
	if !hasCheck(rep, "git_exclude", SeverityWarn) {
		t.Fatalf("expected git_exclude warn, got %+v", rep.Issues)
	}

	// Run --fix: recreates missing symlink and syncs git exclude
	fixedRep, err := Run(proj, true)
	if err != nil {
		t.Fatal(err)
	}
	if fixedRep.Summary.Fixed < 2 {
		t.Fatalf("expected at least 2 fixed items, got %+v", fixedRep.Summary)
	}
	if _, err := os.Lstat(filepath.Join(proj, "assets/fonts")); err != nil {
		t.Fatalf("expected missing symlink to be recreated: %v", err)
	}
	if !hasCheck(fixedRep, "git_exclude", SeverityOK) {
		t.Fatalf("expected git_exclude to be fixed")
	}
}

func TestDoctorViteAndDockerWarnings(t *testing.T) {
	shared := filepath.Join(t.TempDir(), "Models")
	_ = os.MkdirAll(shared, 0o755)

	proj := t.TempDir()
	_ = config.Save(proj, &config.Config{
		Version: 1,
		Profiles: map[string]map[string]string{
			"local-gpu": {"models/kimi": shared},
		},
	})
	_ = os.WriteFile(filepath.Join(proj, "vite.config.ts"), []byte("export default { plugins: [] }\n"), 0o644)
	_ = os.WriteFile(filepath.Join(proj, "Dockerfile"), []byte("FROM python:3.12\n"), 0o644)

	if _, err := linker.Apply(proj, "local-gpu", linker.ApplyOptions{}); err != nil {
		t.Fatal(err)
	}

	rep, err := Run(proj, false)
	if err != nil {
		t.Fatal(err)
	}
	if !hasCheck(rep, "vite_fs_allow", SeverityWarn) {
		t.Fatalf("expected vite_fs_allow warn, got %+v", rep.Issues)
	}
	if !hasCheck(rep, "docker_symlink_escape", SeverityWarn) {
		t.Fatalf("expected docker_symlink_escape warn, got %+v", rep.Issues)
	}

	// Configuring server.fs.allow silences vite warning
	_ = os.WriteFile(filepath.Join(proj, "vite.config.ts"), []byte("export default { server: { fs: { allow: ['.', '..'] } } }\n"), 0o644)
	rep2, err := Run(proj, false)
	if err != nil {
		t.Fatal(err)
	}
	if !hasCheck(rep2, "vite_fs_allow", SeverityOK) {
		t.Fatalf("expected vite_fs_allow ok after config update, got %+v", rep2.Issues)
	}
}

func TestDoctorDetectsAndFixesStaleBrowserContext(t *testing.T) {
	proj := t.TempDir()
	_ = config.Save(proj, config.DefaultConfig())

	st := state.NewEmpty()
	st.Contexts["browser"] = state.AttachedContext{
		Name:       "browser",
		Type:       "firefox-bidi",
		AttachedAt: time.Now().UTC(),
		PID:        999999,
		Socket:     "/tmp/clilk-nonexistent-stale.sock",
	}
	if err := state.Save(proj, st); err != nil {
		t.Fatal(err)
	}

	rep, err := Run(proj, false)
	if err != nil {
		t.Fatal(err)
	}
	if !hasCheck(rep, "contexts", SeverityWarn) {
		t.Fatalf("expected stale contexts warn, got %+v", rep.Issues)
	}

	fixed, err := Run(proj, true)
	if err != nil {
		t.Fatal(err)
	}
	if fixed.Summary.Fixed < 1 {
		t.Fatalf("expected stale context to be fixed, got %+v", fixed.Summary)
	}
	reloaded, _ := state.Load(proj)
	if _, exists := reloaded.Contexts["browser"]; exists {
		t.Fatalf("expected stale browser context to be removed from state")
	}
}

func TestDoctorWithoutConfigIsHealthy(t *testing.T) {
	rep, err := Run(t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	if !rep.Healthy || rep.Summary.Error != 0 || rep.Summary.Warn != 0 {
		t.Fatalf("a project without clilk.yaml should not report problems: %+v", rep)
	}
}

func TestDoctorWithoutConfigDetectsAndFixesStaleContext(t *testing.T) {
	proj := t.TempDir()
	st := state.NewEmpty()
	st.Contexts["browser"] = state.AttachedContext{
		Name:       "browser",
		Type:       "firefox-bidi",
		AttachedAt: time.Now().UTC(),
		PID:        999999,
		Socket:     "/tmp/clilk-nonexistent-stale-noconfig.sock",
	}
	if err := state.Save(proj, st); err != nil {
		t.Fatal(err)
	}

	rep, err := Run(proj, false)
	if err != nil {
		t.Fatal(err)
	}
	if !hasCheck(rep, "contexts", SeverityWarn) {
		t.Fatalf("expected stale contexts warn even without clilk.yaml, got %+v", rep.Issues)
	}

	fixed, err := Run(proj, true)
	if err != nil {
		t.Fatal(err)
	}
	if fixed.Summary.Fixed < 1 {
		t.Fatalf("expected stale context to be fixed without clilk.yaml, got %+v", fixed.Summary)
	}
	reloaded, _ := state.Load(proj)
	if _, exists := reloaded.Contexts["browser"]; exists {
		t.Fatalf("expected stale browser context to be removed from state")
	}
}
