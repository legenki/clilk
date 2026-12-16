package browser

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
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

// ProfileDefault selects the user's normal Firefox profile for --launch.
const ProfileDefault = "default"

// DevProfileDir is the dedicated profile CLILK launches Firefox with.
//
// Opening a remote debugging port on your everyday profile lets any local
// process drive a browser that is signed in to mail, banking, etc. A separate
// profile keeps those sessions out of reach.
func DevProfileDir() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return filepath.Join(os.TempDir(), "clilk-firefox-profile")
	}
	return filepath.Join(home, ".local", "share", "clilk", "firefox-profile")
}

// resolveProfile maps the configured profile value to a directory
// ("" for the user's default profile).
func resolveProfile(profile string) string {
	switch profile {
	case "":
		return DevProfileDir()
	case ProfileDefault:
		return ""
	default:
		return profile
	}
}

func launchArgs(port int, profileDir string) []string {
	args := []string{}
	if profileDir != "" {
		args = append(args, "-profile", profileDir, "-no-remote", "-new-instance")
	}
	args = append(args, fmt.Sprintf("--remote-debugging-port=%d", port))
	if profileDir != "" {
		// A fresh profile would open about:home, a privileged page that
		// WebDriver BiDi cannot script. about:blank is a normal content page.
		args = append(args, "about:blank")
	}
	return args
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
	cmd := fmt.Sprintf("%q", bin)
	for _, a := range launchArgs(port, DevProfileDir()) {
		cmd += " " + fmt.Sprintf("%q", a)
	}
	return cmd
}

// LaunchFirefox starts Firefox with remote debugging enabled. profile is ""
// for the dedicated CLILK dev profile, "default" for the user's normal
// profile, or a profile directory path.
func LaunchFirefox(port int, profile string) error {
	if port <= 0 {
		port = DefaultPort
	}
	bin := FindFirefoxBinary()
	if bin == "" {
		return fmt.Errorf("Firefox binary not found; install Firefox or start it manually with --remote-debugging-port=%d", port)
	}

	profileDir := resolveProfile(profile)
	if profileDir != "" {
		if err := os.MkdirAll(profileDir, 0o700); err != nil {
			return fmt.Errorf("create Firefox profile dir %s: %w", profileDir, err)
		}
	}

	cmd := exec.Command(bin, launchArgs(port, profileDir)...)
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
