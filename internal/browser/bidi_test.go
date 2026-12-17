package browser

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

type mockBiDiServer struct {
	srv         *httptest.Server
	mu          sync.Mutex
	conn        *websocket.Conn
	ended       bool
	closedBrw   bool
	activatedID string
	reloadedID  string
	tabs        []map[string]any
	cacheCalls  []string
}

func newMockBiDiServer(t *testing.T) *mockBiDiServer {
	t.Helper()
	m := &mockBiDiServer{tabs: []map[string]any{
		{"context": "ctx-1", "url": "https://example.com"},
		{"context": "ctx-2", "url": "http://localhost:5173/sketch"},
	}}
	upgrader := websocket.Upgrader{CheckOrigin: func(r *http.Request) bool { return true }}

	m.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		m.mu.Lock()
		m.conn = conn
		m.mu.Unlock()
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
				resp = map[string]any{
					"type":   "success",
					"id":     req.ID,
					"result": map[string]any{"sessionId": "sess-123"},
				}
			case "session.end":
				m.mu.Lock()
				m.ended = true
				m.mu.Unlock()
				resp = map[string]any{"type": "success", "id": req.ID, "result": map[string]any{}}
			case "browser.close":
				m.mu.Lock()
				m.closedBrw = true
				m.mu.Unlock()
				resp = map[string]any{"type": "success", "id": req.ID, "result": map[string]any{}}
			case "session.subscribe":
				resp = map[string]any{"type": "success", "id": req.ID, "result": map[string]any{}}
			case "browsingContext.getTree":
				m.mu.Lock()
				tabs := append([]map[string]any(nil), m.tabs...)
				m.mu.Unlock()
				resp = map[string]any{
					"type":   "success",
					"id":     req.ID,
					"result": map[string]any{"contexts": tabs},
				}
			case "browsingContext.create":
				m.mu.Lock()
				id := fmt.Sprintf("ctx-%d", len(m.tabs)+1)
				m.tabs = append(m.tabs, map[string]any{"context": id, "url": "about:blank"})
				m.mu.Unlock()
				resp = map[string]any{"type": "success", "id": req.ID, "result": map[string]any{"context": id}}
			case "browsingContext.navigate":
				var p struct{ Context, URL string }
				_ = json.Unmarshal(req.Params, &p)
				m.mu.Lock()
				for _, t := range m.tabs {
					if t["context"] == p.Context {
						t["url"] = p.URL
					}
				}
				m.mu.Unlock()
				resp = map[string]any{"type": "success", "id": req.ID, "result": map[string]any{"navigation": "nav-2", "url": p.URL}}
				if strings.Contains(p.URL, "broken") {
					// the page throws while loading: event arrives right after the navigation result
					ctxID := p.Context
					go func() {
						time.Sleep(20 * time.Millisecond)
						m.emitEvent("log.entryAdded", map[string]any{
							"type": "javascript", "level": "error", "text": "TypeError: data.map is not a function",
							"timestamp": time.Now().UnixMilli(), "source": map[string]any{"context": ctxID},
						})
					}()
				}
			case "browsingContext.activate":
				var p struct{ Context string }
				_ = json.Unmarshal(req.Params, &p)
				m.mu.Lock()
				m.activatedID = p.Context
				m.mu.Unlock()
				resp = map[string]any{"type": "success", "id": req.ID, "result": map[string]any{}}
			case "browsingContext.reload":
				var p struct {
					Context     string
					IgnoreCache *bool `json:"ignoreCache"`
				}
				_ = json.Unmarshal(req.Params, &p)
				if p.IgnoreCache != nil {
					// what Firefox 162 answers
					resp = map[string]any{"type": "error", "id": req.ID, "error": "unsupported operation",
						"message": `Argument "ignoreCache" is not supported yet.`}
					break
				}
				m.mu.Lock()
				m.reloadedID = p.Context
				m.mu.Unlock()
				resp = map[string]any{
					"type":   "success",
					"id":     req.ID,
					"result": map[string]any{"navigation": "nav-1", "url": "http://localhost:5173/sketch"},
				}
			case "browsingContext.setViewport":
				resp = map[string]any{"type": "success", "id": req.ID, "result": map[string]any{}}
			case "network.setCacheBehavior":
				var p struct {
					CacheBehavior string   `json:"cacheBehavior"`
					Contexts      []string `json:"contexts"`
				}
				_ = json.Unmarshal(req.Params, &p)
				m.mu.Lock()
				m.cacheCalls = append(m.cacheCalls, fmt.Sprintf("%s:%d", p.CacheBehavior, len(p.Contexts)))
				m.mu.Unlock()
				resp = map[string]any{"type": "success", "id": req.ID, "result": map[string]any{}}
			case "browsingContext.captureScreenshot":
				// Minimal valid PNG header bytes
				pngBytes := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 0}
				resp = map[string]any{
					"type":   "success",
					"id":     req.ID,
					"result": map[string]any{"data": base64.StdEncoding.EncodeToString(pngBytes)},
				}
			case "script.evaluate":
				var p struct {
					Expression string `json:"expression"`
					Target     struct {
						Context string `json:"context"`
					} `json:"target"`
				}
				_ = json.Unmarshal(req.Params, &p)
				resp = handleMockEval(req.ID, p.Target.Context, p.Expression)
			default:
				resp = map[string]any{"type": "error", "id": req.ID, "error": "unknown command", "message": req.Method}
			}

			m.mu.Lock()
			_ = conn.WriteJSON(resp)
			m.mu.Unlock()
		}
	}))
	t.Cleanup(m.srv.Close)
	return m
}

