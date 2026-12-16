package cli

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/legenki/clilk/internal/browser"
	"github.com/legenki/clilk/internal/doctor"
	"github.com/legenki/clilk/internal/linker"
	"github.com/legenki/clilk/internal/output"
	"github.com/legenki/clilk/internal/proc"
	"github.com/legenki/clilk/internal/state"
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

func TestCLIPageAndContextCommandsEndToEnd(t *testing.T) {
	// Spin up an in-process mock WebDriver BiDi WebSocket server
	upgrader := websocket.Upgrader{CheckOrigin: func(r *http.Request) bool { return true }}
	wsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		for {
			_, data, err := conn.ReadMessage()
			if err != nil {
				return
			}
			var req struct {
				ID     int64           `json:"id"`
				Method string          `json:"method"`
				Params json.RawMessage `json:"params"`
			}
			if err := json.Unmarshal(data, &req); err != nil {
				continue
			}
			var resp any
			switch req.Method {
			case "session.new":
				resp = map[string]any{"type": "success", "id": req.ID, "result": map[string]any{"sessionId": "s1"}}
			case "session.subscribe", "session.end", "browsingContext.activate", "network.setCacheBehavior":
				resp = map[string]any{"type": "success", "id": req.ID, "result": map[string]any{}}
			case "browsingContext.getTree":
				resp = map[string]any{
					"type": "success",
					"id":   req.ID,
					"result": map[string]any{
						"contexts": []map[string]any{
							{"context": "c1", "url": "http://localhost:5173/"},
						},
					},
				}
			case "browsingContext.reload":
				resp = map[string]any{"type": "success", "id": req.ID, "result": map[string]any{"navigation": "n1", "url": "http://localhost:5173/"}}
			case "browsingContext.captureScreenshot":
				png := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 1, 2, 3, 4}
				resp = map[string]any{"type": "success", "id": req.ID, "result": map[string]any{"data": base64.StdEncoding.EncodeToString(png)}}
			case "script.evaluate":
				var p struct{ Expression string }
				_ = json.Unmarshal(req.Params, &p)
				if strings.Contains(p.Expression, "visibilityState") {
					resp = map[string]any{
						"type": "success", "id": req.ID,
						"result": map[string]any{
							"type": "success",
							"result": map[string]any{
								"type": "object",
								"value": []any{
									[]any{"title", map[string]any{"type": "string", "value": "Sketch"}},
									[]any{"visible", map[string]any{"type": "boolean", "value": true}},
									[]any{"focused", map[string]any{"type": "boolean", "value": true}},
								},
							},
						},
					}
				} else {
					resp = map[string]any{
						"type": "success", "id": req.ID,
						"result": map[string]any{
							"type":   "success",
							"result": map[string]any{"type": "number", "value": 42},
						},
					}
				}
			}
			_ = conn.WriteJSON(resp)
		}
	}))
	defer wsSrv.Close()

	proj := t.TempDir()
	sockPath := browser.SocketPath(proj)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	wsURL := "ws" + strings.TrimPrefix(wsSrv.URL, "http") + "/session"
	srv, err := browser.NewBridgeServer(ctx, browser.BridgeConfig{
		ProjectRoot: proj,
		WSURL:       wsURL,
		SocketPath:  sockPath,
	})
	if err != nil {
		t.Fatalf("NewBridgeServer: %v", err)
	}
	go func() { _ = srv.ServeUnix(ctx, sockPath) }()

	// Wait for socket ready
	bc := browser.NewBridgeClient(sockPath)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if h, err := bc.Health(ctx); err == nil && h.OK {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	st := state.NewEmpty()
	st.Contexts["browser"] = state.AttachedContext{
		Name:       "browser",
		Type:       "firefox-bidi",
		AttachedAt: time.Now().UTC(),
		PID:        os.Getpid(),
		Socket:     sockPath,
		Meta:       map[string]string{"ws_url": wsURL},
	}
	if err := state.Save(proj, st); err != nil {
		t.Fatal(err)
	}

	// ctx list --json
	out, _, err := runCLI(t, proj, "ctx", "list", "--json")
	if err != nil || !strings.Contains(out, `"alive"`) {
		t.Fatalf("ctx list failed: err=%v out=%s", err, out)
	}

	// page tabs --json
	out, _, err = runCLI(t, proj, "page", "tabs", "--json")
	if err != nil || !strings.Contains(out, `"Sketch"`) {
		t.Fatalf("page tabs failed: err=%v out=%s", err, out)
	}

	// page use --match localhost:5173
	out, _, err = runCLI(t, proj, "page", "use", "--match", "localhost:5173", "--json")
	if err != nil || !strings.Contains(out, `"c1"`) {
		t.Fatalf("page use failed: err=%v out=%s", err, out)
	}

	// page title --json
	out, _, err = runCLI(t, proj, "page", "title", "--json")
	if err != nil || !strings.Contains(out, `"Sketch"`) {
		t.Fatalf("page title failed: err=%v out=%s", err, out)
	}

	// page eval --json
	out, _, err = runCLI(t, proj, "page", "eval", "21*2", "--json")
	if err != nil || !strings.Contains(out, `"42"`) {
		t.Fatalf("page eval failed: err=%v out=%s", err, out)
	}

	// page console --json
	out, _, err = runCLI(t, proj, "page", "console", "--json")
	if err != nil || !strings.Contains(out, `"grouped": true`) {
		t.Fatalf("page console failed: err=%v out=%s", err, out)
	}
	out, _, err = runCLI(t, proj, "page", "console", "--raw", "--json")
	if err != nil || !strings.Contains(out, `"grouped": false`) {
		t.Fatalf("page console --raw failed: err=%v out=%s", err, out)
	}

	// page reload --json
	out, _, err = runCLI(t, proj, "page", "reload", "--json")
	if err != nil || !strings.Contains(out, `"n1"`) {
		t.Fatalf("page reload failed: err=%v out=%s", err, out)
	}

	// page screenshot --json
	shotPath := filepath.Join(proj, "shot.png")
	out, _, err = runCLI(t, proj, "page", "screenshot", shotPath, "--json")
	if err != nil {
		t.Fatalf("page screenshot failed: err=%v out=%s", err, out)
	}
	if data, rerr := os.ReadFile(shotPath); rerr != nil || len(data) < 8 || string(data[1:4]) != "PNG" {
		t.Fatalf("expected valid PNG file at %s: len=%d err=%v", shotPath, len(data), rerr)
	}

	// ctx detach browser --json
	out, _, err = runCLI(t, proj, "ctx", "detach", "browser", "--json")
	if err != nil || !strings.Contains(out, `"detached": true`) {
		t.Fatalf("ctx detach failed: err=%v out=%s", err, out)
	}
}

