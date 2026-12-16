package browser

import (
	"fmt"
	"net"
	"net/url"
	"strings"
)

// DefaultEvalAllow lists the page origins where CLILK runs JavaScript or takes
// screenshots when clilk.yaml does not set contexts.browser.eval_allow.
//
// The bridge talks to a real browser that may also hold mail, banking or other
// signed-in tabs. Running arbitrary JS (or capturing pixels) there on behalf of
// an AI agent is a data-exfiltration risk, so by default only local development
// origins are reachable. Add LAN hosts or staging domains explicitly, or use
// "*" to opt out of the guard entirely.
var DefaultEvalAllow = []string{
	"localhost",
	"127.0.0.1",
	"::1",
	"0.0.0.0",
	"*.localhost",
	"*.test",
	"file:",
	"about:blank",
}

// URLAllowed reports whether rawURL matches one of the allow patterns.
//
// Pattern forms:
//
//	"*"            any page
//	"about:blank"  exactly this URL
//	"file:"        any URL with that scheme (pattern ends with ':')
//	"localhost"    exact host, any port
//	"localhost:5173" exact host and port
//	"*.test"       any subdomain of test (not "test" itself)
func URLAllowed(rawURL string, patterns []string) bool {
	if len(patterns) == 0 {
		patterns = DefaultEvalAllow
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())
	port := u.Port()

	for _, raw := range patterns {
		p := strings.ToLower(strings.TrimSpace(raw))
		switch {
		case p == "":
			continue
		case p == "*":
			return true
		case p == strings.ToLower(rawURL):
			return true
		case strings.HasSuffix(p, ":") && !strings.Contains(strings.TrimSuffix(p, ":"), ":"):
			if scheme == strings.TrimSuffix(p, ":") {
				return true
			}
			continue
		}
		if scheme != "http" && scheme != "https" {
			continue
		}
		pHost, pPort := splitPatternHostPort(p)
		if pPort != "" && pPort != port {
			continue
		}
		if strings.HasPrefix(pHost, "*.") {
			if strings.HasSuffix(host, pHost[1:]) {
				return true
			}
			continue
		}
		if host == pHost {
			return true
		}
	}
	return false
}

func splitPatternHostPort(p string) (string, string) {
	p = strings.TrimPrefix(strings.TrimPrefix(p, "http://"), "https://")
	p = strings.TrimSuffix(p, "/")
	if h, port, err := net.SplitHostPort(p); err == nil {
		return strings.Trim(h, "[]"), port
	}
	return strings.Trim(p, "[]"), ""
}

// ErrNotAllowed is returned when an action targets a page outside eval_allow.
type ErrNotAllowed struct {
	URL      string
	Patterns []string
}

func (e *ErrNotAllowed) Error() string {
	pats := e.Patterns
	if len(pats) == 0 {
		pats = DefaultEvalAllow
	}
	return fmt.Sprintf(
		"refusing to run on %s: page is not in contexts.browser.eval_allow (allowed: %s). "+
			"Select a dev tab with 'clilk page use --match', or add this host to eval_allow in clilk.yaml",
		e.URL, strings.Join(pats, ", "),
	)
}
