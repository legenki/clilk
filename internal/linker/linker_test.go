package linker

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/legenki/clilk/internal/config"
	"github.com/legenki/clilk/internal/state"
)

func setupProject(t *testing.T, profiles map[string]map[string]string) string {
	t.Helper()
	proj := t.TempDir()
	if err := os.MkdirAll(filepath.Join(proj, ".git", "info"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{
		Version:  1,
		Profiles: profiles,
	}
	if err := config.Save(proj, cfg); err != nil {
		t.Fatal(err)
	}
	return proj
}

func TestApplyDryRunIdempotentAndUnlink(t *testing.T) {
	sharedFonts := filepath.Join(t.TempDir(), "Fonts")
	if err := os.MkdirAll(sharedFonts, 0o755); err != nil {
		t.Fatal(err)
	}

	proj := setupProject(t, map[string]map[string]string{
		"sketch": {
			"assets/fonts": sharedFonts,
		},
	})

	// Dry run creates nothing
	dryRes, err := Apply(proj, "sketch", ApplyOptions{DryRun: true})
	if err != nil {
		t.Fatalf("dry-run Apply failed: %v", err)
	}
	if len(dryRes.Actions) != 1 || dryRes.Actions[0].Status != "would_create" {
		t.Fatalf("unexpected dry-run actions: %+v", dryRes.Actions)
	}
	if _, err := os.Lstat(filepath.Join(proj, "assets/fonts")); !os.IsNotExist(err) {
		t.Fatalf("dry-run should not create symlink")
	}

	// Real apply
	res, err := Apply(proj, "sketch", ApplyOptions{})
	if err != nil {
		t.Fatalf("Apply failed: %v", err)
	}
	if len(res.Actions) != 1 || res.Actions[0].Status != "created" || !res.GitExcludeUpdated {
		t.Fatalf("unexpected apply result: %+v", res)
	}
	gotTarget, err := os.Readlink(filepath.Join(proj, "assets/fonts"))
	if err != nil || gotTarget != sharedFonts {
		t.Fatalf("symlink target = %q (err=%v), want %q", gotTarget, err, sharedFonts)
	}

	// Idempotent second apply
	res2, err := Apply(proj, "sketch", ApplyOptions{})
	if err != nil {
		t.Fatalf("second Apply failed: %v", err)
	}
	if res2.Actions[0].Status != "unchanged" {
		t.Fatalf("expected unchanged, got %s", res2.Actions[0].Status)
	}

	// Status reports ok
	stRep, err := Status(proj)
	if err != nil {
		t.Fatalf("Status failed: %v", err)
	}
	if len(stRep.Links) != 1 || stRep.Links[0].State != "ok" {
		t.Fatalf("unexpected status links: %+v", stRep.Links)
	}

	// Unlink removes symlink and updates git exclude
	unRes, err := Unlink(proj, "sketch", UnlinkOptions{})
	if err != nil {
		t.Fatalf("Unlink failed: %v", err)
	}
	if len(unRes.Actions) != 1 || unRes.Actions[0].Status != "removed" {
		t.Fatalf("unexpected unlink actions: %+v", unRes.Actions)
	}
	if _, err := os.Lstat(filepath.Join(proj, "assets/fonts")); !os.IsNotExist(err) {
		t.Fatalf("expected symlink to be removed")
	}
	excl, _ := os.ReadFile(filepath.Join(proj, ".git", "info", "exclude"))
	if strings.Contains(string(excl), "/assets/fonts") {
		t.Fatalf("expected /assets/fonts to be removed from exclude:\n%s", string(excl))
	}
}

func TestApplyMissingTargetGuard(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "does-not-exist")
	proj := setupProject(t, map[string]map[string]string{
		"sketch": {"assets/fonts": missing},
	})

	if _, err := Apply(proj, "sketch", ApplyOptions{}); err == nil {
		t.Fatalf("expected error for missing target without --allow-missing")
	}
	if _, err := Apply(proj, "sketch", ApplyOptions{AllowMissing: true}); err != nil {
		t.Fatalf("expected --allow-missing to succeed, got %v", err)
	}
}

func TestApplyNeverSilentlyOverwritesRealFiles(t *testing.T) {
	sharedFonts := filepath.Join(t.TempDir(), "Fonts")
	if err := os.MkdirAll(sharedFonts, 0o755); err != nil {
		t.Fatal(err)
	}
	proj := setupProject(t, map[string]map[string]string{
		"sketch": {"assets/fonts": sharedFonts},
	})

	realDir := filepath.Join(proj, "assets/fonts")
	if err := os.MkdirAll(realDir, 0o755); err != nil {
		t.Fatal(err)
	}
	realFile := filepath.Join(realDir, "keep.txt")
	if err := os.WriteFile(realFile, []byte("important"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Without --force: must fail and keep real dir
	if _, err := Apply(proj, "sketch", ApplyOptions{}); err == nil {
		t.Fatalf("expected conflict error when real directory exists")
	}
	if _, err := os.Stat(realFile); err != nil {
		t.Fatalf("real file should still exist: %v", err)
	}

	// With --force: backs up real directory and creates symlink
	res, err := Apply(proj, "sketch", ApplyOptions{Force: true})
	if err != nil {
		t.Fatalf("Apply --force failed: %v", err)
	}
	if res.Actions[0].Status != "backed_up_and_created" || res.Actions[0].BackupPath == "" {
		t.Fatalf("expected backup_and_created with BackupPath, got %+v", res.Actions[0])
	}
	backupData, err := os.ReadFile(filepath.Join(res.Actions[0].BackupPath, "keep.txt"))
	if err != nil || string(backupData) != "important" {
		t.Fatalf("backup did not preserve data: %q err=%v", string(backupData), err)
	}
}

func TestApplyProfileConflictAndUnmanagedSymlink(t *testing.T) {
	t1 := filepath.Join(t.TempDir(), "T1")
	t2 := filepath.Join(t.TempDir(), "T2")
	_ = os.MkdirAll(t1, 0o755)
	_ = os.MkdirAll(t2, 0o755)

	proj := setupProject(t, map[string]map[string]string{
		"p1": {"assets/fonts": t1},
		"p2": {"assets/fonts": t2},
	})

	if _, err := Apply(proj, "p1", ApplyOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := Apply(proj, "p2", ApplyOptions{}); err == nil {
		t.Fatalf("expected conflict when overwriting another profile's link without --force")
	}
	if _, err := Apply(proj, "p2", ApplyOptions{Force: true}); err != nil {
		t.Fatalf("expected --force to take over link: %v", err)
	}
}

func TestUnlinkSafetyRefusesModifiedOrRealPaths(t *testing.T) {
	t1 := filepath.Join(t.TempDir(), "T1")
	t2 := filepath.Join(t.TempDir(), "T2")
	_ = os.MkdirAll(t1, 0o755)
	_ = os.MkdirAll(t2, 0o755)

	proj := setupProject(t, map[string]map[string]string{
		"sketch": {
			"assets/repointed": t1,
			"assets/real":      t1,
		},
	})

	if _, err := Apply(proj, "sketch", ApplyOptions{}); err != nil {
		t.Fatal(err)
	}

	// Manually repoint symlink to T2
	repointedPath := filepath.Join(proj, "assets/repointed")
	_ = os.Remove(repointedPath)
	_ = os.Symlink(t2, repointedPath)

	// Manually replace symlink with a real directory
	realPath := filepath.Join(proj, "assets/real")
	_ = os.Remove(realPath)
	_ = os.MkdirAll(realPath, 0o755)

	res, err := Unlink(proj, "sketch", UnlinkOptions{})
	if err != nil {
		t.Fatalf("Unlink failed: %v", err)
	}

	statuses := map[string]string{}
	for _, a := range res.Actions {
		statuses[a.Local] = a.Status
	}
	if statuses["assets/repointed"] != "skipped_target_mismatch" {
		t.Fatalf("expected skipped_target_mismatch, got %v", statuses)
	}
	if statuses["assets/real"] != "skipped_not_symlink" {
		t.Fatalf("expected skipped_not_symlink, got %v", statuses)
	}

	// Both must still exist on disk
	if _, err := os.Lstat(repointedPath); err != nil {
		t.Fatalf("repointed symlink was deleted!")
	}
	if _, err := os.Lstat(realPath); err != nil {
		t.Fatalf("real directory was deleted!")
	}

	// State still retains them so doctor can inspect
	st, _ := state.Load(proj)
	if len(st.ManagedLinks) != 2 {
		t.Fatalf("expected 2 managed links retained in state, got %d", len(st.ManagedLinks))
	}
}
