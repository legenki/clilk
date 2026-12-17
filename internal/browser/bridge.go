package browser

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/legenki/clilk/internal/state"
)

var defaultBiDiEvents = []string{
	"log.entryAdded",
	"network.responseCompleted",
	"network.fetchError",
	"browsingContext.contextDestroyed",
	"browsingContext.navigationStarted",
}

type BridgeConfig struct {
	ProjectRoot string
	WSURL       string
	SocketPath  string
	// EvalAllow restricts eval and screenshots to matching page origins.
	// Empty means DefaultEvalAllow (local dev origins only).
	EvalAllow []string
	// Cache is "bypass" (default, like DevTools' "Disable cache") or "default".
	Cache string
}

type TabInfo struct {
	Index    int    `json:"index,omitempty"` // 1-based; omitted when unknown
	Context  string `json:"context"`
	URL      string `json:"url"`
	Title    string `json:"title,omitempty"`
	Active   bool   `json:"active"`
	Selected bool   `json:"selected"`
}

type HealthResponse struct {
	OK              bool   `json:"ok"`
	PID             int    `json:"pid"`
	WSURL           string `json:"ws_url"`
	SessionID       string `json:"session_id"`
	SelectedContext string `json:"selected_context,omitempty"`
	SelectedURL     string `json:"selected_url,omitempty"`
}

type TabsResponse struct {
	Tabs            []TabInfo `json:"tabs"`
	SelectedContext string    `json:"selected_context,omitempty"`
}

type UseRequest struct {
	Index  int    `json:"index,omitempty"`
	Active bool   `json:"active,omitempty"`
	Match  string `json:"match,omitempty"`
	Focus  bool   `json:"focus,omitempty"`
}

type EvalRequest struct {
	Expression   string `json:"expression"`
	AwaitPromise bool   `json:"await_promise"`
	Context      string `json:"context,omitempty"`
}

type ConsoleRequest struct {
	ErrorsOnly  bool   `json:"errors_only,omitempty"`
	NetworkOnly bool   `json:"network_only,omitempty"`
	ConsoleOnly bool   `json:"console_only,omitempty"`
	Limit       int    `json:"limit,omitempty"`
	Clear       bool   `json:"clear,omitempty"`
	Context     string `json:"context,omitempty"`
	// Raw returns every buffered entry instead of grouping duplicates.
	Raw bool `json:"raw,omitempty"`
}

type ConsoleResponse struct {
	Context    string         `json:"context"`
	Count      int            `json:"count"` // raw entries matched
	Grouped    bool           `json:"grouped"`
	GroupCount int            `json:"group_count,omitempty"`
	Groups     []ConsoleGroup `json:"groups,omitempty"`
	Entries    []ConsoleEntry `json:"entries,omitempty"`
}

type OpenRequest struct {
	URL      string `json:"url"`
	Here     bool   `json:"here,omitempty"` // navigate the selected tab instead of opening a new one
	Wait     string `json:"wait,omitempty"`
	SettleMs int    `json:"settle_ms,omitempty"` // extra wait for async errors after load (default 500, -1 none)
}

type OpenResponse struct {
	Context string `json:"context"`
	URL     string `json:"url"`
	NewTab  bool   `json:"new_tab"`
	LoadErrors
}

type ReloadRequest struct {
	IgnoreCache  bool   `json:"ignore_cache,omitempty"`
	Wait         string `json:"wait,omitempty"`
	ClearConsole bool   `json:"clear_console,omitempty"`
	Context      string `json:"context,omitempty"`
	SettleMs     int    `json:"settle_ms,omitempty"` // extra wait for async errors after load (default 500, -1 none)
}

type ScreenshotRequest struct {
	Context string `json:"context,omitempty"`
}

type ScreenshotResponse struct {
	Context    string `json:"context"`
	MimeType   string `json:"mime_type"`
	DataBase64 string `json:"data_base64"`
}