func (m *mockBiDiServer) wsURL() string {
	return "ws" + strings.TrimPrefix(m.srv.URL, "http") + "/session"
}

func (m *mockBiDiServer) emitEvent(method string, params any) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.conn != nil {
		_ = m.conn.WriteJSON(map[string]any{
			"type":   "event",
			"method": method,
			"params": params,
		})
	}
}

func handleMockEval(id int64, ctxID, expr string) any {
	switch {
	case strings.Contains(expr, "document.title") && strings.Contains(expr, "visibilityState"):
		title := "Example"
		focused := false
		visible := false
		if ctxID == "ctx-2" {
			title = "Hydra Sketch"
			focused = true
			visible = true
		}
		return map[string]any{
			"type": "success",
			"id":   id,
			"result": map[string]any{
				"type": "success",
				"result": map[string]any{
					"type": "object",
					"value": []any{
						[]any{"title", map[string]any{"type": "string", "value": title}},
						[]any{"visible", map[string]any{"type": "boolean", "value": visible}},
						[]any{"focused", map[string]any{"type": "boolean", "value": focused}},
					},
				},
			},
		}
	case expr == "document.title":
		title := "Example"
		if ctxID == "ctx-2" {
			title = "Hydra Sketch"
		}
		return map[string]any{
			"type": "success",
			"id":   id,
			"result": map[string]any{
				"type":   "success",
				"result": map[string]any{"type": "string", "value": title},
			},
		}
	case expr == "1+1":
		return map[string]any{
			"type": "success",
			"id":   id,
			"result": map[string]any{
				"type":   "success",
				"result": map[string]any{"type": "number", "value": 2},
			},
		}
	case expr == "throw new Error('boom')":
		return map[string]any{
			"type": "success",
			"id":   id,
			"result": map[string]any{
				"type": "exception",
				"exceptionDetails": map[string]any{
					"text":         "Error: boom",
					"lineNumber":   1,
					"columnNumber": 6,
				},
			},
		}
	default:
		return map[string]any{
			"type": "success",
			"id":   id,
			"result": map[string]any{
				"type":   "success",
				"result": map[string]any{"type": "string", "value": "ok:" + expr},
			},
		}
	}
}

func TestBiDiClientCommandsAndEvents(t *testing.T) {
	mock := newMockBiDiServer(t)
	buf := NewEventBuffer(50)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	client, err := DialBiDi(ctx, mock.wsURL(), buf.HandleBiDiEvent)
	if err != nil {
		t.Fatalf("DialBiDi failed: %v", err)
	}
	defer client.Close()

	sid, err := client.NewSession(ctx)
	if err != nil || sid != "sess-123" {
		t.Fatalf("NewSession: sid=%q err=%v", sid, err)
	}
	if err := client.Subscribe(ctx, []string{"log.entryAdded", "network.responseCompleted"}); err != nil {
		t.Fatalf("Subscribe failed: %v", err)
	}

	tabs, err := client.GetTree(ctx)
	if err != nil || len(tabs) != 2 {
		t.Fatalf("GetTree: len=%d err=%v", len(tabs), err)
	}

	ev, err := client.Evaluate(ctx, "ctx-2", "1+1", true)
	if err != nil || !ev.OK || ev.Formatted != "2" {
		t.Fatalf("Evaluate 1+1: %+v err=%v", ev, err)
	}

	ex, err := client.Evaluate(ctx, "ctx-2", "throw new Error('boom')", true)
	if err != nil || ex.OK || ex.Exception == nil || ex.Exception.Text != "Error: boom" {
		t.Fatalf("Evaluate exception: %+v err=%v", ex, err)
	}

	png, err := client.CaptureScreenshot(ctx, "ctx-2")
	if err != nil || len(png) < 8 || string(png[1:4]) != "PNG" {
		t.Fatalf("CaptureScreenshot failed: len=%d err=%v", len(png), err)
	}

	mock.emitEvent("log.entryAdded", map[string]any{
		"type":      "console",
		"level":     "error",
		"method":    "error",
		"text":      "shader failed",
		"timestamp": time.Now().UnixMilli(),
		"source":    map[string]any{"context": "ctx-2"},
	})
	mock.emitEvent("network.responseCompleted", map[string]any{
		"context":  "ctx-2",
		"request":  map[string]any{"method": "GET", "url": "http://localhost:5173/assets/fonts/Inter.woff2"},
		"response": map[string]any{"status": 404, "statusText": "Not Found"},
	})
	mock.emitEvent("network.responseCompleted", map[string]any{
		"context":  "ctx-2",
		"request":  map[string]any{"method": "GET", "url": "http://localhost:5173/ok.js"},
		"response": map[string]any{"status": 200, "statusText": "OK"},
	})

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if len(buf.Query("ctx-2", ConsoleQueryOptions{})) == 2 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	entries := buf.Query("ctx-2", ConsoleQueryOptions{})
	if len(entries) != 2 {
		t.Fatalf("expected 2 buffered entries (console error + 404, ignoring 200), got %+v", entries)
	}

	if err := client.EndSession(ctx); err != nil {
		t.Fatalf("EndSession failed: %v", err)
	}
	if !mock.ended || mock.closedBrw {
		t.Fatalf("expected session.end=true and browser.close=false, got ended=%v closed=%v", mock.ended, mock.closedBrw)
	}
}
