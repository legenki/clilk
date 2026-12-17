package proc

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

type DaemonConfig struct {
	ProjectRoot string
	SocketPath  string
	Command     []string
	ShellCmd    string
	Cwd         string
	Port        int
	Env         map[string]string
}

type HealthResponse struct {
	OK         bool `json:"ok"`
	PID        int  `json:"pid"`
	Running    bool `json:"running"`
	ChildPID   int  `json:"child_pid,omitempty"`
	Port       int  `json:"port,omitempty"`
	Generation int  `json:"generation"`
}

type StatusResponse struct {
	OK            bool      `json:"ok"`
	PID           int       `json:"pid"`
	ChildPID      int       `json:"child_pid,omitempty"`
	Running       bool      `json:"running"`
	Generation    int       `json:"generation"`
	Command       string    `json:"command"`
	Cwd           string    `json:"cwd"`
	Port          int       `json:"port,omitempty"`
	PortListening bool      `json:"port_listening,omitempty"`
	ExitCode      *int      `json:"exit_code,omitempty"`
	ExitError     string    `json:"exit_error,omitempty"`
	StartedAt     time.Time `json:"started_at"`
	UptimeSec     float64   `json:"uptime_sec"`
	LogCount      int       `json:"log_count"`
	ErrorCount    int       `json:"error_count"`
}

type LogQueryRequest struct {
	ErrorsOnly   bool   `json:"errors_only,omitempty"`
	Stream       string `json:"stream,omitempty"`
	SinceRestart bool   `json:"since_restart,omitempty"`
	Limit        int    `json:"limit,omitempty"`
	Clear        bool   `json:"clear,omitempty"`
	// Raw returns error lines one by one instead of problems (tracebacks and
	// stack traces folded into one item, library frames dropped).
	Raw bool `json:"raw,omitempty"`
}

type LogsResponse struct {
	Generation int          `json:"generation"`
	Running    bool         `json:"running"`
	Count      int          `json:"count"`
	Grouped    bool         `json:"grouped,omitempty"`
	Problems   []LogProblem `json:"problems,omitempty"`
	Entries    []LogEntry   `json:"entries,omitempty"`
}

type RestartRequest struct {
	ClearLogs bool `json:"clear_logs,omitempty"`
}

type WaitPortRequest struct {
	Port      int `json:"port,omitempty"`
	TimeoutMs int `json:"timeout_ms,omitempty"`
}

type WaitPortResponse struct {
	Port      int     `json:"port"`
	Ready     bool    `json:"ready"`
	ElapsedMs float64 `json:"elapsed_ms"`
}

type Daemon struct {
	cfg DaemonConfig
	buf *LogBuffer

	mu         sync.Mutex
	running    bool
	childPID   int
	generation int
	exitCode   *int
	exitErr    string
	startedAt  time.Time
	childDone  chan struct{}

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
	sum := sha256.Sum256([]byte("proc:" + abs))
	return filepath.Join("/tmp", fmt.Sprintf("clilk-proc-%s.sock", hex.EncodeToString(sum[:6])))
}

func NewDaemon(cfg DaemonConfig) (*Daemon, error) {
	if len(cfg.Command) == 0 && strings.TrimSpace(cfg.ShellCmd) == "" {
		return nil, errors.New("no command configured for proc daemon")
	}
	if cfg.Cwd == "" {
		cfg.Cwd = cfg.ProjectRoot
	} else if !filepath.IsAbs(cfg.Cwd) && cfg.ProjectRoot != "" {
		cfg.Cwd = filepath.Join(cfg.ProjectRoot, cfg.Cwd)
	}
	d := &Daemon{
		cfg:        cfg,
		buf:        NewLogBuffer(DefaultLogCapacity),
		shutdownCh: make(chan struct{}),
	}
	if err := d.startChild(); err != nil {
		return nil, err
	}
	return d, nil
}

func (d *Daemon) commandString() string {
	if len(d.cfg.Command) > 0 {
		return strings.Join(d.cfg.Command, " ")
	}
	return d.cfg.ShellCmd
}