type TitleResponse struct {
	Context string `json:"context"`
	Title   string `json:"title"`
	URL     string `json:"url"`
}

type BridgeServer struct {
	cfg       BridgeConfig
	bidi      *BiDiClient
	buf       *EventBuffer
	sessionID string

	mu              sync.RWMutex
	selectedContext string
	selectedURL     string

	shutdownOnce sync.Once
	shutdownCh   chan struct{}
}

// SocketPath returns a deterministic short Unix socket path under /tmp
// to stay safely under macOS's 104-byte sun_path limit.
func SocketPath(projectRoot string) string {
	abs, err := filepath.Abs(projectRoot)
	if err != nil {
		abs = projectRoot
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		abs = resolved
	}
	sum := sha256.Sum256([]byte(abs))
	return filepath.Join("/tmp", fmt.Sprintf("clilk-%s.sock", hex.EncodeToString(sum[:6])))
}

func NewBridgeServer(ctx context.Context, cfg BridgeConfig) (*BridgeServer, error) {
	buf := NewEventBuffer(DefaultBufferCapacity)
	bidi, err := DialBiDi(ctx, cfg.WSURL, buf.HandleBiDiEvent)
	if err != nil {
		return nil, err
	}

	sessionID, err := bidi.NewSession(ctx)
	if err != nil {
		_ = bidi.Close()
		return nil, fmt.Errorf("start WebDriver BiDi session: %w", err)
	}

	if err := bidi.Subscribe(ctx, defaultBiDiEvents); err != nil {
		_ = bidi.EndSession(ctx)
		_ = bidi.Close()
		return nil, fmt.Errorf("subscribe to BiDi events: %w", err)
	}

	if cfg.Cache != "default" {
		// Like DevTools' "Disable cache": in a dev loop files change under the
		// same URLs, and a stale cached page sends agents chasing ghosts.
		// Scoped to this BiDi session; ends with it. Best effort (Firefox 129+).
		cctx, ccancel := context.WithTimeout(ctx, 3*time.Second)
		err := bidi.SetCacheBehavior(cctx, "bypass", nil)
		ccancel()
		if err != nil {
			fmt.Fprintf(os.Stderr, "clilk bridge: could not disable cache: %v\n", err)
		}
	}

	srv := &BridgeServer{
		cfg:        cfg,
		bidi:       bidi,
		buf:        buf,
		sessionID:  sessionID,
		shutdownCh: make(chan struct{}),
	}

	// Best-effort initial tab selection
	if tabs, err := srv.listTabs(ctx); err == nil && len(tabs) > 0 {
		chosen := pickInitialTab(tabs)
		srv.setSelected(chosen.Context, chosen.URL)
	}

	return srv, nil
}

func (s *BridgeServer) ServeUnix(ctx context.Context, sockPath string) error {
	if sockPath == "" {
		sockPath = s.cfg.SocketPath
	}
	_ = os.Remove(sockPath)

	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		return fmt.Errorf("listen unix %s: %w", sockPath, err)
	}
	_ = os.Chmod(sockPath, 0o600)
	defer func() {
		_ = ln.Close()
		_ = os.Remove(sockPath)
	}()

	httpSrv := &http.Server{Handler: s.routes()}
	errCh := make(chan error, 1)
	go func() {
		if err := httpSrv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
			return
		}
		errCh <- nil
	}()

	var firefoxDisconnected bool
	select {
	case <-ctx.Done():
	case <-s.shutdownCh:
	case <-s.bidi.Done():
		firefoxDisconnected = true
	case err := <-errCh:
		_ = s.bidi.Close()
		return err
	}

	shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(shutCtx)

	if !firefoxDisconnected {
		endCtx, endCancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
		_ = s.bidi.EndSession(endCtx)
		endCancel()
	}
	_ = s.bidi.Close()

	if firefoxDisconnected && s.cfg.ProjectRoot != "" {
		cleanupStateIfMatches(s.cfg.ProjectRoot, sockPath)
	}

	return <-errCh
}

