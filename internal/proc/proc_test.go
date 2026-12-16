package proc

import (
	"context"
	"fmt"
	"net"
	"strings"
	"syscall"
	"testing"
	"time"
)

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

func TestLogBufferClassificationAndSinceRestart(t *testing.T) {
	buf := NewLogBuffer(10)
	buf.Add(1, "stdout", "Server listening on :5173")
	buf.Add(1, "stderr", "WARN: deprecated config option")
	buf.Add(1, "stderr", "TypeError: cannot read property 'x' of undefined")
	buf.Add(2, "stdout", "Restarted cleanly")
	buf.Add(2, "stderr", "FATAL: EADDRINUSE port 5173")

	errs := buf.Query(LogQueryOptions{ErrorsOnly: true})
	if len(errs) != 2 {
		t.Fatalf("expected 2 errors, got %+v", errs)
	}

	gen2 := buf.Query(LogQueryOptions{SinceRestart: true, Generation: 2})
	if len(gen2) != 2 || gen2[0].Generation != 2 {
		t.Fatalf("expected 2 gen-2 entries, got %+v", gen2)
	}

	gen2Errs := buf.Query(LogQueryOptions{SinceRestart: true, Generation: 2, ErrorsOnly: true, Clear: true})
	if len(gen2Errs) != 1 || !strings.Contains(gen2Errs[0].Text, "EADDRINUSE") {
		t.Fatalf("unexpected gen-2 error entry: %+v", gen2Errs)
	}
	if total, _ := buf.Counts(); total != 0 {
		t.Fatalf("expected buffer cleared, got %d", total)
	}
}

func TestDaemonSupervisesProcessRestartWaitPortAndCleanShutdown(t *testing.T) {
	proj := t.TempDir()
	port := freePort(t)
	sockPath := SocketPath(proj)

	// Python tiny TCP server that prints startup + error line and listens on port
	pyCode := fmt.Sprintf(
		"import socket, sys, time; "+
			"s = socket.socket(); s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1); "+
			"s.bind(('127.0.0.1', %d)); s.listen(5); "+
			"print('READY_GEN', flush=True); "+
			"print('ERROR: sample startup warning', file=sys.stderr, flush=True); "+
			"time.sleep(30)",
		port,
	)

	d, err := NewDaemon(DaemonConfig{
		ProjectRoot: proj,
		SocketPath:  sockPath,
		Command:     []string{"python3", "-c", pyCode},
		Port:        port,
	})
	if err != nil {
		t.Fatalf("NewDaemon failed: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	serveErr := make(chan error, 1)
	go func() { serveErr <- d.ServeUnix(ctx, sockPath) }()

	client := NewClient(sockPath)
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if h, err := client.Health(ctx); err == nil && h.OK {
			break
		}
	}

	// WaitPort succeeds
	wp, err := client.WaitPort(ctx, port, 5*time.Second)
	if err != nil || !wp.Ready {
		t.Fatalf("WaitPort failed: %+v err=%v", wp, err)
	}

	st1, err := client.Status(ctx)
	if err != nil || !st1.Running || !st1.PortListening || st1.Generation != 1 {
		t.Fatalf("unexpected status gen 1: %+v err=%v", st1, err)
	}
	oldChildPID := st1.ChildPID

	// Logs capture stdout + error
	logs1, err := client.Logs(ctx, LogQueryRequest{ErrorsOnly: true})
	if err != nil || logs1.Count < 1 {
		t.Fatalf("expected error log captured, got %+v err=%v", logs1, err)
	}

	// Restart bumps generation and kills old PID
	st2, err := client.Restart(ctx, false)
	if err != nil || st2.Generation != 2 || st2.ChildPID == oldChildPID {
		t.Fatalf("unexpected status after restart: %+v err=%v", st2, err)
	}
	if _, err := client.WaitPort(ctx, port, 5*time.Second); err != nil {
		t.Fatalf("WaitPort after restart failed: %v", err)
	}

	// Logs --since-restart returns only gen 2
	logs2, err := client.Logs(ctx, LogQueryRequest{SinceRestart: true})
	if err != nil || logs2.Count == 0 {
		t.Fatalf("expected gen-2 logs, got %+v err=%v", logs2, err)
	}
	for _, e := range logs2.Entries {
		if e.Generation != 2 {
			t.Fatalf("found non-gen-2 entry with --since-restart: %+v", e)
		}
	}

	// Shutdown kills child process cleanly (no orphan!)
	newChildPID := st2.ChildPID
	if err := client.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown failed: %v", err)
	}
	if err := <-serveErr; err != nil {
		t.Fatalf("ServeUnix returned error: %v", err)
	}
	if err := syscall.Kill(newChildPID, 0); err == nil {
		t.Fatalf("child process %d is still alive after shutdown!", newChildPID)
	}
}

func TestDaemonWaitPortFailsFastOnCrash(t *testing.T) {
	proj := t.TempDir()
	port := freePort(t)
	sockPath := SocketPath(proj)

	d, err := NewDaemon(DaemonConfig{
		ProjectRoot: proj,
		SocketPath:  sockPath,
		ShellCmd:    "echo 'FATAL: config missing' >&2; exit 2",
		Port:        port,
	})
	if err != nil {
		t.Fatalf("NewDaemon failed: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	serveErr := make(chan error, 1)
	go func() { serveErr <- d.ServeUnix(ctx, sockPath) }()

	client := NewClient(sockPath)
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if h, err := client.Health(ctx); err == nil && h.OK {
			break
		}
	}

	t0 := time.Now()
	_, err = client.WaitPort(ctx, port, 10*time.Second)
	elapsed := time.Since(t0)
	if err == nil {
		t.Fatalf("expected WaitPort to fail on crashing process")
	}
	if elapsed > 3*time.Second {
		t.Fatalf("WaitPort did not fail fast (took %s)", elapsed)
	}
	if !strings.Contains(err.Error(), "FATAL: config missing") {
		t.Fatalf("expected error to include stderr log, got: %v", err)
	}

	_ = client.Shutdown(ctx)
	<-serveErr
}
