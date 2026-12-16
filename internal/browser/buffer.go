package browser

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const DefaultBufferCapacity = 500

type ConsoleEntry struct {
	ID        uint64    `json:"id"`
	Context   string    `json:"context"`
	Kind      string    `json:"kind"`             // console, javascript, network_http, network_error
	Level     string    `json:"level"`            // debug, info, warn, error
	Method    string    `json:"method,omitempty"` // console method or HTTP method
	Text      string    `json:"text"`
	URL       string    `json:"url,omitempty"`
	Status    int       `json:"status,omitempty"`
	Timestamp time.Time `json:"timestamp"`
}

type ConsoleQueryOptions struct {
	AfterID     uint64 // only entries added after this ID (see LastID)
	ErrorsOnly  bool
	NetworkOnly bool
	ConsoleOnly bool
	Limit       int
	Clear       bool
}

type EventBuffer struct {
	capacity int
	mu       sync.RWMutex
	byCtx    map[string][]ConsoleEntry
	seq      atomic.Uint64
}

func NewEventBuffer(capacity int) *EventBuffer {
	if capacity <= 0 {
		capacity = DefaultBufferCapacity
	}
	return &EventBuffer{
		capacity: capacity,
		byCtx:    make(map[string][]ConsoleEntry),
	}
}

func (b *EventBuffer) Add(entry ConsoleEntry) {
	entry.ID = b.seq.Add(1)
	if entry.Timestamp.IsZero() {
		entry.Timestamp = time.Now().UTC()
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	list := append(b.byCtx[entry.Context], entry)
	if len(list) > b.capacity {
		list = list[len(list)-b.capacity:]
	}
	b.byCtx[entry.Context] = list
}

// LastID is the ID of the most recent entry in any tab.
func (b *EventBuffer) LastID() uint64 {
	return b.seq.Load()
}

func (b *EventBuffer) Clear(contextID string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if contextID == "" {
		b.byCtx = make(map[string][]ConsoleEntry)
		return
	}
	delete(b.byCtx, contextID)
}

func (b *EventBuffer) Query(contextID string, opts ConsoleQueryOptions) []ConsoleEntry {
	b.mu.RLock()
	var src []ConsoleEntry
	if contextID != "" {
		src = append(src, b.byCtx[contextID]...)
	} else {
		for _, entries := range b.byCtx {
			src = append(src, entries...)
		}
	}
	b.mu.RUnlock()

	filtered := make([]ConsoleEntry, 0, len(src))
	for _, e := range src {
		if e.ID <= opts.AfterID {
			continue
		}
		if opts.ErrorsOnly && e.Level != "error" {
			continue
		}
		if opts.NetworkOnly && e.Kind != "network_http" && e.Kind != "network_error" {
			continue
		}
		if opts.ConsoleOnly && e.Kind != "console" && e.Kind != "javascript" {
			continue
		}
		filtered = append(filtered, e)
	}

	if opts.Limit > 0 && len(filtered) > opts.Limit {
		filtered = filtered[len(filtered)-opts.Limit:]
	}

	if opts.Clear {
		b.Clear(contextID)
	}
	return filtered
}

func (b *EventBuffer) HandleBiDiEvent(method string, params json.RawMessage) {
	switch method {
	case "log.entryAdded":
		b.handleLogEntry(params)
	case "network.responseCompleted":
		b.handleNetworkResponse(params)
	case "network.fetchError":
		b.handleNetworkFetchError(params)
	case "browsingContext.contextDestroyed":
		var p struct {
			Context string `json:"context"`
		}
		if err := json.Unmarshal(params, &p); err == nil && p.Context != "" {
			b.Clear(p.Context)
		}
	}
}

func (b *EventBuffer) handleLogEntry(params json.RawMessage) {
	var p struct {
		Type      string            `json:"type"`
		Level     string            `json:"level"`
		Method    string            `json:"method"`
		Text      string            `json:"text"`
		Timestamp int64             `json:"timestamp"`
		Args      []json.RawMessage `json:"args"`
		Source    struct {
			Context string `json:"context"`
		} `json:"source"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return
	}

	text := p.Text
	if text == "" && len(p.Args) > 0 {
		parts := make([]string, 0, len(p.Args))
		for _, arg := range p.Args {
			_, formatted, _ := DecodeRemoteValue(arg)
			parts = append(parts, formatted)
		}
		text = strings.Join(parts, " ")
	}

	kind := p.Type
	if kind == "" {
		kind = "console"
	}
	level := strings.ToLower(p.Level)
	if level == "" {
		level = "info"
	}

	ts := time.Now().UTC()
	if p.Timestamp > 0 {
		ts = time.UnixMilli(p.Timestamp).UTC()
	}

	b.Add(ConsoleEntry{
		Context:   p.Source.Context,
		Kind:      kind,
		Level:     level,
		Method:    p.Method,
		Text:      text,
		Timestamp: ts,
	})
}

func (b *EventBuffer) handleNetworkResponse(params json.RawMessage) {
	var p struct {
		Context   string `json:"context"`
		Timestamp int64  `json:"timestamp"`
		Request   struct {
			URL    string `json:"url"`
			Method string `json:"method"`
		} `json:"request"`
		Response struct {
			URL        string `json:"url"`
			Status     int    `json:"status"`
			StatusText string `json:"statusText"`
		} `json:"response"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return
	}
	if p.Response.Status < 400 {
		return
	}

	reqURL := p.Response.URL
	if reqURL == "" {
		reqURL = p.Request.URL
	}
	method := p.Request.Method
	if method == "" {
		method = "GET"
	}
	ts := time.Now().UTC()
	if p.Timestamp > 0 {
		ts = time.UnixMilli(p.Timestamp).UTC()
	}

	text := fmt.Sprintf("%d %s %s %s", p.Response.Status, strings.TrimSpace(p.Response.StatusText), method, reqURL)
	level := "error"
	if isFaviconMiss(reqURL, p.Response.Status) {
		// Browsers request /favicon.ico on their own. A missing one is almost
		// never the bug being chased, so keep it out of --errors.
		level = "warn"
	}
	b.Add(ConsoleEntry{
		Context:   p.Context,
		Kind:      "network_http",
		Level:     level,
		Method:    method,
		Status:    p.Response.Status,
		URL:       reqURL,
		Text:      strings.TrimSpace(text),
		Timestamp: ts,
	})
}

func (b *EventBuffer) handleNetworkFetchError(params json.RawMessage) {
	var p struct {
		Context   string `json:"context"`
		Timestamp int64  `json:"timestamp"`
		ErrorText string `json:"errorText"`
		Request   struct {
			URL    string `json:"url"`
			Method string `json:"method"`
		} `json:"request"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return
	}

	method := p.Request.Method
	if method == "" {
		method = "GET"
	}
	ts := time.Now().UTC()
	if p.Timestamp > 0 {
		ts = time.UnixMilli(p.Timestamp).UTC()
	}

	b.Add(ConsoleEntry{
		Context:   p.Context,
		Kind:      "network_error",
		Level:     "error",
		Method:    method,
		URL:       p.Request.URL,
		Text:      fmt.Sprintf("FETCH ERROR (%s): %s %s", p.ErrorText, method, p.Request.URL),
		Timestamp: ts,
	})
}

func isFaviconMiss(rawURL string, status int) bool {
	if status != 404 {
		return false
	}
	u, err := url.Parse(rawURL)
	return err == nil && u.Path == "/favicon.ico"
}
