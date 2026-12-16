package gitexclude

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSyncPreservesUserRulesAndUpdatesIdempotently(t *testing.T) {
	repo := t.TempDir()
	excludeDir := filepath.Join(repo, ".git", "info")
	if err := os.MkdirAll(excludeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	excludeFile := filepath.Join(excludeDir, "exclude")
	initial := "# user rules\n*.log\n.env.local\n"
	if err := os.WriteFile(excludeFile, []byte(initial), 0o644); err != nil {
		t.Fatal(err)
	}

	updated, inRepo, err := Sync(repo, []string{"assets/fonts", "assets/images"})
	if err != nil || !inRepo || !updated {
		t.Fatalf("first Sync: updated=%v inRepo=%v err=%v", updated, inRepo, err)
	}

	data, _ := os.ReadFile(excludeFile)
	content := string(data)
	if !strings.Contains(content, "*.log\n.env.local") {
		t.Fatalf("user rules lost:\n%s", content)
	}
	for _, want := range []string{"/.clilk/", "/clilk.local.yaml", "/assets/fonts", "/assets/images"} {
		if !strings.Contains(content, want) {
			t.Fatalf("missing %q in:\n%s", want, content)
		}
	}

	// Second call is idempotent
	updated, inRepo, err = Sync(repo, []string{"assets/fonts", "assets/images"})
	if err != nil || !inRepo || updated {
		t.Fatalf("second Sync should be no-op: updated=%v inRepo=%v err=%v", updated, inRepo, err)
	}

	synced, inRepo, missing, err := IsSynced(repo, []string{"assets/fonts", "assets/images"})
	if err != nil || !inRepo || !synced || len(missing) != 0 {
		t.Fatalf("IsSynced failed: synced=%v inRepo=%v missing=%v err=%v", synced, inRepo, missing, err)
	}

	// Unlinking removes paths while keeping .clilk/ and clilk.local.yaml
	updated, _, err = Sync(repo, nil)
	if err != nil || !updated {
		t.Fatalf("third Sync failed: updated=%v err=%v", updated, err)
	}
	data, _ = os.ReadFile(excludeFile)
	content = string(data)
	if strings.Contains(content, "/assets/fonts") {
		t.Fatalf("stale link not removed:\n%s", content)
	}
	if !strings.Contains(content, "/.clilk/") || !strings.Contains(content, "/clilk.local.yaml") {
		t.Fatalf("clilk metadata entries should stay excluded:\n%s", content)
	}
}

func TestSyncSubdirectoryAndWorktree(t *testing.T) {
	// Subdirectory inside a git repo
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".git", "info"), 0o755); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(repo, "apps", "sketch")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}

	updated, inRepo, err := Sync(sub, []string{"assets/fonts"})
	if err != nil || !inRepo || !updated {
		t.Fatalf("subdir Sync failed: updated=%v inRepo=%v err=%v", updated, inRepo, err)
	}
	data, _ := os.ReadFile(filepath.Join(repo, ".git", "info", "exclude"))
	if !strings.Contains(string(data), "/apps/sketch/assets/fonts") {
		t.Fatalf("expected subdir-prefixed entry, got:\n%s", string(data))
	}

	// Worktree (.git file with commondir)
	mainGit := filepath.Join(t.TempDir(), "main.git")
	wtGit := filepath.Join(mainGit, "worktrees", "wt1")
	if err := os.MkdirAll(filepath.Join(mainGit, "info"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(wtGit, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wtGit, "commondir"), []byte("../..\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	wtDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(wtDir, ".git"), []byte("gitdir: "+wtGit+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	updated, inRepo, err = Sync(wtDir, []string{"models/kimi"})
	if err != nil || !inRepo || !updated {
		t.Fatalf("worktree Sync failed: updated=%v inRepo=%v err=%v", updated, inRepo, err)
	}
	data, _ = os.ReadFile(filepath.Join(mainGit, "info", "exclude"))
	if !strings.Contains(string(data), "/models/kimi") {
		t.Fatalf("expected worktree entry in common exclude, got:\n%s", string(data))
	}
}

func TestSyncOutsideGitRepoNoOps(t *testing.T) {
	dir := t.TempDir()
	updated, inRepo, err := Sync(dir, []string{"assets/fonts"})
	if err != nil || inRepo || updated {
		t.Fatalf("expected clean no-op outside git repo: updated=%v inRepo=%v err=%v", updated, inRepo, err)
	}
}