func (d *Daemon) startChild() error {
	var cmd *exec.Cmd
	if len(d.cfg.Command) > 0 {
		cmd = exec.Command(d.cfg.Command[0], d.cfg.Command[1:]...)
	} else {
		cmd = exec.Command("/bin/sh", "-c", d.cfg.ShellCmd)
	}
	cmd.Dir = d.cfg.Cwd
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if len(d.cfg.Env) > 0 {
		env := os.Environ()
		for k, v := range d.cfg.Env {
			env = append(env, k+"="+v)
		}
		cmd.Env = env
	}

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("stdout pipe: %w", err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return fmt.Errorf("stderr pipe: %w", err)
	}

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start process %q: %w", d.commandString(), err)
	}

	done := make(chan struct{})
	d.mu.Lock()
	d.generation++
	gen := d.generation
	d.running = true
	d.childPID = cmd.Process.Pid
	d.exitCode = nil
	d.exitErr = ""
	d.startedAt = time.Now().UTC()
	d.childDone = done
	d.mu.Unlock()

	var pipeWG sync.WaitGroup
	pipeWG.Add(2)
	scanPipe := func(stream string, r io.Reader) {
		defer pipeWG.Done()
		sc := bufio.NewScanner(r)
		sc.Buffer(make([]byte, 16*1024), 1024*1024)
		for sc.Scan() {
			d.buf.Add(gen, stream, sc.Text())
		}
	}
	go scanPipe("stdout", stdout)
	go scanPipe("stderr", stderr)

	go func() {
		pipeWG.Wait()
		waitErr := cmd.Wait()

		code := 0
		errStr := ""
		if waitErr != nil {
			errStr = waitErr.Error()
			var exitErr *exec.ExitError
			if errors.As(waitErr, &exitErr) {
				code = exitErr.ExitCode()
			} else {
				code = -1
			}
		}

		d.mu.Lock()
		if d.generation == gen {
			d.running = false
			d.exitCode = &code
			d.exitErr = errStr
		}
		d.mu.Unlock()
		close(done)
	}()

	return nil
}

func (d *Daemon) stopChild() {
	d.mu.Lock()
	running := d.running
	pid := d.childPID
	done := d.childDone
	d.mu.Unlock()

	if !running || pid <= 0 {
		if done != nil {
			select {
			case <-done:
			case <-time.After(500 * time.Millisecond):
			}
		}
		return
	}

	// Negative PID signals the entire child process group (Setpgid: true).
	_ = syscall.Kill(-pid, syscall.SIGTERM)
	select {
	case <-done:
		return
	case <-time.After(3 * time.Second):
	}
	_ = syscall.Kill(-pid, syscall.SIGKILL)
	if done != nil {
		select {
		case <-done:
		case <-time.After(2 * time.Second):
		}
	}
}

func (d *Daemon) ServeUnix(ctx context.Context, sockPath string) error {
	if sockPath == "" {
		sockPath = d.cfg.SocketPath
	}
	_ = os.Remove(sockPath)

	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		d.stopChild()
		return fmt.Errorf("listen unix %s: %w", sockPath, err)
	}
	_ = os.Chmod(sockPath, 0o600)
	defer func() {
		_ = ln.Close()
		_ = os.Remove(sockPath)
	}()

	httpSrv := &http.Server{Handler: d.routes()}
	errCh := make(chan error, 1)
	go func() {
		if err := httpSrv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
			return
		}
		errCh <- nil
	}()

	select {
	case <-ctx.Done():
	case <-d.shutdownCh:
	case err := <-errCh:
		d.stopChild()
		return err
	}

	shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(shutCtx)
	d.stopChild()
	return <-errCh
}

func RunDaemon(ctx context.Context, cfg DaemonConfig) error {
	sigCtx, stop := signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	d, err := NewDaemon(cfg)
	if err != nil {
		return err
	}
	return d.ServeUnix(sigCtx, cfg.SocketPath)
}

func (d *Daemon) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/health", d.handleHealth)
	mux.HandleFunc("/status", d.handleStatus)
	mux.HandleFunc("/logs", d.handleLogs)
	mux.HandleFunc("/restart", d.handleRestart)
	mux.HandleFunc("/wait-port", d.handleWaitPort)
	mux.HandleFunc("/shutdown", d.handleShutdown)
	return mux
}

func (d *Daemon) snapshotStatus() StatusResponse {
	d.mu.Lock()
	running := d.running
	childPID := d.childPID
	gen := d.generation
	startedAt := d.startedAt
	var exitCodeCopy *int
	if d.exitCode != nil {
		c := *d.exitCode
		exitCodeCopy = &c
	}
	exitErr := d.exitErr
	d.mu.Unlock()

	total, errCount := d.buf.Counts()
	portListening := false
	if d.cfg.Port > 0 && running {
		portListening = tcpReachable(net.JoinHostPort("127.0.0.1", strconv.Itoa(d.cfg.Port)), 150*time.Millisecond)
	}

	uptime := 0.0
	if !startedAt.IsZero() && running {
		uptime = float64(int64(time.Since(startedAt).Seconds()*10)) / 10.0
	}

	return StatusResponse{
		OK:            true,
		PID:           os.Getpid(),
		ChildPID:      childPID,
		Running:       running,
		Generation:    gen,
		Command:       d.commandString(),
		Cwd:           d.cfg.Cwd,
		Port:          d.cfg.Port,
		PortListening: portListening,
		ExitCode:      exitCodeCopy,
		ExitError:     exitErr,
		StartedAt:     startedAt,
		UptimeSec:     uptime,
		LogCount:      total,
		ErrorCount:    errCount,
	}
}

