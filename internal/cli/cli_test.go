package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"clilk/internal/doctor"
	"clilk/internal/linker"
	"clilk/internal/output"
)

func runCLI(t *testing.T, dir string, args ...string) (string, string, error) {
	t.Helper()
	cmd, opts := NewRootCmd()
	var stdout, stderr bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	fullArgs := append([]string{"-C", dir}, args...)
	cmd.SetArgs(NormalizeArgs(fullArgs))
	err := cmd.Execute()
	if err != nil {
		if _, isExit := err.(*ExitError); !isExit {
			output.WriteError(&stdout, &stderr, opts.jsonOut, err)
		}
	}
	return stdout.String(), stderr.String(), err
}

func TestCLIEndToEndWorkflow(t *testing.T) {
	proj := t.TempDir()
	if err := os.MkdirAll(filepath.Join(proj, ".git", "info"), 0o755); err != nil {
		t.Fatal(err)
	}
	sharedFonts := filepath.Join(t.TempDir(), "Fonts")
	if err := os.MkdirAll(sharedFonts, 0o755); err != nil {
		t.Fatal(err)
	}

	// 1. init with local var
	out, _, err := runCLI(t, proj, "init", "--var", "SHARED_FONTS="+sharedFonts, "--json")
	if err != nil {
		t.Fatalf("init failed: %v\n%s", err, out)
	}
	var initRes initResult
	if err := json.Unmarshal([]byte(out), &initRes); err != nil {
		t.Fatalf("invalid init JSON: %v\n%s", err, out)
	}
	if !initRes.GitExcludeUpdated {
		t.Fatalf("expected git_exclude_updated=true")
	}

	// 2. add with arrow sugar
	out, _, err = runCLI(t, proj, "add", "assets/fonts", "->", "${SHARED_FONTS}", "--profile", "sketch", "--json")
	if err != nil {
		t.Fatalf("add failed: %v\n%s", err, out)
	}
	var addRes addResult
	if err := json.Unmarshal([]byte(out), &addRes); err != nil {
		t.Fatalf("invalid add JSON: %v\n%s", err, out)
	}
	if addRes.Profile != "sketch" || addRes.Local != "assets/fonts" {
		t.Fatalf("unexpected addRes: %+v", addRes)
	}

	// 3. profile apply --dry-run
	out, _, err = runCLI(t, proj, "profile", "apply", "sketch", "--dry-run", "--json")
	if err != nil {
		t.Fatalf("dry-run apply failed: %v\n%s", err, out)
	}
	var dryApply linker.ApplyResult
	if err := json.Unmarshal([]byte(out), &dryApply); err != nil {
		t.Fatalf("invalid dry-run JSON: %v", err)
	}
	if !dryApply.DryRun || len(dryApply.Actions) != 1 || dryApply.Actions[0].Status != "would_create" {
		t.Fatalf("unexpected dry-run apply: %+v", dryApply)
	}

	// 4. profile apply
	out, _, err = runCLI(t, proj, "profile", "apply", "sketch", "--json")
	if err != nil {
		t.Fatalf("apply failed: %v\n%s", err, out)
	}
	var applyRes linker.ApplyResult
	if err := json.Unmarshal([]byte(out), &applyRes); err != nil {
		t.Fatalf("invalid apply JSON: %v", err)
	}
	if applyRes.Actions[0].Status != "created" {
		t.Fatalf("expected created, got %+v", applyRes.Actions[0])
	}

	// 5. status --json & profile list --json
	out, _, err = runCLI(t, proj, "status", "--json")
	if err != nil {
		t.Fatalf("status failed: %v", err)
	}
	var stRep linker.StatusReport
	if err := json.Unmarshal([]byte(out), &stRep); err != nil {
		t.Fatalf("invalid status JSON: %v", err)
	}
	if len(stRep.ActiveProfiles) != 1 || stRep.ActiveProfiles[0] != "sketch" {
		t.Fatalf("unexpected active profiles: %+v", stRep.ActiveProfiles)
	}

	out, _, err = runCLI(t, proj, "profile", "list", "--json")
	if err != nil {
		t.Fatalf("profile list failed: %v", err)
	}
	if !strings.Contains(out, `"sketch"`) {
		t.Fatalf("expected sketch in profile list JSON:\n%s", out)
	}

	// 6. doctor --json (healthy -> nil err)
	out, _, err = runCLI(t, proj, "doctor", "--json")
	if err != nil {
		t.Fatalf("doctor expected healthy exit 0, got %v\n%s", err, out)
	}
	var docRep doctor.Report
	if err := json.Unmarshal([]byte(out), &docRep); err != nil {
		t.Fatalf("invalid doctor JSON: %v", err)
	}
	if !docRep.Healthy {
		t.Fatalf("expected healthy doctor report: %+v", docRep)
	}

	// 7. ctx list --json
	out, _, err = runCLI(t, proj, "ctx", "list", "--json")
	if err != nil {
		t.Fatalf("ctx list failed: %v", err)
	}
	if strings.TrimSpace(out) != "[]" {
		t.Fatalf("expected empty JSON array from ctx list, got %q", out)
	}

	// 8. profile unlink
	out, _, err = runCLI(t, proj, "profile", "unlink", "sketch", "--json")
	if err != nil {
		t.Fatalf("unlink failed: %v\n%s", err, out)
	}
	if _, statErr := os.Lstat(filepath.Join(proj, "assets/fonts")); !os.IsNotExist(statErr) {
		t.Fatalf("expected symlink removed after unlink")
	}

	// 9. Error JSON formatting on reserved profile name
	out, _, err = runCLI(t, proj, "add", "a", "b", "--profile", "browser", "--json")
	if err == nil {
		t.Fatalf("expected error for reserved profile name")
	}
	var errPayload map[string]string
	if uerr := json.Unmarshal([]byte(out), &errPayload); uerr != nil || errPayload["error"] == "" {
		t.Fatalf("expected valid JSON error object, got: %q (unmarshal err=%v)", out, uerr)
	}
}