func RunBridge(ctx context.Context, cfg BridgeConfig) error {
	sigCtx, stop := signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	initCtx, cancel := context.WithTimeout(sigCtx, 10*time.Second)
	srv, err := NewBridgeServer(initCtx, cfg)
	cancel()
	if err != nil {
		return err
	}
	return srv.ServeUnix(sigCtx, cfg.SocketPath)
}

func (s *BridgeServer) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/health", s.handleHealth)
	mux.HandleFunc("/tabs", s.handleTabs)
	mux.HandleFunc("/use", s.handleUse)
	mux.HandleFunc("/eval", s.handleEval)
	mux.HandleFunc("/console", s.handleConsole)
	mux.HandleFunc("/reload", s.handleReload)
	mux.HandleFunc("/open", s.handleOpen)
	mux.HandleFunc("/probe", s.handleProbe)
	mux.HandleFunc("/state", s.handleState)
	mux.HandleFunc("/viewport", s.handleViewport)
	mux.HandleFunc("/screenshot", s.handleScreenshot)
	mux.HandleFunc("/title", s.handleTitle)
	mux.HandleFunc("/shutdown", s.handleShutdown)
	return mux
}

func (s *BridgeServer) handleHealth(w http.ResponseWriter, r *http.Request) {
	ctxID, url := s.getSelected()
	writeBridgeJSON(w, http.StatusOK, HealthResponse{
		OK:              true,
		PID:             os.Getpid(),
		WSURL:           s.cfg.WSURL,
		SessionID:       s.sessionID,
		SelectedContext: ctxID,
		SelectedURL:     url,
	})
}

func (s *BridgeServer) handleTabs(w http.ResponseWriter, r *http.Request) {
	tabs, err := s.listTabs(r.Context())
	if err != nil {
		writeBridgeError(w, http.StatusBadGateway, err)
		return
	}
	ctxID, _ := s.getSelected()
	writeBridgeJSON(w, http.StatusOK, TabsResponse{
		Tabs:            tabs,
		SelectedContext: ctxID,
	})
}

func (s *BridgeServer) handleUse(w http.ResponseWriter, r *http.Request) {
	var req UseRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeBridgeError(w, http.StatusBadRequest, fmt.Errorf("invalid request: %w", err))
		return
	}

	tabs, err := s.listTabs(r.Context())
	if err != nil {
		writeBridgeError(w, http.StatusBadGateway, err)
		return
	}
	if len(tabs) == 0 {
		writeBridgeError(w, http.StatusNotFound, errors.New("no open browser tabs found"))
		return
	}

	var chosen *TabInfo
	switch {
	case req.Index > 0:
		if req.Index > len(tabs) {
			writeBridgeError(w, http.StatusBadRequest, fmt.Errorf("tab index %d out of range (1..%d)", req.Index, len(tabs)))
			return
		}
		t := tabs[req.Index-1]
		chosen = &t
	case req.Active:
		t := pickInitialTab(tabs)
		chosen = &t
	case req.Match != "":
		needle := strings.ToLower(req.Match)
		for i := range tabs {
			if strings.Contains(strings.ToLower(tabs[i].URL), needle) {
				t := tabs[i]
				chosen = &t
				break
			}
		}
		if chosen == nil {
			for i := range tabs {
				if strings.Contains(strings.ToLower(tabs[i].Title), needle) {
					t := tabs[i]
					chosen = &t
					break
				}
			}
		}
		if chosen == nil {
			writeBridgeError(w, http.StatusNotFound, fmt.Errorf("no tab matched %q", req.Match))
			return
		}
	default:
		writeBridgeError(w, http.StatusBadRequest, errors.New("specify tab index, --active, or --match"))
		return
	}

	if req.Focus {
		_ = s.bidi.Activate(r.Context(), chosen.Context)
	}
	s.setSelected(chosen.Context, chosen.URL)
	chosen.Selected = true
	writeBridgeJSON(w, http.StatusOK, chosen)
}

