package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFakeCLI(t *testing.T, dir, name, body string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	content := "#!/bin/sh\n" + body + "\n"
	if err := os.WriteFile(p, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestAskCLIAgyArgsAndContext(t *testing.T) {
	proj := t.TempDir()
	binDir := t.TempDir()
	argsFile := filepath.Join(t.TempDir(), "agy.args")

	fakeBin := writeFakeCLI(t, binDir, "agy",
		`printf '%s\n' "$@" > "`+argsFile+`"; echo "AGY_REPLY_OK"`,
	)

	res, err := Ask(context.Background(), proj, "check my fonts", AskOptions{
		Provider: "agy",
		Model:    "gemini-pro",
		Binary:   fakeBin,
	})
	if err != nil {
		t.Fatalf("Ask agy failed: %v", err)
	}
	if res.Mode != ModeCLI || res.Provider != "agy" || res.Answer != "AGY_REPLY_OK" {
		t.Fatalf("unexpected AskResult: %+v", res)
	}

	rawArgs, _ := os.ReadFile(argsFile)
	got := string(rawArgs)
	for _, want := range []string{"--output-format", "text", "--disable-slash-commands", "--model", "gemini-pro", "--print", "check my fonts", "project_root"} {
		if !strings.Contains(got, want) {
			t.Fatalf("expected %q in agy args:\n%s", want, got)
		}
	}
}

func TestAskCLIClaudeArgsAndMCPConfigCleanup(t *testing.T) {
	proj := t.TempDir()
	binDir := t.TempDir()
	argsFile := filepath.Join(t.TempDir(), "claude.args")
	mcpPathFile := filepath.Join(t.TempDir(), "mcp.path")

	fakeBin := writeFakeCLI(t, binDir, "claude", `
printf '%s\n' "$@" > "`+argsFile+`"
prev=""
for a in "$@"; do
  if [ "$prev" = "--mcp-config" ]; then
    printf '%s' "$a" > "`+mcpPathFile+`"
    test -f "$a" || exit 99
  fi
  prev="$a"
done
echo "CLAUDE_REPLY_OK"
`)

	res, err := Ask(context.Background(), proj, "inspect errors", AskOptions{
		Provider:  "claude",
		Binary:    fakeBin,
		WithTools: true,
	})
	if err != nil {
		t.Fatalf("Ask claude failed: %v", err)
	}
	if res.Mode != ModeCLI || res.Answer != "CLAUDE_REPLY_OK" {
		t.Fatalf("unexpected AskResult: %+v", res)
	}

	rawArgs, _ := os.ReadFile(argsFile)
	got := string(rawArgs)
	for _, want := range []string{"-p", "--output-format", "text", "--no-session-persistence", "--append-system-prompt", "--mcp-config", "--", "inspect errors"} {
		if !strings.Contains(got, want) {
			t.Fatalf("expected %q in claude args:\n%s", want, got)
		}
	}

	// Temporary MCP config file must be cleaned up after execution
	mcpPathBytes, _ := os.ReadFile(mcpPathFile)
	mcpPath := strings.TrimSpace(string(mcpPathBytes))
	if mcpPath == "" {
		t.Fatalf("expected --mcp-config path to be recorded")
	}
	if _, err := os.Stat(mcpPath); !os.IsNotExist(err) {
		t.Fatalf("expected temporary MCP config %s to be deleted after run", mcpPath)
	}
}

func TestAskCLIFMArgsAndAttachKeyless(t *testing.T) {
	proj := t.TempDir()
	binDir := t.TempDir()
	argsFile := filepath.Join(t.TempDir(), "fm.args")

	fakeBin := writeFakeCLI(t, binDir, "fm",
		`printf '%s\n' "$@" > "`+argsFile+`"; echo "FM_REPLY_OK"`,
	)

	att, err := Attach(proj, AttachOptions{
		Provider: "fm",
		Model:    "pcc",
		Binary:   fakeBin,
	})
	if err != nil {
		t.Fatalf("Attach fm failed: %v", err)
	}
	if att.Mode != ModeCLI || att.Binary != fakeBin || att.Model != "pcc" || att.Warning != "" {
		t.Fatalf("unexpected AttachResult: %+v", att)
	}

	// Uses attached fm without passing --provider or any API key
	res, err := Ask(context.Background(), proj, "summarize status", AskOptions{})
	if err != nil {
		t.Fatalf("Ask fm failed: %v", err)
	}
	if res.Provider != "fm" || res.Model != "pcc" || res.Answer != "FM_REPLY_OK" {
		t.Fatalf("unexpected AskResult: %+v", res)
	}

	rawArgs, _ := os.ReadFile(argsFile)
	got := string(rawArgs)
	for _, want := range []string{"respond", "--no-stream", "--model", "pcc", "-i", "summarize status"} {
		if !strings.Contains(got, want) {
			t.Fatalf("expected %q in fm args:\n%s", want, got)
		}
	}
}
