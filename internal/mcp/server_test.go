package mcp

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
	"github.com/legenki/clilk/internal/config"
	"github.com/legenki/clilk/internal/proc"
	"github.com/legenki/clilk/internal/state"
)

func sendRPC(t *testing.T, srv *Server, lines ...string) []rpcResponse {
	t.Helper()
	input := strings.Join(lines, "\n") + "\n"
	var out bytes.Buffer
	if err := srv.Serve(context.Background(), strings.NewReader(input), &out); err != nil {
		t.Fatalf("Serve failed: %v", err)
	}
	rawLines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if strings.TrimSpace(out.String()) == "" {
		return nil
	}
	resps := make([]rpcResponse, 0, len(rawLines))
	for _, rl := range rawLines {
		var r rpcResponse
		if err := json.Unmarshal([]byte(rl), &r); err != nil {
			t.Fatalf("invalid JSON-RPC response line %q: %v", rl, err)
		}
		resps = append(resps, r)
	}
	return resps
}

func TestMCPProtocolAndFilesystemTools(t *testing.T) {
	proj := t.TempDir()
	sharedFonts := filepath.Join(t.TempDir(), "Fonts")
	_ = os.MkdirAll(sharedFonts, 0o755)

	_ = config.Save(proj, &config.Config{
		Version: 1,
		Profiles: map[string]map[string]string{
			"sketch": {"assets/fonts": sharedFonts},
		},
	})

	srv := NewServer(proj, "0.2.0-test")

	resps := sendRPC(t, srv,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"test"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"ping"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"linked_apply","arguments":{"profile":"sketch"}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"linked_status","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"linked_doctor","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"linked_unlink","arguments":{"profile":"sketch"}}}`,
		`{"jsonrpc":"2.0","id":8,"method":"unknown/method"}`,
		`{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"nonexistent_tool","arguments":{}}}`,
	)

	// 10 lines sent, 1 notification -> 9 responses
	if len(resps) != 9 {
		t.Fatalf("expected 9 responses, got %d", len(resps))
	}

	// initialize echoes protocol version
	initMap, _ := resps[0].Result.(map[string]any)
	if initMap["protocolVersion"] != "2025-03-26" {
		t.Fatalf("unexpected protocolVersion: %+v", initMap)
	}

	// tools/list returns 17 tools
	listMap, _ := resps[2].Result.(map[string]any)
	toolsSlice, _ := listMap["tools"].([]any)
	if len(toolsSlice) != 17 {
		t.Fatalf("expected 17 tools, got %d", len(toolsSlice))
	}

	// unknown/method -> -32601
	if resps[7].Error == nil || resps[7].Error.Code != -32601 {
		t.Fatalf("expected -32601 for unknown method, got %+v", resps[7])
	}

	// unknown tool -> isError: true
	unkMap, _ := resps[8].Result.(map[string]any)
	if unkMap["isError"] != true {
		t.Fatalf("expected isError=true for unknown tool, got %+v", unkMap)
	}

	// symlink was unlinked cleanly
	if _, err := os.Lstat(filepath.Join(proj, "assets/fonts")); !os.IsNotExist(err) {
		t.Fatalf("expected assets/fonts to be unlinked")
	}
}

func TestMCPBrowserToolsIncludingImageScreenshot(t *testing.T) {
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
			_ = json.Unmarshal(data, &req)
			var resp any
			switch req.Method {
			case "session.new":
				resp = map[string]any{"type": "success", "id": req.ID, "result": map[string]any{"sessionId": "s1"}}
			case "session.subscribe", "session.end", "network.setCacheBehavior", "browsingContext.setViewport":
				resp = map[string]any{"type": "success", "id": req.ID, "result": map[string]any{}}
			case "browsingContext.getTree":
				resp = map[string]any{"type": "success", "id": req.ID, "result": map[string]any{
					"contexts": []map[string]any{{"context": "c1", "url": "http://localhost:5173/"}},
				}}
			case "browsingContext.reload":
				resp = map[string]any{"type": "success", "id": req.ID, "result": map[string]any{"navigation": "n1", "url": "http://localhost:5173/"}}
			case "browsingContext.captureScreenshot":
				png := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 9, 8, 7, 6}
				resp = map[string]any{"type": "success", "id": req.ID, "result": map[string]any{"data": base64.StdEncoding.EncodeToString(png)}}
			case "script.evaluate":
				var p struct{ Expression string }
				_ = json.Unmarshal(req.Params, &p)
				if strings.Contains(p.Expression, "boom") {
					resp = map[string]any{"type": "success", "id": req.ID, "result": map[string]any{
						"type":             "exception",
						"exceptionDetails": map[string]any{"text": "Error: boom", "lineNumber": 1, "columnNumber": 1},
					}}
				} else {
					resp = map[string]any{"type": "success", "id": req.ID, "result": map[string]any{
						"type":   "success",
						"result": map[string]any{"type": "number", "value": 99},
					}}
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
	bsrv, err := browser.NewBridgeServer(ctx, browser.BridgeConfig{
		ProjectRoot: proj,
		WSURL:       wsURL,
		SocketPath:  sockPath,
	})
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = bsrv.ServeUnix(ctx, sockPath) }()

	bc := browser.NewBridgeClient(sockPath)
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if h, err := bc.Health(ctx); err == nil && h.OK {
			break
		}
	}

	st := state.NewEmpty()
	st.Contexts["browser"] = state.AttachedContext{
		Name:   "browser",
		Type:   "firefox-bidi",
		Socket: sockPath,
	}
	_ = state.Save(proj, st)

	srv := NewServer(proj, "0.2.0-test")
	resps := sendRPC(t, srv,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"linked_page_tabs","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"linked_page_eval","arguments":{"expression":"99"}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"linked_page_eval","arguments":{"expression":"throw new Error('boom')"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"linked_page_console","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"linked_page_reload","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"linked_page_screenshot","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"linked_page_viewport","arguments":{"width":900,"height":800}}}`,
	)

	if len(resps) != 7 {
		t.Fatalf("expected 7 responses, got %d", len(resps))
	}

	// Eval exception returns isError: true
	exMap, _ := resps[2].Result.(map[string]any)
	if exMap["isError"] != true {
		t.Fatalf("expected isError=true for JS exception, got %+v", exMap)
	}

	// Screenshot returns MCP image block
	shotMap, _ := resps[5].Result.(map[string]any)
	blocks, _ := shotMap["content"].([]any)
	if len(blocks) < 2 {
		t.Fatalf("expected image + text content blocks, got %+v", shotMap)
	}
	imgBlock, _ := blocks[0].(map[string]any)
	if imgBlock["type"] != "image" || imgBlock["mimeType"] != "image/png" {
		t.Fatalf("expected image/png block, got %+v", imgBlock)
	}
	decoded, err := base64.StdEncoding.DecodeString(imgBlock["data"].(string))
	if err != nil || len(decoded) < 8 || string(decoded[1:4]) != "PNG" {
		t.Fatalf("invalid PNG base64 in screenshot block: err=%v len=%d", err, len(decoded))
	}

	// Viewport resize succeeds without error
	vpMap, _ := resps[6].Result.(map[string]any)
	if vpMap["isError"] == true {
		t.Fatalf("expected linked_page_viewport to succeed, got %+v", vpMap)
	}
}