func (s *BridgeServer) handleEval(w http.ResponseWriter, r *http.Request) {
	var req EvalRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeBridgeError(w, http.StatusBadRequest, fmt.Errorf("invalid request: %w", err))
		return
	}
	ctxID, err := s.resolveContext(r.Context(), req.Context)
	if err != nil {
		writeBridgeError(w, http.StatusNotFound, err)
		return
	}
	if err := s.guard(r.Context(), ctxID); err != nil {
		writeBridgeError(w, http.StatusForbidden, err)
		return
	}
	res, err := s.bidi.Evaluate(r.Context(), ctxID, req.Expression, req.AwaitPromise)
	if err != nil {
		writeBridgeError(w, http.StatusBadGateway, explainBiDiError(err))
		return
	}
	writeBridgeJSON(w, http.StatusOK, res)
}

func (s *BridgeServer) handleConsole(w http.ResponseWriter, r *http.Request) {
	var req ConsoleRequest
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&req)
	}
	ctxID, err := s.resolveContext(r.Context(), req.Context)
	if err != nil {
		writeBridgeError(w, http.StatusNotFound, err)
		return
	}
	if err := s.guard(r.Context(), ctxID); err != nil {
		writeBridgeError(w, http.StatusForbidden, err)
		return
	}
	entries := s.buf.Query(ctxID, ConsoleQueryOptions{
		ErrorsOnly:  req.ErrorsOnly,
		NetworkOnly: req.NetworkOnly,
		ConsoleOnly: req.ConsoleOnly,
		Limit:       req.Limit,
		Clear:       req.Clear,
	})
	resp := ConsoleResponse{Context: ctxID, Count: len(entries)}
	if req.Raw {
		resp.Entries = entries
	} else {
		resp.Grouped = true
		resp.Groups = GroupEntries(entries)
		resp.GroupCount = len(resp.Groups)
	}
	writeBridgeJSON(w, http.StatusOK, resp)
}

func (s *BridgeServer) handleReload(w http.ResponseWriter, r *http.Request) {
	var req ReloadRequest
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&req)
	}
	ctxID, err := s.resolveContext(r.Context(), req.Context)
	if err != nil {
		writeBridgeError(w, http.StatusNotFound, err)
		return
	}
	if err := s.guard(r.Context(), ctxID); err != nil {
		writeBridgeError(w, http.StatusForbidden, err)
		return
	}
	if req.ClearConsole {
		s.buf.Clear(ctxID)
	}
	mark := s.buf.LastID()
	// When the session already bypasses cache globally (default), don't toggle
	// per-tab cache behavior — Reload's defer would otherwise restore "default"
	// and silently re-enable caching for this tab.
	ignoreCache := req.IgnoreCache && s.cfg.Cache == "default"
	res, err := s.bidi.Reload(r.Context(), ctxID, ignoreCache, req.Wait)
	if err != nil {
		writeBridgeError(w, http.StatusBadGateway, explainBiDiError(err))
		return
	}
	if res.URL != "" {
		s.setSelected(ctxID, res.URL)
	}
	res.LoadErrors = s.loadErrors(r.Context(), ctxID, mark, req.SettleMs)
	writeBridgeJSON(w, http.StatusOK, res)
}

