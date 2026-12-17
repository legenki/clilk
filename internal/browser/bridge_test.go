package browser

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestBridgeServerAndClientRoundtrip(t *testing.T) {
	mock := newMockBiDiServer(t)
	proj := t.TempDir()
	sockPath := SocketPath(proj)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	srv, err := NewBridgeServer(ctx, BridgeConfig{
		ProjectRoot: proj,
		WSURL:       mock.wsURL(),
		SocketPath:  sockPath,
	})
	if err != nil {
		t.Fatalf("NewBridgeServer failed: %v", err)
	}

	serveErr := make(chan error, 1)
	go func() {
		serveErr <- srv.ServeUnix(ctx, sockPath)
	}()

	client := NewBridgeClient(sockPath)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if h, err := client.Health(ctx); err == nil && h.OK {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	// Tabs
	tabsResp, err := client.Tabs(ctx)
	if err != nil {
		t.Fatalf("Tabs failed: %v", err)
	}
	if len(tabsResp.Tabs) != 2 {
		t.Fatalf("expected 2 tabs, got %+v", tabsResp.Tabs)
	}
	// Initial auto-selection should have picked active ctx-2
	if tabsResp.SelectedContext != "ctx-2" {
		t.Fatalf("expected initial selected ctx-2, got %q", tabsResp.SelectedContext)
	}

	// Use by index 1
	tab1, err := client.Use(ctx, UseRequest{Index: 1})
	if err != nil || tab1.Context != "ctx-1" {
		t.Fatalf("Use index 1: %+v err=%v", tab1, err)
	}

	// Use by --match localhost:5173 + focus
	tab2, err := client.Use(ctx, UseRequest{Match: "localhost:5173", Focus: true})
	if err != nil || tab2.Context != "ctx-2" {
		t.Fatalf("Use match: %+v err=%v", tab2, err)
	}
	if mock.activatedID != "ctx-2" {
		t.Fatalf("expected browsingContext.activate for ctx-2, got %q", mock.activatedID)
	}

	// Title
	titleResp, err := client.Title(ctx)
	if err != nil || titleResp.Title != "Hydra Sketch" {
		t.Fatalf("Title: %+v err=%v", titleResp, err)
	}

	// Eval guard: ctx-1 is https://example.com, outside the default allowlist
	if _, err := client.Use(ctx, UseRequest{Index: 1}); err != nil {
		t.Fatalf("Use index 1: %v", err)
	}
	if _, err := client.Eval(ctx, EvalRequest{Expression: "document.cookie"}); err == nil {
		t.Fatalf("expected eval on example.com to be refused by eval_allow guard")
	}
	if _, _, err := client.Screenshot(ctx, ""); err == nil {
		t.Fatalf("expected screenshot of example.com to be refused by eval_allow guard")
	}
	if _, err := client.Reload(ctx, ReloadRequest{}); err == nil {
		t.Fatalf("expected reload of example.com to be refused by eval_allow guard")
	}
	if _, err := client.Console(ctx, ConsoleRequest{}); err == nil {
		t.Fatalf("expected console on example.com to be refused by eval_allow guard")
	}
	if err := client.Viewport(ctx, ViewportRequest{Width: 900, Height: 800}); err == nil {
		t.Fatalf("expected viewport on example.com to be refused by eval_allow guard")
	}
	if _, err := client.Use(ctx, UseRequest{Match: "localhost:5173"}); err != nil {
		t.Fatalf("Use match: %v", err)
	}

	// Open: non-dev URL refused, dev URL opens a new selected tab
	if _, err := client.Open(ctx, OpenRequest{URL: "https://mail.example.com/"}); err == nil {
		t.Fatalf("expected open of non-dev URL to be refused")
	}
	opened, err := client.Open(ctx, OpenRequest{URL: "http://localhost:5173/other"})
	if err != nil || !opened.NewTab || opened.Context != "ctx-3" {
		t.Fatalf("Open: %+v err=%v", opened, err)
	}
	if ev, err := client.Eval(ctx, EvalRequest{Expression: "1+1"}); err != nil || !ev.OK {
		t.Fatalf("Eval in opened tab: %+v err=%v", ev, err)
	}
	if opened.ErrorCount != 0 || opened.SettleMs != DefaultSettleMs {
		t.Fatalf("clean page should report no load errors: %+v", opened.LoadErrors)
	}
	broken, err := client.Open(ctx, OpenRequest{URL: "http://localhost:5173/broken", Here: true, SettleMs: 200})
	if err != nil || broken.ErrorCount != 1 || broken.Errors[0].Text != "TypeError: data.map is not a function" {
		t.Fatalf("open should return the load error: %+v err=%v", broken, err)
	}
	if _, err := client.Use(ctx, UseRequest{Match: "localhost:5173/sketch"}); err != nil {
		t.Fatalf("Use match sketch: %v", err)
	}

	if err := client.Viewport(ctx, ViewportRequest{Width: 900, Height: 800}); err != nil {
		t.Fatalf("Viewport: %v", err)
	}

	// Eval success + exception
	ev, err := client.Eval(ctx, EvalRequest{Expression: "1+1", AwaitPromise: true})
	if err != nil || !ev.OK || ev.Formatted != "2" {
		t.Fatalf("Eval 1+1: %+v err=%v", ev, err)
	}
	ex, err := client.Eval(ctx, EvalRequest{Expression: "throw new Error('boom')", AwaitPromise: true})
	if err != nil || ex.OK || ex.Exception == nil || ex.Exception.Text != "Error: boom" {
		t.Fatalf("Eval exception: %+v err=%v", ex, err)
	}

	// Console + Network error capture
	mock.emitEvent("log.entryAdded", map[string]any{
		"type":      "console",
		"level":     "info",
		"method":    "log",
		"text":      "sketch ready",
		"timestamp": time.Now().UnixMilli(),
		"source":    map[string]any{"context": "ctx-2"},
	})
	mock.emitEvent("network.responseCompleted", map[string]any{
		"context":  "ctx-2",
		"request":  map[string]any{"method": "GET", "url": "http://localhost:5173/assets/fonts/Inter.woff2"},
		"response": map[string]any{"status": 404, "statusText": "Not Found"},
	})
	mock.emitEvent("network.fetchError", map[string]any{
		"context":   "ctx-2",
		"errorText": "NS_ERROR_CONNECTION_REFUSED",
		"request":   map[string]any{"method": "GET", "url": "http://localhost:9999/model.bin"},
	})

	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		c, _ := client.Console(ctx, ConsoleRequest{})
		if c != nil && c.Count == 3 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	errOnly, err := client.Console(ctx, ConsoleRequest{ErrorsOnly: true})
	if err != nil || errOnly.Count != 2 {
		t.Fatalf("expected 2 error entries (404 + fetchError), got %+v err=%v", errOnly, err)
	}

	netOnly, err := client.Console(ctx, ConsoleRequest{NetworkOnly: true, Clear: true})
	if err != nil || netOnly.Count != 2 {
		t.Fatalf("expected 2 network entries, got %+v err=%v", netOnly, err)
	}

	afterClear, err := client.Console(ctx, ConsoleRequest{})
	if err != nil || afterClear.Count != 0 {
		t.Fatalf("expected 0 entries after clear, got %+v err=%v", afterClear, err)
	}

	// Reload
	rel, err := client.Reload(ctx, ReloadRequest{IgnoreCache: true})
	if err != nil || mock.reloadedID != "ctx-2" || rel.Context != "ctx-2" {
		t.Fatalf("Reload: %+v reloadedID=%q err=%v", rel, mock.reloadedID, err)
	}
	mock.mu.Lock()
	cacheCalls := strings.Join(mock.cacheCalls, ",")
	mock.mu.Unlock()
	// Session start already disabled cache globally ("bypass:0"); --ignore-cache
	// must NOT toggle per-tab cache back to "default" afterwards.
	if cacheCalls != "bypass:0" {
		t.Fatalf("unexpected network.setCacheBehavior calls under default bypass session: %s", cacheCalls)
	}

	// Screenshot
	png, ctxID, err := client.Screenshot(ctx, "")
	if err != nil || ctxID != "ctx-2" || len(png) < 8 || string(png[1:4]) != "PNG" {
		t.Fatalf("Screenshot: len=%d ctx=%q err=%v", len(png), ctxID, err)
	}

	// Shutdown ends session cleanly without calling browser.close
	if err := client.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown failed: %v", err)
	}
	if err := <-serveErr; err != nil {
		t.Fatalf("ServeUnix returned error: %v", err)
	}
	if !mock.ended || mock.closedBrw {
		t.Fatalf("expected session.end=true and browser.close=false, got ended=%v closed=%v", mock.ended, mock.closedBrw)
	}
}

func TestReloadIgnoreCacheWhenSessionCacheDefault(t *testing.T) {
	mock := newMockBiDiServer(t)
	proj := t.TempDir()
	sockPath := SocketPath(proj)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	srv, err := NewBridgeServer(ctx, BridgeConfig{
		ProjectRoot: proj,
		WSURL:       mock.wsURL(),
		SocketPath:  sockPath,
		Cache:       "default",
	})
	if err != nil {
		t.Fatalf("NewBridgeServer failed: %v", err)
	}
	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.ServeUnix(ctx, sockPath) }()

	client := NewBridgeClient(sockPath)
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if h, err := client.Health(ctx); err == nil && h.OK {
			break
		}
	}

	if _, err := client.Reload(ctx, ReloadRequest{IgnoreCache: true, SettleMs: -1}); err != nil {
		t.Fatalf("Reload failed: %v", err)
	}
	mock.mu.Lock()
	cacheCalls := strings.Join(mock.cacheCalls, ",")
	mock.mu.Unlock()
	if cacheCalls != "bypass:1,default:1" {
		t.Fatalf("expected temporary bypass+restore under Cache='default', got %q", cacheCalls)
	}

	_ = client.Shutdown(ctx)
	<-serveErr
}