func TestMCPPageDiffAndProcTools(t *testing.T) {
	proj := t.TempDir()

	// Create two 20x20 PNGs (one black, one with a 5x5 red corner)
	writePNG := func(name string, redCorner bool) string {
		img := image.NewRGBA(image.Rect(0, 0, 20, 20))
		for y := 0; y < 20; y++ {
			for x := 0; x < 20; x++ {
				if redCorner && x < 5 && y < 5 {
					img.SetRGBA(x, y, color.RGBA{255, 0, 0, 255})
				} else {
					img.SetRGBA(x, y, color.RGBA{0, 0, 0, 255})
				}
			}
		}
		p := filepath.Join(proj, name)
		var buf bytes.Buffer
		_ = png.Encode(&buf, img)
		_ = os.WriteFile(p, buf.Bytes(), 0o644)
		return p
	}
	beforeP := writePNG("before.png", false)
	afterP := writePNG("after.png", true)

	// Start in-process proc.Daemon
	sockPath := proc.SocketPath(proj)
	d, err := proc.NewDaemon(proc.DaemonConfig{
		ProjectRoot: proj,
		SocketPath:  sockPath,
		ShellCmd:    "echo 'PROC_READY'; echo 'ERROR: test boom' >&2; sleep 10",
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

	srv := NewServer(proj, "0.2.0-test")
	diffCall, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{
			"name":      "linked_page_diff",
			"arguments": map[string]any{"before": beforeP, "after": afterP},
		},
	})
	resps := sendRPC(t, srv,
		string(diffCall),
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"linked_proc_status","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"linked_proc_logs","arguments":{"errors_only":true}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"linked_proc_restart","arguments":{}}}`,
	)

	if len(resps) != 4 {
		t.Fatalf("expected 4 responses, got %d", len(resps))
	}

	// linked_page_diff returns image + text JSON
	diffMap, _ := resps[0].Result.(map[string]any)
	blocks, _ := diffMap["content"].([]any)
	if len(blocks) < 2 {
		t.Fatalf("expected image + text blocks from linked_page_diff, got %+v", diffMap)
	}
	if blocks[0].(map[string]any)["type"] != "image" {
		t.Fatalf("expected first block to be image, got %+v", blocks[0])
	}

	// linked_proc_logs captured ERROR
	logsMap, _ := resps[2].Result.(map[string]any)
	logsText := logsMap["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(logsText, "test boom") {
		t.Fatalf("expected 'test boom' in linked_proc_logs: %s", logsText)
	}

	// linked_proc_restart bumped generation to 2
	restMap, _ := resps[3].Result.(map[string]any)
	restText := restMap["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(restText, `"generation": 2`) {
		t.Fatalf("expected generation 2 after restart: %s", restText)
	}

	_ = pc.Shutdown(ctx)
}
