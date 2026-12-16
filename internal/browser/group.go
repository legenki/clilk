package browser

import (
	"regexp"
	"strings"
	"time"
)

// ConsoleGroup is one problem on the page, with its duplicates folded in.
//
// Firefox often reports a single failure several times: a 404 arrives as a
// network event, and a failed web font adds its own "downloadable font:
// download failed ... source: <url>" console message. For an agent that is
// noise, so groups key network failures by URL and attach console messages
// that mention the same URL as Related. Identical console messages collapse
// into one group with Count.
type ConsoleGroup struct {
	Kind      string    `json:"kind"`
	Level     string    `json:"level"`
	Text      string    `json:"text"`
	URL       string    `json:"url,omitempty"`
	Status    int       `json:"status,omitempty"`
	Count     int       `json:"count"`             // occurrences of the primary message
	Related   []string  `json:"related,omitempty"` // other messages about the same URL
	FirstSeen time.Time `json:"first_seen"`
	LastSeen  time.Time `json:"last_seen"`
	IDs       []uint64  `json:"ids"`
}

var textURLPattern = regexp.MustCompile(`(?:https?|file)://[^\s"'<>()\[\]{}“”‘’«»]+`)

// urlsInText returns URLs mentioned in a console message.
func urlsInText(s string) []string {
	found := textURLPattern.FindAllString(s, -1)
	for i, u := range found {
		found[i] = strings.TrimRight(u, ".,;:!?")
	}
	return found
}

func isNetwork(kind string) bool {
	return kind == "network_http" || kind == "network_error"
}

// GroupEntries folds duplicate and related entries. Groups keep the order in
// which each problem first appeared.
func GroupEntries(entries []ConsoleEntry) []ConsoleGroup {
	failedURLs := map[string]bool{}
	for _, e := range entries {
		if isNetwork(e.Kind) && e.URL != "" {
			failedURLs[e.URL] = true
		}
	}

	groups := make([]ConsoleGroup, 0, len(entries))
	index := map[string]int{}

	touch := func(g *ConsoleGroup, e ConsoleEntry) {
		g.IDs = append(g.IDs, e.ID)
		if e.Timestamp.Before(g.FirstSeen) {
			g.FirstSeen = e.Timestamp
		}
		if e.Timestamp.After(g.LastSeen) {
			g.LastSeen = e.Timestamp
		}
	}
	// netGroup returns the group for a failed URL, creating a placeholder if a
	// console message about it arrived before the network event did.
	netGroup := func(url string, e ConsoleEntry) *ConsoleGroup {
		key := "net|" + url
		if i, ok := index[key]; ok {
			return &groups[i]
		}
		index[key] = len(groups)
		groups = append(groups, ConsoleGroup{URL: url, FirstSeen: e.Timestamp, LastSeen: e.Timestamp})
		return &groups[len(groups)-1]
	}

	for _, e := range entries {
		if isNetwork(e.Kind) && e.URL != "" {
			g := netGroup(e.URL, e)
			if g.Count == 0 {
				g.Kind, g.Level, g.Text, g.Status = e.Kind, e.Level, e.Text, e.Status
			} else if e.Kind == "network_http" && g.Kind == "network_error" {
				// prefer the HTTP status over a generic fetch error
				g.Kind, g.Text, g.Status = e.Kind, e.Text, e.Status
			}
			g.Count++
			touch(g, e)
			continue
		}

		related := ""
		for _, u := range urlsInText(e.Text) {
			if failedURLs[u] {
				related = u
				break
			}
		}
		if related != "" {
			g := netGroup(related, e)
			if !containsString(g.Related, e.Text) {
				g.Related = append(g.Related, e.Text)
			}
			touch(g, e)
			continue
		}

		key := "msg|" + e.Kind + "|" + e.Level + "|" + e.Text
		if i, ok := index[key]; ok {
			groups[i].Count++
			touch(&groups[i], e)
			continue
		}
		index[key] = len(groups)
		groups = append(groups, ConsoleGroup{
			Kind: e.Kind, Level: e.Level, Text: e.Text, URL: e.URL, Status: e.Status,
			Count: 1, FirstSeen: e.Timestamp, LastSeen: e.Timestamp, IDs: []uint64{e.ID},
		})
	}
	return groups
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
