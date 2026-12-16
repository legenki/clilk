package proc

import (
	"bytes"
	"context"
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

type UpOptions struct {
	Command    []string
	ShellCmd   string
	Cwd        string
	Port       int
	Env        map[string]string
	Wait       bool
	Timeout    time.Duration
	Executable string
}

type UpResult struct {
	Context       string          `json:"context"`
	Type          string          `json:"type"`
	Socket        string          `json:"socket"`
	PID           int             `json:"pid"`
	ChildPID      int             `json:"child_pid"`
	Command       string          `json:"command"`
	Port          int             `json:"port,omitempty"`
	PortListening bool            `json:"port_listening,omitempty"`
	Status        *StatusResponse `json:"status,omitempty"`
}

type DownResult struct {
	Context  string `json:"context"`
	Detached bool   `json:"detached"`
	Message  string `json:"message,omitempty"`
}

type Client struct {
	sockPath string
	http     *http.Client
}

func NewClient(sockPath string) *Client {
	return &Client{
		sockPath: sockPath,
		http: &http.Client{
			Timeout: 60 * time.Second,
			Transport: &http.Transport{
				DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
					var d net.Dialer
					return d.DialContext(ctx, "unix", sockPath)
				},
			},
		},
	}
}

func (c *Client) do(ctx context.Context, method, path string, reqBody, respOut any) error {
	var body io.Reader
	if reqBody != nil {
		b, err := json.Marshal(reqBody)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://clilk-proc"+path, body)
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
		return fmt.Errorf("proc bridge %s %s: status %d: %s", method, path, resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	if respOut != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, respOut); err != nil {
			return fmt.Errorf("parse proc %s response: %w", path, err)
		}
	}
	return nil
}

func (c *Client) Health(ctx context.Context) (*HealthResponse, error) {
	var res HealthResponse
	if err := c.do(ctx, http.MethodGet, "/health", nil, &res); err != nil {
		return nil, err
	}
	return &res, nil
}

func (c *Client) Status(ctx context.Context) (*StatusResponse, error) {
	var res StatusResponse
	if err := c.do(ctx, http.MethodGet, "/status", nil, &res); err != nil {
		return nil, err
	}
	return &res, nil
}

func (c *Client) Logs(ctx context.Context, req LogQueryRequest) (*LogsResponse, error) {
	var res LogsResponse
	if err := c.do(ctx, http.MethodPost, "/logs", req, &res); err != nil {
		return nil, err
	}
	return &res, nil
}

func (c *Client) Restart(ctx context.Context, clearLogs bool) (*StatusResponse, error) {
	var res StatusResponse
	if err := c.do(ctx, http.MethodPost, "/restart", RestartRequest{ClearLogs: clearLogs}, &res); err != nil {
		return nil, err
	}
	return &res, nil
}

func (c *Client) WaitPort(ctx context.Context, port int, timeout time.Duration) (*WaitPortResponse, error) {
	req := WaitPortRequest{Port: port}
	if timeout > 0 {
		req.TimeoutMs = int(timeout.Milliseconds())
	}
	var res WaitPortResponse
	if err := c.do(ctx, http.MethodPost, "/wait-port", req, &res); err != nil {
		return nil, err
	}
	return &res, nil
}

func (c *Client) Shutdown(ctx context.Context) error {
	return c.do(ctx, http.MethodPost, "/shutdown", map[string]any{}, nil)
}

func ConnectedClient(projectRoot string) (*Client, state.AttachedContext, error) {
	st, err := state.Load(projectRoot)
	if err != nil {
		return nil, state.AttachedContext{}, err
	}
	ctxEntry, ok := st.Contexts["proc"]
	if !ok || ctxEntry.Socket == "" {
		return nil, state.AttachedContext{}, errors.New("proc context is not running; start one with 'clilk devtap up -- <cmd>' or 'clilk proc up'")
	}
	client := NewClient(ctxEntry.Socket)
	hctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := client.Health(hctx); err != nil {
		return nil, ctxEntry, fmt.Errorf("proc bridge is not responding (%v); run 'clilk devtap down' or 'clilk doctor --fix'", err)
	}
	return client, ctxEntry, nil
}