// handleOpen opens a dev URL in a new tab (or the selected one) and selects it.
// Only URLs inside eval_allow can be opened: CLILK drives a dev loop, it is
// not a general-purpose browser for agents.
func (s *BridgeServer) handleOpen(w http.ResponseWriter, r *http.Request) {
	var req OpenRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.URL == "" {
		writeBridgeError(w, http.StatusBadRequest, errors.New("invalid request: url is required"))
		return
	}
	if !URLAllowedInRoot(req.URL, s.cfg.ProjectRoot, s.cfg.EvalAllow) {
		writeBridgeError(w, http.StatusForbidden, &ErrNotAllowed{URL: req.URL, Patterns: s.cfg.EvalAllow})
		return
	}
	var ctxID string
	var err error
	if req.Here {
		ctxID, err = s.resolveContext(r.Context(), "")
	} else {
		ctxID, err = s.bidi.CreateTab(r.Context())
	}
	if err != nil {
		writeBridgeError(w, http.StatusBadGateway, explainBiDiError(err))
		return
	}
	s.buf.Clear(ctxID)
	mark := s.buf.LastID()
	res, err := s.bidi.Navigate(r.Context(), ctxID, req.URL, req.Wait)
	if err != nil {
		writeBridgeError(w, http.StatusBadGateway, explainBiDiError(err))
		return
	}
	s.setSelected(ctxID, res.URL)
	writeBridgeJSON(w, http.StatusOK, OpenResponse{
		Context: ctxID, URL: res.URL, NewTab: !req.Here,
		LoadErrors: s.loadErrors(r.Context(), ctxID, mark, req.SettleMs),
	})
}

// DefaultSettleMs is how long open/reload keep listening after the load event,
// so errors from async work (fetch callbacks, module top-level await) count.
const DefaultSettleMs = 500

func (s *BridgeServer) loadErrors(ctx context.Context, contextID string, after uint64, settleMs int) LoadErrors {
	switch {
	case settleMs == 0:
		settleMs = DefaultSettleMs
	case settleMs < 0:
		settleMs = 0
	case settleMs > 10000:
		settleMs = 10000
	}
	if settleMs > 0 {
		select {
		case <-time.After(time.Duration(settleMs) * time.Millisecond):
		case <-ctx.Done():
		}
	}
	groups := GroupEntries(s.buf.Query(contextID, ConsoleQueryOptions{AfterID: after, ErrorsOnly: true}))
	le := LoadErrors{ErrorCount: len(groups), Errors: groups, SettleMs: settleMs, State: s.pageState(ctx, contextID)}
	if p, err := s.probe(ctx, contextID); err == nil {
		le.Findings = p.problems() // only what looks wrong: covered controls, flat canvases, ...
	}
	return le
}

// explainBiDiError adds a next step to Firefox errors that come from trying to
// script or reload privileged pages such as about:home or about:newtab.
func explainBiDiError(err error) error {
	msg := err.Error()
	if strings.Contains(msg, "System access is required") || strings.Contains(msg, "not allowed in this context") {
		return fmt.Errorf("%w\nhint: the selected tab is a privileged Firefox page (about:home, about:newtab, ...) that CLILK cannot script; open your dev server with 'clilk page open http://localhost:<port>'", err)
	}
	return err
}

type ViewportRequest struct {
	Width   int    `json:"width"`
	Height  int    `json:"height"`
	Context string `json:"context,omitempty"`
}

// handleViewport resizes the selected tab's viewport (responsive checks: a
// layout bug that only shows on a narrow laptop window).
func (s *BridgeServer) handleViewport(w http.ResponseWriter, r *http.Request) {
	var req ViewportRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeBridgeError(w, http.StatusBadRequest, errors.New("invalid request"))
		return
	}
	if !((req.Width == 0 && req.Height == 0) || (req.Width > 0 && req.Height > 0)) {
		writeBridgeError(w, http.StatusBadRequest, errors.New("width and height must both be positive, or both 0 to reset"))
		return
	}
	ctxID, err := s.resolveContext(r.Context(), req.Context)
	if err != nil {
		writeBridgeError(w, http.StatusNotFound, err)
		return
	}
	if err := s.guard(r.Context(), ctxID); err != nil {
		writeBridgeError(w, http.StatusForbidden, err)
		return
	}
	if err := s.bidi.SetViewport(r.Context(), ctxID, req.Width, req.Height); err != nil {
		writeBridgeError(w, http.StatusBadGateway, explainBiDiError(err))
		return
	}
	writeBridgeJSON(w, http.StatusOK, map[string]any{"context": ctxID, "width": req.Width, "height": req.Height})
}

