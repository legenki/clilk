package browser

import (
	"path/filepath"
	"testing"
)

func TestURLAllowedDefaults(t *testing.T) {
	cases := map[string]bool{
		"http://localhost:5173/sketch":  true,
		"https://127.0.0.1:8080/":       true,
		"http://[::1]:3000/":            true,
		"http://0.0.0.0:5173/":          true,
		"http://app.localhost/":         true,
		"https://shop.test/cart":        true,
		"file:///Users/andy/index.html": true,
		"about:blank":                   true,
		"about:home":                    false,
		"https://mail.google.com/":      false,
		"https://example.com/":          false,
		"https://localhost.evil.com/":   false,
		"https://evil.com/?localhost":   false,
		"http://192.168.1.20:5173/":     false,
		"javascript:alert(1)":           false,
		"https://test/":                 false,
	}
	for u, want := range cases {
		if got := URLAllowed(u, nil); got != want {
			t.Errorf("URLAllowed(%q) = %v, want %v", u, got, want)
		}
	}
}

func TestURLAllowedCustomPatterns(t *testing.T) {
	pats := []string{"192.168.1.20:5173", "*.staging.example.com", "https://preview.dev/"}
	cases := map[string]bool{
		"http://192.168.1.20:5173/":         true,
		"http://192.168.1.20:8080/":         false,
		"https://app.staging.example.com/x": true,
		"https://staging.example.com/":      false,
		"https://preview.dev/page":          true,
		"http://localhost:5173/":            false, // custom list replaces defaults
	}
	for u, want := range cases {
		if got := URLAllowed(u, pats); got != want {
			t.Errorf("URLAllowed(%q) = %v, want %v", u, got, want)
		}
	}
	if !URLAllowed("https://anything.example/", []string{"*"}) {
		t.Error("'*' should allow everything")
	}
}

func TestLaunchArgsUseDedicatedProfile(t *testing.T) {
	args := launchArgs(9222, resolveProfile(""))
	if len(args) < 4 || args[0] != "-profile" || args[1] != DevProfileDir() {
		t.Fatalf("expected dedicated profile args, got %v", args)
	}
	if args[len(args)-1] != "about:blank" {
		t.Fatalf("dedicated profile should start on about:blank, got %v", args)
	}
	if got := launchArgs(9222, resolveProfile(ProfileDefault)); len(got) != 1 {
		t.Fatalf("'default' profile should only pass the port, got %v", got)
	}
}

func TestURLAllowedInRootScopesDefaultFileURLs(t *testing.T) {
	root := t.TempDir()
	inside := "file://" + filepath.Join(root, "sketch", "index.html")
	outside := "file:///etc/passwd"

	if !URLAllowedInRoot(inside, root, nil) {
		t.Errorf("expected file URL inside projectRoot to be allowed: %s", inside)
	}
	if URLAllowedInRoot(outside, root, nil) {
		t.Errorf("expected file URL outside projectRoot to be denied under default allowlist: %s", outside)
	}
	if !URLAllowedInRoot(outside, root, []string{"file:"}) {
		t.Errorf("expected explicit 'file:' pattern to allow any file URL: %s", outside)
	}
}