func TestCLIAgentAndMCPConfigCommands(t *testing.T) {
	proj := t.TempDir()

	// Mock OpenAI-compatible chat completions server
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]any{"role": "assistant", "content": "All assets look good."}},
			},
		})
	}))
	defer llmSrv.Close()

	// Attach local agent pointing at mock server
	out, _, err := runCLI(t, proj, "ctx", "attach", "agent", "local", "--base-url", llmSrv.URL, "--model", "test-model", "--json")
	if err != nil || !strings.Contains(out, `"test-model"`) {
		t.Fatalf("ctx attach agent failed: err=%v out=%s", err, out)
	}

	// ctx list shows agent
	out, _, err = runCLI(t, proj, "ctx", "list", "--json")
	if err != nil || !strings.Contains(out, `"agent"`) {
		t.Fatalf("ctx list failed: err=%v out=%s", err, out)
	}

	// ask uses attached local agent
	out, _, err = runCLI(t, proj, "ask", "check status", "--json")
	if err != nil || !strings.Contains(out, `"All assets look good."`) {
		t.Fatalf("ask failed: err=%v out=%s", err, out)
	}

	// detach agent
	out, _, err = runCLI(t, proj, "ctx", "detach", "agent", "--json")
	if err != nil || !strings.Contains(out, `"detached": true`) {
		t.Fatalf("ctx detach agent failed: err=%v out=%s", err, out)
	}

	// mcp --print-config outputs valid JSON with mcpServers.clilk
	out, _, err = runCLI(t, proj, "mcp", "--print-config")
	if err != nil || !strings.Contains(out, `"mcpServers"`) || !strings.Contains(out, `"clilk"`) {
		t.Fatalf("mcp --print-config failed: err=%v out=%s", err, out)
	}
}

func TestParseAskArgs(t *testing.T) {
	cases := []struct {
		explicit     string
		args         []string
		wantProvider string
		wantPrompt   string
	}{
		{"", []string{"agy", "check console"}, "agy", "check console"},
		{"", []string{"claude", "check", "console"}, "claude", "check console"},
		{"", []string{"fm"}, "fm", ""},
		{"", []string{"grok", "hi"}, "grok", "hi"},
		{"", []string{"claude is great"}, "", "claude is great"},
		{"grok", []string{"agy", "vs", "claude"}, "grok", "agy vs claude"},
	}
	for _, tc := range cases {
		p, pr := ParseAskArgs(tc.explicit, tc.args)
		if p != tc.wantProvider || pr != tc.wantPrompt {
			t.Errorf("ParseAskArgs(%q, %v) = (%q, %q), want (%q, %q)", tc.explicit, tc.args, p, pr, tc.wantProvider, tc.wantPrompt)
		}
	}
}