func (s *BridgeServer) handleState(w http.ResponseWriter, r *http.Request) {
	ctxID, err := s.resolveContext(r.Context(), r.URL.Query().Get("context"))
	if err != nil {
		writeBridgeError(w, http.StatusNotFound, err)
		return
	}
	if err := s.guard(r.Context(), ctxID); err != nil {
		writeBridgeError(w, http.StatusForbidden, err)
		return
	}
	st := s.pageState(r.Context(), ctxID)
	if st == nil {
		writeBridgeJSON(w, http.StatusOK, PageState{})
		return
	}
	writeBridgeJSON(w, http.StatusOK, st)
}

type ProbeRequest struct {
	Context string `json:"context,omitempty"`
}

func (s *BridgeServer) handleProbe(w http.ResponseWriter, r *http.Request) {
	var req ProbeRequest
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&req)
	}
	ctxID, err := s.resolveContext(r.Context(), req.Context)
	if err != nil {
		writeBridgeError(w, http.StatusNotFound, err)
		return
	}
	res, err := s.probe(r.Context(), ctxID)
	if err != nil {
		var na *ErrNotAllowed
		if errors.As(err, &na) {
			writeBridgeError(w, http.StatusForbidden, err)
		} else {
			writeBridgeError(w, http.StatusBadGateway, err)
		}
		return
	}
	writeBridgeJSON(w, http.StatusOK, res)
}

func (s *BridgeServer) handleScreenshot(w http.ResponseWriter, r *http.Request) {
	var req ScreenshotRequest
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&req)
	}
	ctxID, err := s.resolveContext(r.Context(), req.Context)
	if err != nil {
		writeBridgeError(w, http.StatusNotFound, err)
		return
	}
	if err := s.guard(r.Context(), ctxID); err != nil {
		writeBridgeError(w, http.StatusForbidden, err)
		return
	}
	pngBytes, err := s.bidi.CaptureScreenshot(r.Context(), ctxID)
	if err != nil {
		writeBridgeError(w, http.StatusBadGateway, explainBiDiError(err))
		return
	}
	writeBridgeJSON(w, http.StatusOK, ScreenshotResponse{
		Context:    ctxID,
		MimeType:   "image/png",
		DataBase64: base64.StdEncoding.EncodeToString(pngBytes),
	})
}

func (s *BridgeServer) handleTitle(w http.ResponseWriter, r *http.Request) {
	ctxID, err := s.resolveContext(r.Context(), r.URL.Query().Get("context"))
	if err != nil {
		writeBridgeError(w, http.StatusNotFound, err)
		return
	}
	tabs, err := s.listTabs(r.Context())
	if err != nil {
		writeBridgeError(w, http.StatusBadGateway, err)
		return
	}
	for _, t := range tabs {
		if t.Context == ctxID {
			writeBridgeJSON(w, http.StatusOK, TitleResponse{
				Context: t.Context,
				Title:   t.Title,
				URL:     t.URL,
			})
			return
		}
	}
	writeBridgeError(w, http.StatusNotFound, errors.New("selected tab is no longer open; run 'clilk page tabs'"))
}

func (s *BridgeServer) handleShutdown(w http.ResponseWriter, r *http.Request) {
	writeBridgeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	s.shutdownOnce.Do(func() {
		close(s.shutdownCh)
	})
}

