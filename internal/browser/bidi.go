package browser

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
)

const maxWebSocketReadBytes = 64 * 1024 * 1024 // 64MB for Retina screenshots

type bidiRequest struct {
	ID     int64  `json:"id"`
	Method string `json:"method"`
	Params any    `json:"params"`
}

type bidiEnvelope struct {
	Type    string          `json:"type"`
	ID      int64           `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   string          `json:"error,omitempty"`
	Message string          `json:"message,omitempty"`
}

type bidiReply struct {
	result json.RawMessage
	err    error
}

type BrowsingContextInfo struct {
	Context     string `json:"context"`
	URL         string `json:"url"`
	UserContext string `json:"userContext,omitempty"`
}

type StackFrame struct {
	ColumnNumber int    `json:"columnNumber"`
	FunctionName string `json:"functionName,omitempty"`
	LineNumber   int    `json:"lineNumber"`
	URL          string `json:"url,omitempty"`
}

type ExceptionDetails struct {
	Text         string       `json:"text"`
	LineNumber   int          `json:"lineNumber"`
	ColumnNumber int          `json:"columnNumber"`
	StackTrace   []StackFrame `json:"stackTrace,omitempty"`
}

type EvalResult struct {
	OK        bool              `json:"ok"`
	Context   string            `json:"context,omitempty"`
	Type      string            `json:"type,omitempty"`
	Value     any               `json:"value,omitempty"`
	Formatted string            `json:"formatted,omitempty"`
	Exception *ExceptionDetails `json:"exception,omitempty"`
}

type ReloadResult struct {
	Context    string `json:"context"`
	Navigation string `json:"navigation,omitempty"`
	URL        string `json:"url,omitempty"`
	LoadErrors
}

// LoadErrors are the errors a page produced while loading (plus a short settle
// window for async work such as fetch callbacks), grouped like page console.
// They save agents a separate console call after every open or reload.
type LoadErrors struct {
	ErrorCount int            `json:"error_count"`
	Errors     []ConsoleGroup `json:"errors,omitempty"`
	SettleMs   int            `json:"settle_ms"`
	// State is browser state outside the code (storage, service workers).
	State *PageState `json:"state,omitempty"`
	// Findings are page probe results that point at a problem without an
	// error: a covered button, a canvas showing a single colour.
	Findings []string `json:"findings,omitempty"`
}

type BiDiClient struct {
	conn    *websocket.Conn
	writeMu sync.Mutex

	nextID    atomic.Int64
	pendingMu sync.Mutex
	pending   map[int64]chan bidiReply

	onEvent func(method string, params json.RawMessage)

	done     chan struct{}
	closeErr error
	closeMu  sync.Mutex
	closed   bool
}

func DialBiDi(ctx context.Context, wsURL string, onEvent func(method string, params json.RawMessage)) (*BiDiClient, error) {
	dialer := websocket.Dialer{}
	conn, _, err := dialer.DialContext(ctx, wsURL, nil)
	if err != nil {
		return nil, fmt.Errorf("dial WebDriver BiDi %s: %w", wsURL, err)
	}
	conn.SetReadLimit(maxWebSocketReadBytes)

	c := &BiDiClient{
		conn:    conn,
		pending: make(map[int64]chan bidiReply),
		onEvent: onEvent,
		done:    make(chan struct{}),
	}
	go c.readLoop()
	return c, nil
}

func (c *BiDiClient) Done() <-chan struct{} {
	return c.done
}

func (c *BiDiClient) Close() error {
	c.closeMu.Lock()
	if c.closed {
		c.closeMu.Unlock()
		return nil
	}
	c.closed = true
	c.closeMu.Unlock()
	return c.conn.Close()
}

func (c *BiDiClient) readLoop() {
	defer func() {
		c.failAllPending(errors.New("WebDriver BiDi connection closed"))
		close(c.done)
	}()

	for {
		_, data, err := c.conn.ReadMessage()
		if err != nil {
			c.closeMu.Lock()
			c.closeErr = err
			c.closeMu.Unlock()
			return
		}

		var env bidiEnvelope
		if err := json.Unmarshal(data, &env); err != nil {
			continue
		}

		if env.ID > 0 {
			c.pendingMu.Lock()
			ch, ok := c.pending[env.ID]
			if ok {
				delete(c.pending, env.ID)
			}
			c.pendingMu.Unlock()

			if ok {
				if env.Type == "error" || env.Error != "" {
					msg := env.Message
					if msg == "" {
						msg = env.Error
					}
					ch <- bidiReply{err: fmt.Errorf("bidi %s: %s", env.Error, msg)}
				} else {
					ch <- bidiReply{result: env.Result}
				}
			}
			continue
		}

		if env.Method != "" && c.onEvent != nil {
			c.onEvent(env.Method, env.Params)
		}
	}
}

func (c *BiDiClient) failAllPending(err error) {
	c.pendingMu.Lock()
	defer c.pendingMu.Unlock()
	for id, ch := range c.pending {
		ch <- bidiReply{err: err}
		delete(c.pending, id)
	}
}

func (c *BiDiClient) Call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	if params == nil {
		params = map[string]any{}
	}
	id := c.nextID.Add(1)
	ch := make(chan bidiReply, 1)

	c.pendingMu.Lock()
	select {
	case <-c.done:
		c.pendingMu.Unlock()
		return nil, errors.New("WebDriver BiDi connection is closed")
	default:
		c.pending[id] = ch
	}
	c.pendingMu.Unlock()

	c.writeMu.Lock()
	err := c.conn.WriteJSON(bidiRequest{
		ID:     id,
		Method: method,
		Params: params,
	})
	c.writeMu.Unlock()

	if err != nil {
		c.pendingMu.Lock()
		delete(c.pending, id)
		c.pendingMu.Unlock()
		return nil, fmt.Errorf("send %s: %w", method, err)
	}

	select {
	case rep := <-ch:
		return rep.result, rep.err
	case <-ctx.Done():
		c.pendingMu.Lock()
		delete(c.pending, id)
		c.pendingMu.Unlock()
		return nil, fmt.Errorf("%s: %w", method, ctx.Err())
	case <-c.done:
		return nil, fmt.Errorf("%s: WebDriver BiDi connection closed", method)
	}
}

func (c *BiDiClient) NewSession(ctx context.Context) (string, error) {
	raw, err := c.Call(ctx, "session.new", map[string]any{
		"capabilities": map[string]any{},
	})
	if err != nil {
		return "", err
	}
	var res struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return "", fmt.Errorf("parse session.new result: %w", err)
	}
	return res.SessionID, nil
}

// EndSession terminates only the BiDi automation session while leaving Firefox running.
func (c *BiDiClient) EndSession(ctx context.Context) error {
	_, err := c.Call(ctx, "session.end", map[string]any{})
	return err
}

func (c *BiDiClient) Subscribe(ctx context.Context, events []string) error {
	if len(events) == 0 {
		return nil
	}
	_, err := c.Call(ctx, "session.subscribe", map[string]any{
		"events": events,
	})
	if err == nil {
		return nil
	}
	// Fallback: subscribe one-by-one so an unsupported optional event never blocks attach.
	var firstErr error
	subscribed := 0
	for _, ev := range events {
		if _, evErr := c.Call(ctx, "session.subscribe", map[string]any{"events": []string{ev}}); evErr != nil {
			if firstErr == nil {
				firstErr = evErr
			}
		} else {
			subscribed++
		}
	}
	if subscribed == 0 && firstErr != nil {
		return firstErr
	}
	return nil
}

func (c *BiDiClient) GetTree(ctx context.Context) ([]BrowsingContextInfo, error) {
	raw, err := c.Call(ctx, "browsingContext.getTree", map[string]any{
		"maxDepth": 0,
	})
	if err != nil {
		return nil, err
	}
	var res struct {
		Contexts []BrowsingContextInfo `json:"contexts"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, fmt.Errorf("parse browsingContext.getTree: %w", err)
	}
	return res.Contexts, nil
}

