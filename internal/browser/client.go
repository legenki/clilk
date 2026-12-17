package browser

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/legenki/clilk/internal/config"
	"github.com/legenki/clilk/internal/gitexclude"
	"github.com/legenki/clilk/internal/state"
)

type AttachOptions struct {
	Host       string
	Port       int
	Match      string
	Launch     bool
	Profile    string // Firefox profile for Launch: "" dedicated dev profile, "default", or a dir
	Executable string // optional override (defaults to os.Executable())
}

type AttachResult struct {
	Context         string   `json:"context"`
	Type            string   `json:"type"`
	WSURL           string   `json:"ws_url"`
	Socket          string   `json:"socket"`
	PID             int      `json:"pid"`
	AlreadyAttached bool     `json:"already_attached,omitempty"`
	SelectedTab     *TabInfo `json:"selected_tab,omitempty"`
}

type DetachResult struct {
	Context  string `json:"context"`
	Detached bool   `json:"detached"`
	Message  string `json:"message,omitempty"`
}

type BridgeClient struct {
	sockPath string
	http     *http.Client
}

func NewBridgeClient(sockPath string) *BridgeClient {
	return &BridgeClient{
		sockPath: sockPath,
		http: &http.Client{
			Timeout: 30 * time.Second,
			Transport: &http.Transport{
				DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
					var d net.Dialer
					return d.DialContext(ctx, "unix", sockPath)
				},
			},
		},
	}
}

func (c *BridgeClient) do(ctx context.Context, method, path string, reqBody, respOut any) error {
	var body io.Reader
	if reqBody != nil {
		b, err := json.Marshal(reqBody)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}

	req, err := http.NewRequestWithContext(ctx, method, "http://clilk-bridge"+path, body)
	if err != nil {
		return err
	}
	if reqBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}

	if resp.StatusCode >= 400 {
		var errPayload struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(raw, &errPayload) == nil && errPayload.Error != "" {
			return errors.New(errPayload.Error)
		}
		return fmt.Errorf("bridge %s %s: status %d: %s", method, path, resp.StatusCode, strings.TrimSpace(string(raw)))
	}

	if respOut != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, respOut); err != nil {
			return fmt.Errorf("parse bridge %s response: %w", path, err)
		}
	}
	return nil
}

func (c *BridgeClient) Health(ctx context.Context) (*HealthResponse, error) {
	var res HealthResponse
	if err := c.do(ctx, http.MethodGet, "/health", nil, &res); err != nil {
		return nil, err
	}
	return &res, nil
}

func (c *BridgeClient) Tabs(ctx context.Context) (*TabsResponse, error) {
	var res TabsResponse
	if err := c.do(ctx, http.MethodGet, "/tabs", nil, &res); err != nil {
		return nil, err
	}
	return &res, nil
}

func (c *BridgeClient) Use(ctx context.Context, req UseRequest) (*TabInfo, error) {
	var res TabInfo
	if err := c.do(ctx, http.MethodPost, "/use", req, &res); err != nil {
		return nil, err
	}
	return &res, nil
}

func (c *BridgeClient) Eval(ctx context.Context, req EvalRequest) (*EvalResult, error) {
	var res EvalResult
	if err := c.do(ctx, http.MethodPost, "/eval", req, &res); err != nil {
		return nil, err
	}
	return &res, nil
}

func (c *BridgeClient) Console(ctx context.Context, req ConsoleRequest) (*ConsoleResponse, error) {
	var res ConsoleResponse
	if err := c.do(ctx, http.MethodPost, "/console", req, &res); err != nil {
		return nil, err
	}
	return &res, nil
}

func (c *BridgeClient) Reload(ctx context.Context, req ReloadRequest) (*ReloadResult, error) {
	var res ReloadResult
	if err := c.do(ctx, http.MethodPost, "/reload", req, &res); err != nil {
		return nil, err
	}
	return &res, nil
}

func (c *BridgeClient) Viewport(ctx context.Context, req ViewportRequest) error {
	return c.do(ctx, http.MethodPost, "/viewport", req, nil)
}

func (c *BridgeClient) Probe(ctx context.Context, req ProbeRequest) (*ProbeResult, error) {
	var res ProbeResult
	if err := c.do(ctx, http.MethodPost, "/probe", req, &res); err != nil {
		return nil, err
	}
	return &res, nil
}