func (s *BridgeServer) listTabs(ctx context.Context) ([]TabInfo, error) {
	tree, err := s.bidi.GetTree(ctx)
	if err != nil {
		return nil, err
	}
	selectedID, _ := s.getSelected()

	tabs := make([]TabInfo, len(tree))
	var wg sync.WaitGroup
	for i, c := range tree {
		tabs[i] = TabInfo{
			Index:    i + 1,
			Context:  c.Context,
			URL:      c.URL,
			Selected: c.Context == selectedID,
		}
		wg.Add(1)
		go func(idx int, contextID string) {
			defer wg.Done()
			probeCtx, cancel := context.WithTimeout(ctx, 400*time.Millisecond)
			defer cancel()
			ev, err := s.bidi.Evaluate(probeCtx, contextID,
				"({title: document.title || '', visible: document.visibilityState === 'visible', focused: typeof document.hasFocus === 'function' ? document.hasFocus() : false})",
				false,
			)
			if err != nil || !ev.OK {
				return
			}
			if m, ok := ev.Value.(map[string]any); ok {
				if title, ok := m["title"].(string); ok {
					tabs[idx].Title = title
				}
				visible, _ := m["visible"].(bool)
				focused, _ := m["focused"].(bool)
				tabs[idx].Active = focused || visible
			}
		}(i, c.Context)
	}
	wg.Wait()
	return tabs, nil
}

func (s *BridgeServer) resolveContext(ctx context.Context, explicit string) (string, error) {
	if explicit != "" {
		return explicit, nil
	}
	selectedID, _ := s.getSelected()

	tree, err := s.bidi.GetTree(ctx)
	if err != nil {
		if selectedID != "" {
			return selectedID, nil
		}
		return "", err
	}
	if len(tree) == 0 {
		return "", errors.New("no open browser tabs found")
	}
	if selectedID != "" {
		for _, c := range tree {
			if c.Context == selectedID {
				return selectedID, nil
			}
		}
		return "", errors.New("previously selected tab was closed; run 'clilk page tabs' and 'clilk page use'")
	}

	// Auto-select if nothing was selected yet
	tabs, err := s.listTabs(ctx)
	if err == nil && len(tabs) > 0 {
		chosen := pickInitialTab(tabs)
		s.setSelected(chosen.Context, chosen.URL)
		return chosen.Context, nil
	}
	s.setSelected(tree[0].Context, tree[0].URL)
	return tree[0].Context, nil
}

// guard refuses actions on tabs whose URL is outside the eval allowlist.
// The URL is read fresh from the browser so a tab that navigated away from a
// dev server (e.g. to a signed-in site) is no longer reachable.
func (s *BridgeServer) guard(ctx context.Context, contextID string) error {
	tree, err := s.bidi.GetTree(ctx)
	if err != nil {
		return fmt.Errorf("check tab URL: %w", err)
	}
	for _, c := range tree {
		if c.Context == contextID {
			if URLAllowedInRoot(c.URL, s.cfg.ProjectRoot, s.cfg.EvalAllow) {
				return nil
			}
			return &ErrNotAllowed{URL: c.URL, Patterns: s.cfg.EvalAllow}
		}
	}
	return errors.New("selected tab is no longer open; run 'clilk page tabs'")
}

func (s *BridgeServer) setSelected(contextID, url string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.selectedContext = contextID
	s.selectedURL = url
}

func (s *BridgeServer) getSelected() (string, string) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.selectedContext, s.selectedURL
}

func pickInitialTab(tabs []TabInfo) TabInfo {
	for _, t := range tabs {
		if t.Active {
			return t
		}
	}
	for _, t := range tabs {
		if t.URL != "" && t.URL != "about:blank" {
			return t
		}
	}
	return tabs[0]
}

func cleanupStateIfMatches(projectRoot, sockPath string) {
	st, err := state.Load(projectRoot)
	if err != nil {
		return
	}
	if ctxEntry, ok := st.Contexts["browser"]; ok && ctxEntry.Socket == sockPath {
		delete(st.Contexts, "browser")
		_ = state.Save(projectRoot, st)
	}
}

func writeBridgeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeBridgeError(w http.ResponseWriter, code int, err error) {
	writeBridgeJSON(w, code, map[string]string{"error": err.Error()})
}