func (c *BiDiClient) Evaluate(ctx context.Context, contextID, expression string, awaitPromise bool) (*EvalResult, error) {
	raw, err := c.Call(ctx, "script.evaluate", map[string]any{
		"expression":      expression,
		"target":          map[string]any{"context": contextID},
		"awaitPromise":    awaitPromise,
		"resultOwnership": "none",
	})
	if err != nil {
		return nil, err
	}

	var res struct {
		Type             string          `json:"type"`
		Result           json.RawMessage `json:"result"`
		ExceptionDetails *struct {
			Text         string `json:"text"`
			LineNumber   int    `json:"lineNumber"`
			ColumnNumber int    `json:"columnNumber"`
			StackTrace   *struct {
				CallFrames []StackFrame `json:"callFrames"`
			} `json:"stackTrace"`
		} `json:"exceptionDetails"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, fmt.Errorf("parse script.evaluate: %w", err)
	}

	if res.Type == "exception" {
		det := &ExceptionDetails{Text: "JavaScript exception"}
		if res.ExceptionDetails != nil {
			det.Text = res.ExceptionDetails.Text
			det.LineNumber = res.ExceptionDetails.LineNumber
			det.ColumnNumber = res.ExceptionDetails.ColumnNumber
			if res.ExceptionDetails.StackTrace != nil {
				det.StackTrace = res.ExceptionDetails.StackTrace.CallFrames
			}
		}
		return &EvalResult{
			OK:        false,
			Context:   contextID,
			Type:      "exception",
			Exception: det,
		}, nil
	}

	val, formatted, typ := DecodeRemoteValue(res.Result)
	return &EvalResult{
		OK:        true,
		Context:   contextID,
		Type:      typ,
		Value:     val,
		Formatted: formatted,
	}, nil
}

func (c *BiDiClient) Reload(ctx context.Context, contextID string, ignoreCache bool, wait string) (*ReloadResult, error) {
	if wait == "" {
		wait = "complete"
	}
	params := map[string]any{
		"context": contextID,
		"wait":    wait,
	}
	if ignoreCache {
		// Firefox rejects browsingContext.reload's ignoreCache ("not supported
		// yet"), so bypass the cache for this tab around a plain reload instead.
		if err := c.SetCacheBehavior(ctx, "bypass", []string{contextID}); err != nil {
			return nil, fmt.Errorf("bypass cache for reload: %w", err)
		}
		defer func() {
			rctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			_ = c.SetCacheBehavior(rctx, "default", []string{contextID})
		}()
	}
	raw, err := c.Call(ctx, "browsingContext.reload", params)
	if err != nil {
		return nil, err
	}
	var res struct {
		Navigation string `json:"navigation"`
		URL        string `json:"url"`
	}
	_ = json.Unmarshal(raw, &res)
	return &ReloadResult{
		Context:    contextID,
		Navigation: res.Navigation,
		URL:        res.URL,
	}, nil
}

// SetCacheBehavior switches the network cache between "default" and "bypass",
// for all tabs (contexts == nil) or for the given top-level tabs.
func (c *BiDiClient) SetCacheBehavior(ctx context.Context, behavior string, contexts []string) error {
	params := map[string]any{"cacheBehavior": behavior}
	if len(contexts) > 0 {
		params["contexts"] = contexts
	}
	_, err := c.Call(ctx, "network.setCacheBehavior", params)
	return err
}

// CreateTab opens a new foreground tab (about:blank) and returns its context ID.
func (c *BiDiClient) CreateTab(ctx context.Context) (string, error) {
	raw, err := c.Call(ctx, "browsingContext.create", map[string]any{"type": "tab"})
	if err != nil {
		return "", err
	}
	var res struct {
		Context string `json:"context"`
	}
	if err := json.Unmarshal(raw, &res); err != nil || res.Context == "" {
		return "", fmt.Errorf("parse browsingContext.create: %v", err)
	}
	return res.Context, nil
}

// Navigate loads url in the given top-level context.
func (c *BiDiClient) Navigate(ctx context.Context, contextID, url, wait string) (*ReloadResult, error) {
	if wait == "" {
		wait = "complete"
	}
	raw, err := c.Call(ctx, "browsingContext.navigate", map[string]any{
		"context": contextID,
		"url":     url,
		"wait":    wait,
	})
	if err != nil {
		return nil, err
	}
	var res struct {
		Navigation string `json:"navigation"`
		URL        string `json:"url"`
	}
	_ = json.Unmarshal(raw, &res)
	if res.URL == "" {
		res.URL = url
	}
	return &ReloadResult{Context: contextID, Navigation: res.Navigation, URL: res.URL}, nil
}

func (c *BiDiClient) CaptureScreenshot(ctx context.Context, contextID string) ([]byte, error) {
	raw, err := c.Call(ctx, "browsingContext.captureScreenshot", map[string]any{
		"context": contextID,
	})
	if err != nil {
		return nil, err
	}
	var res struct {
		Data string `json:"data"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, fmt.Errorf("parse captureScreenshot: %w", err)
	}
	pngBytes, err := base64.StdEncoding.DecodeString(res.Data)
	if err != nil {
		return nil, fmt.Errorf("decode screenshot base64: %w", err)
	}
	return pngBytes, nil
}