func (c *BridgeClient) State(ctx context.Context) (*PageState, error) {
	var res PageState
	if err := c.do(ctx, http.MethodGet, "/state", nil, &res); err != nil {
		return nil, err
	}
	if res.empty() {
		return nil, nil
	}
	return &res, nil
}

func (c *BridgeClient) Open(ctx context.Context, req OpenRequest) (*OpenResponse, error) {
	var res OpenResponse
	if err := c.do(ctx, http.MethodPost, "/open", req, &res); err != nil {
		return nil, err
	}
	return &res, nil
}

func (c *BridgeClient) Screenshot(ctx context.Context, contextID string) ([]byte, string, error) {
	var res ScreenshotResponse
	if err := c.do(ctx, http.MethodPost, "/screenshot", ScreenshotRequest{Context: contextID}, &res); err != nil {
		return nil, "", err
	}
	data, err := base64.StdEncoding.DecodeString(res.DataBase64)
	if err != nil {
		return nil, "", fmt.Errorf("decode screenshot: %w", err)
	}
	return data, res.Context, nil
}

func (c *BridgeClient) Title(ctx context.Context) (*TitleResponse, error) {
	var res TitleResponse
	if err := c.do(ctx, http.MethodGet, "/title", nil, &res); err != nil {
		return nil, err
	}
	return &res, nil
}

func (c *BridgeClient) Shutdown(ctx context.Context) error {
	return c.do(ctx, http.MethodPost, "/shutdown", map[string]any{}, nil)
}

func ConnectedClient(projectRoot string) (*BridgeClient, state.AttachedContext, error) {
	st, err := state.Load(projectRoot)
	if err != nil {
		return nil, state.AttachedContext{}, err
	}
	ctxEntry, ok := st.Contexts["browser"]
	if !ok || ctxEntry.Socket == "" {
		return nil, state.AttachedContext{}, errors.New("browser context is not attached; run 'clilk ctx attach browser' first")
	}

	client := NewBridgeClient(ctxEntry.Socket)
	healthCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := client.Health(healthCtx); err != nil {
		return nil, ctxEntry, fmt.Errorf("browser bridge is not responding (%v); run 'clilk ctx attach browser' to reconnect", err)
	}
	return client, ctxEntry, nil
}