func TestCLIAskWithKeylessCLIBackendsAndPipe(t *testing.T) {
	proj := t.TempDir()
	binDir := t.TempDir()

	for _, name := range []string{"agy", "claude", "fm"} {
		script := "#!/bin/sh\necho \"FROM_" + strings.ToUpper(name) + "\"\n"
		if err := os.WriteFile(filepath.Join(binDir, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	// Direct shorthand: clilk ask agy/claude/fm "..."
	for _, name := range []string{"agy", "claude", "fm"} {
		out, _, err := runCLI(t, proj, "ask", name, "hello world", "--no-context", "--json")
		if err != nil || !strings.Contains(out, `"FROM_`+strings.ToUpper(name)+`"`) {
			t.Fatalf("clilk ask %s failed: err=%v out=%s", name, err, out)
		}
	}

	// Piped stdin: echo "from pipe" | clilk ask fm --json
	cmd, _ := NewRootCmd()
	var stdout, stderr bytes.Buffer
	cmd.SetIn(strings.NewReader("from pipe"))
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs(NormalizeArgs([]string{"-C", proj, "ask", "fm", "--no-context", "--json"}))
	if err := cmd.Execute(); err != nil || !strings.Contains(stdout.String(), `"FROM_FM"`) {
		t.Fatalf("piped clilk ask fm failed: err=%v out=%s stderr=%s", err, stdout.String(), stderr.String())
	}

	// Attach agy -> clilk ask "using attached"
	out, _, err := runCLI(t, proj, "ctx", "attach", "agent", "agy", "--json")
	if err != nil || !strings.Contains(out, `"mode": "cli"`) {
		t.Fatalf("ctx attach agent agy failed: err=%v out=%s", err, out)
	}
	out, _, err = runCLI(t, proj, "ask", "using attached", "--no-context", "--json")
	if err != nil || !strings.Contains(out, `"FROM_AGY"`) {
		t.Fatalf("clilk ask using attached agy failed: err=%v out=%s", err, out)
	}
}

func TestCLIPageDiffAndDevtapCommands(t *testing.T) {
	proj := t.TempDir()

	// Offline page diff + --fail-on-diff
	makePNG := func(name string, fill color.RGBA) string {
		img := image.NewRGBA(image.Rect(0, 0, 20, 20))
		for y := 0; y < 20; y++ {
			for x := 0; x < 20; x++ {
				img.SetRGBA(x, y, fill)
			}
		}
		p := filepath.Join(proj, name)
		var buf bytes.Buffer
		_ = png.Encode(&buf, img)
		_ = os.WriteFile(p, buf.Bytes(), 0o644)
		return p
	}
	p1 := makePNG("a.png", color.RGBA{0, 0, 0, 255})
	p2 := makePNG("b.png", color.RGBA{255, 0, 0, 255})
	diffOut := filepath.Join(proj, "diff.png")

	out, _, err := runCLI(t, proj, "page", "diff", p1, p2, "-o", diffOut, "--json")
	if err != nil || !strings.Contains(out, `"changed_percent": 100`) {
		t.Fatalf("page diff failed: err=%v out=%s", err, out)
	}
	if _, serr := os.Stat(diffOut); serr != nil {
		t.Fatalf("expected diff PNG written to %s", diffOut)
	}
	_, _, failErr := runCLI(t, proj, "page", "diff", p1, p2, "--fail-on-diff", "--json")
	if failErr == nil {
		t.Fatalf("expected --fail-on-diff to return non-zero exit error")
	}

	// Devtap / proc commands against in-process proc.Daemon
	sockPath := proc.SocketPath(proj)
	d, err := proc.NewDaemon(proc.DaemonConfig{
		ProjectRoot: proj,
		SocketPath:  sockPath,
		ShellCmd:    "echo 'HELLO_DEVTAP'; echo 'ERROR: sample fault' >&2; sleep 10",
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = d.ServeUnix(ctx, sockPath) }()

	pc := proc.NewClient(sockPath)
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if h, err := pc.Health(ctx); err == nil && h.OK {
			break
		}
	}
	time.Sleep(150 * time.Millisecond)

	st := state.NewEmpty()
	st.Contexts["proc"] = state.AttachedContext{Name: "proc", Type: "devtap", Socket: sockPath}
	_ = state.Save(proj, st)

	out, _, err = runCLI(t, proj, "devtap", "status", "--json")
	if err != nil || !strings.Contains(out, `"running": true`) {
		t.Fatalf("devtap status failed: err=%v out=%s", err, out)
	}
	out, _, err = runCLI(t, proj, "devtap", "logs", "--errors", "--json")
	if err != nil || !strings.Contains(out, "sample fault") {
		t.Fatalf("devtap logs --errors failed: err=%v out=%s", err, out)
	}
	out, _, err = runCLI(t, proj, "devtap", "restart", "--json")
	if err != nil || !strings.Contains(out, `"generation": 2`) {
		t.Fatalf("devtap restart failed: err=%v out=%s", err, out)
	}
	out, _, err = runCLI(t, proj, "devtap", "down", "--json")
	if err != nil || !strings.Contains(out, `"detached": true`) {
		t.Fatalf("devtap down failed: err=%v out=%s", err, out)
	}
}