// SetViewport sets the tab's viewport size in CSS pixels; width/height 0
// resets it to the window size.
func (c *BiDiClient) SetViewport(ctx context.Context, contextID string, width, height int) error {
	var vp any
	if width > 0 && height > 0 {
		vp = map[string]any{"width": width, "height": height}
	}
	_, err := c.Call(ctx, "browsingContext.setViewport", map[string]any{"context": contextID, "viewport": vp})
	return err
}

func (c *BiDiClient) Activate(ctx context.Context, contextID string) error {
	_, err := c.Call(ctx, "browsingContext.activate", map[string]any{
		"context": contextID,
	})
	return err
}

// DecodeRemoteValue converts a W3C WebDriver BiDi remoteValue into a Go value,
// a human-readable string, and its BiDi type name.
func DecodeRemoteValue(raw json.RawMessage) (any, string, string) {
	if len(raw) == 0 {
		return nil, "undefined", "undefined"
	}
	var rv struct {
		Type  string          `json:"type"`
		Value json.RawMessage `json:"value"`
	}
	if err := json.Unmarshal(raw, &rv); err != nil {
		return string(raw), string(raw), "unknown"
	}

	switch rv.Type {
	case "undefined":
		return nil, "undefined", "undefined"
	case "null":
		return nil, "null", "null"
	case "string":
		var s string
		if err := json.Unmarshal(rv.Value, &s); err == nil {
			return s, s, "string"
		}
	case "boolean":
		var b bool
		if err := json.Unmarshal(rv.Value, &b); err == nil {
			return b, strconv.FormatBool(b), "boolean"
		}
	case "number":
		var n float64
		if err := json.Unmarshal(rv.Value, &n); err == nil {
			if n == float64(int64(n)) {
				return int64(n), strconv.FormatInt(int64(n), 10), "number"
			}
			return n, strconv.FormatFloat(n, 'f', -1, 64), "number"
		}
		var special string
		if err := json.Unmarshal(rv.Value, &special); err == nil {
			return special, special, "number"
		}
	case "bigint":
		var s string
		if err := json.Unmarshal(rv.Value, &s); err == nil {
			return s, s + "n", "bigint"
		}
	case "array", "set":
		var elems []json.RawMessage
		if err := json.Unmarshal(rv.Value, &elems); err == nil {
			out := make([]any, 0, len(elems))
			for _, elem := range elems {
				v, _, _ := DecodeRemoteValue(elem)
				out = append(out, v)
			}
			b, _ := json.Marshal(out)
			return out, string(b), rv.Type
		}
	case "object", "map":
		var pairs [][]json.RawMessage
		if err := json.Unmarshal(rv.Value, &pairs); err == nil {
			m := make(map[string]any, len(pairs))
			for _, pair := range pairs {
				if len(pair) != 2 {
					continue
				}
				var keyStr string
				if err := json.Unmarshal(pair[0], &keyStr); err != nil {
					_, keyStr, _ = DecodeRemoteValue(pair[0])
				}
				val, _, _ := DecodeRemoteValue(pair[1])
				m[keyStr] = val
			}
			b, _ := json.Marshal(m)
			return m, string(b), rv.Type
		}
	case "date":
		var s string
		if err := json.Unmarshal(rv.Value, &s); err == nil {
			return s, s, "date"
		}
	case "regexp":
		var re struct {
			Pattern string `json:"pattern"`
			Flags   string `json:"flags"`
		}
		if err := json.Unmarshal(rv.Value, &re); err == nil {
			s := fmt.Sprintf("/%s/%s", re.Pattern, re.Flags)
			return s, s, "regexp"
		}
	case "function":
		return "[Function]", "[Function]", "function"
	case "error":
		return "[Error]", "[Error]", "error"
	case "node":
		var node struct {
			LocalName string `json:"localName"`
		}
		if err := json.Unmarshal(rv.Value, &node); err == nil && node.LocalName != "" {
			s := fmt.Sprintf("<%s>", strings.ToLower(node.LocalName))
			return s, s, "node"
		}
		return "[Node]", "[Node]", "node"
	}

	if len(rv.Value) > 0 {
		return string(rv.Value), string(rv.Value), rv.Type
	}
	return fmt.Sprintf("[%s]", rv.Type), fmt.Sprintf("[%s]", rv.Type), rv.Type
}