func Attach(projectRoot string, opts AttachOptions) (*AttachResult, error) {
	host := opts.Host
	if host == "" {
		host = DefaultHost
	}
	port := opts.Port
	if port <= 0 {
		if cfg, err := config.Load(projectRoot); err == nil && cfg.Contexts.Browser != nil && cfg.Contexts.Browser.Port > 0 {
			port = cfg.Contexts.Browser.Port
		}
	}
	if port <= 0 {
		port = DefaultPort
	}

	st, err := state.Load(projectRoot)
	if err != nil {
		return nil, err
	}

	// Check if already attached and healthy
	if existing, ok := st.Contexts["browser"]; ok && existing.Socket != "" {
		client := NewBridgeClient(existing.Socket)
		hctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
		health, herr := client.Health(hctx)
		cancel()
		if herr == nil && health.OK {
			res := &AttachResult{
				Context:         "browser",
				Type:            existing.Type,
				WSURL:           health.WSURL,
				Socket:          existing.Socket,
				PID:             health.PID,
				AlreadyAttached: true,
			}
			if opts.Match != "" {
				uctx, ucancel := context.WithTimeout(context.Background(), 5*time.Second)
				tab, uerr := client.Use(uctx, UseRequest{Match: opts.Match})
				ucancel()
				if uerr != nil {
					return nil, uerr
				}
				res.SelectedTab = tab
			}
			return res, nil
		}
		// Stale socket/state — clean up before reattaching
		_ = os.Remove(existing.Socket)
		delete(st.Contexts, "browser")
	}

	addr := net.JoinHostPort(host, strconv.Itoa(port))
	if !tcpReachable(addr, 500*time.Millisecond) {
		if opts.Launch {
			if err := LaunchFirefox(port, opts.Profile); err != nil {
				return nil, err
			}
			deadline := time.Now().Add(8 * time.Second)
			for time.Now().Before(deadline) {
				if tcpReachable(addr, 300*time.Millisecond) {
					break
				}
				time.Sleep(150 * time.Millisecond)
			}
		}
		if !tcpReachable(addr, 500*time.Millisecond) {
			return nil, fmt.Errorf(
				"cannot connect to Firefox WebDriver BiDi at %s\nStart Firefox with remote debugging enabled:\n  %s\nOr run: clilk ctx attach browser --launch",
				addr, LaunchHint(port),
			)
		}
	}

	exe := opts.Executable
	if exe == "" {
		var err error
		exe, err = os.Executable()
		if err != nil {
			return nil, fmt.Errorf("locate clilk executable: %w", err)
		}
	}

	sockPath := SocketPath(projectRoot)
	_ = os.Remove(sockPath)

	stateDir := filepath.Join(projectRoot, state.StateDirName)
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		return nil, fmt.Errorf("create %s: %w", stateDir, err)
	}
	logPath := filepath.Join(stateDir, "browser-bridge.log")
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return nil, fmt.Errorf("open bridge log %s: %w", logPath, err)
	}

	cmd := exec.Command(exe, "_bridge", "browser",
		"--dir", projectRoot,
		"--host", host,
		"--port", strconv.Itoa(port),
		"--socket", sockPath,
	)
	cmd.Stdin = nil
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}

	if err := cmd.Start(); err != nil {
		_ = logFile.Close()
		return nil, fmt.Errorf("start browser bridge: %w", err)
	}
	pid := cmd.Process.Pid
	_ = logFile.Close()
	_ = cmd.Process.Release()

	client := NewBridgeClient(sockPath)
	var health *HealthResponse
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		hctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
		h, herr := client.Health(hctx)
		cancel()
		if herr == nil && h.OK {
			health = h
			break
		}
		time.Sleep(50 * time.Millisecond)
	}

	if health == nil {
		logTail, _ := os.ReadFile(logPath)
		msg := strings.TrimSpace(string(logTail))
		if msg != "" {
			return nil, fmt.Errorf("browser bridge failed to start: %s", msg)
		}
		return nil, fmt.Errorf("timed out waiting for browser bridge on %s", sockPath)
	}

	var selectedTab *TabInfo
	if opts.Match != "" {
		uctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		tab, uerr := client.Use(uctx, UseRequest{Match: opts.Match})
		cancel()
		if uerr != nil {
			_ = client.Shutdown(context.Background())
			return nil, uerr
		}
		selectedTab = tab
	} else if health.SelectedContext != "" {
		selectedTab = &TabInfo{
			Context:  health.SelectedContext,
			URL:      health.SelectedURL,
			Selected: true,
		}
	}

	wsURL := fmt.Sprintf("ws://%s/session", addr)
	st.Contexts["browser"] = state.AttachedContext{
		Name:       "browser",
		Type:       "firefox-bidi",
		AttachedAt: time.Now().UTC(),
		PID:        pid,
		Socket:     sockPath,
		Meta: map[string]string{
			"host":     host,
			"port":     strconv.Itoa(port),
			"ws_url":   wsURL,
			"protocol": "bidi",
		},
	}
	if err := state.Save(projectRoot, st); err != nil {
		return nil, err
	}
	_, _, _ = gitexclude.Sync(projectRoot, st.ManagedLocalPaths())

	return &AttachResult{
		Context:     "browser",
		Type:        "firefox-bidi",
		WSURL:       wsURL,
		Socket:      sockPath,
		PID:         pid,
		SelectedTab: selectedTab,
	}, nil
}

func Detach(projectRoot string) (*DetachResult, error) {
	st, err := state.Load(projectRoot)
	if err != nil {
		return nil, err
	}
	ctxEntry, ok := st.Contexts["browser"]
	if !ok {
		return &DetachResult{
			Context:  "browser",
			Detached: false,
			Message:  "browser context is not attached",
		}, nil
	}

	if ctxEntry.Socket != "" {
		client := NewBridgeClient(ctxEntry.Socket)
		sctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		err := client.Shutdown(sctx)
		cancel()
		if err != nil && ctxEntry.PID > 0 {
			_ = syscall.Kill(ctxEntry.PID, syscall.SIGTERM)
		}
		_ = os.Remove(ctxEntry.Socket)
	} else if ctxEntry.PID > 0 {
		_ = syscall.Kill(ctxEntry.PID, syscall.SIGTERM)
	}

	delete(st.Contexts, "browser")
	if err := state.Save(projectRoot, st); err != nil {
		return nil, err
	}

	return &DetachResult{
		Context:  "browser",
		Detached: true,
		Message:  "detached browser context (Firefox left running)",
	}, nil
}

func tcpReachable(addr string, timeout time.Duration) bool {
	conn, err := net.DialTimeout("tcp", addr, timeout)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}
