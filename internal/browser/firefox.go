package browser

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"syscall"
)

const (
	DefaultHost = "127.0.0.1"
	DefaultPort = 9222
)

func FindFirefoxBinary() string {
	if runtime.GOOS == "darwin" {
		candidates := []string{
			"/Applications/Firefox.app/Contents/MacOS/firefox",
			"/Applications/Firefox Developer Edition.app/Contents/MacOS/firefox",
			"/Applications/Firefox Nightly.app/Contents/MacOS/firefox",
		}
		for _, p := range candidates {
			if _, err := os.Stat(p); err == nil {
				return p
			}
		}
	}
	if p, err := exec.LookPath("firefox"); err == nil {
		return p
	}
	return ""
}

func LaunchHint(port int) string {
	if port <= 0 {
		port = DefaultPort
	}
	bin := FindFirefoxBinary()
	if bin == "" {
		if runtime.GOOS == "darwin" {
			bin = "/Applications/Firefox.app/Contents/MacOS/firefox"
		} else {
			bin = "firefox"
		}
	}
	return fmt.Sprintf("%s --remote-debugging-port=%d", bin, port)
}

func LaunchFirefox(port int) error {
	if port <= 0 {
		port = DefaultPort
	}
	bin := FindFirefoxBinary()
	if bin == "" {
		return fmt.Errorf("Firefox binary not found; install Firefox or start it manually with --remote-debugging-port=%d", port)
	}

	cmd := exec.Command(bin, fmt.Sprintf("--remote-debugging-port=%d", port))
	cmd.Stdin = nil
	cmd.Stdout = nil
	cmd.Stderr = nil
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("launch Firefox: %w", err)
	}
	_ = cmd.Process.Release()
	return nil
}