func Up(projectRoot string, opts UpOptions) (*UpResult, error) {
	// Resolve defaults from clilk.yaml contexts.proc when omitted
	if cfg, err := config.Load(projectRoot); err == nil && cfg.Contexts.Proc != nil {
		pc := cfg.Contexts.Proc
		if len(opts.Command) == 0 && strings.TrimSpace(opts.ShellCmd) == "" {
			opts.ShellCmd = pc.Command
		}
		if opts.Port <= 0 {
			opts.Port = pc.Port
		}
		if opts.Cwd == "" {
			opts.Cwd = pc.Cwd
		}
		if len(opts.Env) == 0 && len(pc.Env) > 0 {
			opts.Env = pc.Env
		}
	}

	if len(opts.Command) == 0 && strings.TrimSpace(opts.ShellCmd) == "" {
		return nil, errors.New("no command specified (pass '-- <cmd> [args...]', '--cmd \"...\"', or set contexts.proc.command in clilk.yaml)")
	}

	st, err := state.Load(projectRoot)
	if err != nil {
		return nil, err
	}

	if existing, ok := st.Contexts["proc"]; ok && existing.Socket != "" {
		c := NewClient(existing.Socket)
		hctx, cancel := context.WithTimeout(context.Background(), 1200*time.Millisecond)
		h, herr := c.Health(hctx)
		cancel()
		if herr == nil && h.OK {
			return nil, fmt.Errorf("proc context is already attached (pid %d); run 'clilk devtap restart' or 'clilk devtap down'", h.PID)
		}
		_ = os.Remove(existing.Socket)
		delete(st.Contexts, "proc")
	}

	exe := opts.Executable
	if exe == "" {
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
	logPath := filepath.Join(stateDir, "proc-bridge.log")
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return nil, fmt.Errorf("open proc log %s: %w", logPath, err)
	}

	bridgeArgs := []string{
		"_bridge", "proc",
		"--dir", projectRoot,
		"--socket", sockPath,
	}
	if opts.Port > 0 {
		bridgeArgs = append(bridgeArgs, "--port", strconv.Itoa(opts.Port))
	}
	if opts.Cwd != "" {
		bridgeArgs = append(bridgeArgs, "--cwd", opts.Cwd)
	}
	if len(opts.Command) > 0 {
		b, _ := json.Marshal(opts.Command)
		bridgeArgs = append(bridgeArgs, "--argv", string(b))
	} else {
		bridgeArgs = append(bridgeArgs, "--cmd", opts.ShellCmd)
	}
	if len(opts.Env) > 0 {
		b, _ := json.Marshal(opts.Env)
		bridgeArgs = append(bridgeArgs, "--env", string(b))
	}

	cmd := exec.Command(exe, bridgeArgs...)
	cmd.Stdin = nil
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}

	if err := cmd.Start(); err != nil {
		_ = logFile.Close()
		return nil, fmt.Errorf("start proc bridge: %w", err)
	}
	daemonPID := cmd.Process.Pid
	_ = logFile.Close()
	_ = cmd.Process.Release()

	client := NewClient(sockPath)
	var status *StatusResponse
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		sctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
		s, serr := client.Status(sctx)
		cancel()
		if serr == nil && s.OK {
			status = s
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if status == nil {
		logTail, _ := os.ReadFile(logPath)
		msg := strings.TrimSpace(string(logTail))
		if msg != "" {
			return nil, fmt.Errorf("proc bridge failed to start: %s", msg)
		}
		return nil, fmt.Errorf("timed out waiting for proc bridge on %s", sockPath)
	}

	if opts.Wait && opts.Port > 0 {
		timeout := opts.Timeout
		if timeout <= 0 {
			timeout = 15 * time.Second
		}
		wctx, cancel := context.WithTimeout(context.Background(), timeout+2*time.Second)
		_, werr := client.WaitPort(wctx, opts.Port, timeout)
		cancel()
		if werr != nil {
			_ = client.Shutdown(context.Background())
			return nil, werr
		}
		sctx, scancel := context.WithTimeout(context.Background(), 2*time.Second)
		if fresh, ferr := client.Status(sctx); ferr == nil {
			status = fresh
		}
		scancel()
	}

	meta := map[string]string{
		"command": status.Command,
		"cwd":     status.Cwd,
	}
	if opts.Port > 0 {
		meta["port"] = strconv.Itoa(opts.Port)
	}
	st.Contexts["proc"] = state.AttachedContext{
		Name:       "proc",
		Type:       "devtap",
		AttachedAt: time.Now().UTC(),
		PID:        daemonPID,
		Socket:     sockPath,
		Meta:       meta,
	}
	if err := state.Save(projectRoot, st); err != nil {
		return nil, err
	}
	_, _, _ = gitexclude.Sync(projectRoot, st.ManagedLocalPaths())

	return &UpResult{
		Context:       "proc",
		Type:          "devtap",
		Socket:        sockPath,
		PID:           daemonPID,
		ChildPID:      status.ChildPID,
		Command:       status.Command,
		Port:          status.Port,
		PortListening: status.PortListening,
		Status:        status,
	}, nil
}

func Down(projectRoot string) (*DownResult, error) {
	st, err := state.Load(projectRoot)
	if err != nil {
		return nil, err
	}
	ctxEntry, ok := st.Contexts["proc"]
	if !ok {
		return &DownResult{
			Context:  "proc",
			Detached: false,
			Message:  "proc context is not running",
		}, nil
	}

	if ctxEntry.Socket != "" {
		c := NewClient(ctxEntry.Socket)
		sctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		err := c.Shutdown(sctx)
		cancel()
		if err != nil && ctxEntry.PID > 0 {
			_ = syscall.Kill(ctxEntry.PID, syscall.SIGTERM)
		}
		_ = os.Remove(ctxEntry.Socket)
	} else if ctxEntry.PID > 0 {
		_ = syscall.Kill(ctxEntry.PID, syscall.SIGTERM)
	}

	delete(st.Contexts, "proc")
	if err := state.Save(projectRoot, st); err != nil {
		return nil, err
	}
	return &DownResult{
		Context:  "proc",
		Detached: true,
		Message:  "stopped managed process and detached proc context",
	}, nil
}