func (d *Daemon) handleHealth(w http.ResponseWriter, r *http.Request) {
	st := d.snapshotStatus()
	writeJSON(w, http.StatusOK, HealthResponse{
		OK:         true,
		PID:        st.PID,
		Running:    st.Running,
		ChildPID:   st.ChildPID,
		Port:       st.Port,
		Generation: st.Generation,
	})
}

func (d *Daemon) handleStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, d.snapshotStatus())
}

func (d *Daemon) handleLogs(w http.ResponseWriter, r *http.Request) {
	var req LogQueryRequest
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&req)
	}
	d.mu.Lock()
	gen := d.generation
	running := d.running
	d.mu.Unlock()

	if req.ErrorsOnly && !req.Raw {
		// problems need the non-error lines too (traceback frames), so read the
		// whole window and fold it
		all := d.buf.Query(LogQueryOptions{
			Stream:       req.Stream,
			SinceRestart: req.SinceRestart,
			Generation:   gen,
			Clear:        req.Clear,
		})
		problems := ExtractProblems(all, d.cfg.Cwd, d.cfg.ProjectRoot)
		if req.Limit > 0 && len(problems) > req.Limit {
			problems = problems[len(problems)-req.Limit:]
		}
		errCount := 0
		for _, e := range all {
			if e.Level == "error" {
				errCount++
			}
		}
		writeJSON(w, http.StatusOK, LogsResponse{
			Generation: gen, Running: running, Count: errCount, Grouped: true, Problems: problems,
		})
		return
	}
	entries := d.buf.Query(LogQueryOptions{
		ErrorsOnly:   req.ErrorsOnly,
		Stream:       req.Stream,
		SinceRestart: req.SinceRestart,
		Generation:   gen,
		Limit:        req.Limit,
		Clear:        req.Clear,
	})
	writeJSON(w, http.StatusOK, LogsResponse{
		Generation: gen,
		Running:    running,
		Count:      len(entries),
		Entries:    entries,
	})
}

func (d *Daemon) handleRestart(w http.ResponseWriter, r *http.Request) {
	var req RestartRequest
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&req)
	}
	d.stopChild()
	if req.ClearLogs {
		d.buf.Clear()
	}
	if err := d.startChild(); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, d.snapshotStatus())
}

func (d *Daemon) handleWaitPort(w http.ResponseWriter, r *http.Request) {
	var req WaitPortRequest
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&req)
	}
	port := req.Port
	if port <= 0 {
		port = d.cfg.Port
	}
	if port <= 0 {
		writeErr(w, http.StatusBadRequest, errors.New("no port specified (pass port argument or configure contexts.proc.port)"))
		return
	}
	timeout := 15 * time.Second
	if req.TimeoutMs > 0 {
		timeout = time.Duration(req.TimeoutMs) * time.Millisecond
	}

	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	t0 := time.Now()
	deadline := t0.Add(timeout)

	for {
		if tcpReachable(addr, 150*time.Millisecond) {
			writeJSON(w, http.StatusOK, WaitPortResponse{
				Port:      port,
				Ready:     true,
				ElapsedMs: float64(time.Since(t0).Milliseconds()),
			})
			return
		}

		d.mu.Lock()
		running := d.running
		gen := d.generation
		exitCode := d.exitCode
		d.mu.Unlock()

		if !running {
			// Process crashed before opening port — fail fast with recent logs!
			recent := d.buf.Query(LogQueryOptions{
				SinceRestart: true,
				Generation:   gen,
				Limit:        10,
			})
			var tail []string
			for _, e := range recent {
				tail = append(tail, e.Text)
			}
			code := -1
			if exitCode != nil {
				code = *exitCode
			}
			msg := fmt.Sprintf("process exited with code %d before port %d became ready", code, port)
			if len(tail) > 0 {
				msg += "\nrecent logs:\n  " + strings.Join(tail, "\n  ")
			}
			writeErr(w, http.StatusInternalServerError, errors.New(msg))
			return
		}

		if time.Now().After(deadline) || r.Context().Err() != nil {
			writeErr(w, http.StatusGatewayTimeout, fmt.Errorf("timed out after %s waiting for port %d", timeout, port))
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func (d *Daemon) handleShutdown(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	d.shutdownOnce.Do(func() {
		close(d.shutdownCh)
	})
}

func tcpReachable(addr string, timeout time.Duration) bool {
	conn, err := net.DialTimeout("tcp", addr, timeout)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, err error) {
	writeJSON(w, code, map[string]string{"error": err.Error()})
}
