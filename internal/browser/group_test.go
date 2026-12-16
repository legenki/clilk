package browser

import (
	"testing"
	"time"
)

func TestGroupEntriesFoldsFirefoxDuplicates(t *testing.T) {
	t0 := time.Date(2026, 12, 16, 21, 0, 0, 0, time.UTC)
	at := func(ms int) time.Time { return t0.Add(time.Duration(ms) * time.Millisecond) }
	font := "http://localhost:5179/fonts/Missing.woff2"
	model := "http://localhost:5179/models/missing.bin"

	entries := []ConsoleEntry{
		{ID: 1, Kind: "console", Level: "error", Text: "clilk-live-check: deliberate console error", Timestamp: at(0)},
		// console message about the font arrives before its network event
		{ID: 2, Kind: "console", Level: "error", Text: `downloadable font: download failed (font-family: "Missing" style:normal weight:400 width:100 src index:0): status=2147746065 source: ` + font, Timestamp: at(5)},
		{ID: 3, Kind: "network_http", Level: "error", Status: 404, URL: model, Text: "404 File not found GET " + model, Timestamp: at(10)},
		{ID: 4, Kind: "network_http", Level: "error", Status: 404, URL: font, Text: "404 File not found GET " + font, Timestamp: at(12)},
		{ID: 5, Kind: "network_error", Level: "error", URL: font, Text: "FETCH ERROR (NS_ERROR_X): GET " + font, Timestamp: at(13)},
		{ID: 6, Kind: "console", Level: "error", Text: "clilk-live-check: deliberate console error", Timestamp: at(20)},
		// mentions a URL that did not fail: stays its own group
		{ID: 7, Kind: "console", Level: "warn", Text: "loaded http://localhost:5179/ok.js.", Timestamp: at(30)},
	}

	groups := GroupEntries(entries)
	if len(groups) != 4 {
		t.Fatalf("expected 4 groups, got %d: %+v", len(groups), groups)
	}

	if g := groups[0]; g.Text != "clilk-live-check: deliberate console error" || g.Count != 2 ||
		!g.FirstSeen.Equal(at(0)) || !g.LastSeen.Equal(at(20)) || len(g.IDs) != 2 {
		t.Fatalf("console duplicate not folded: %+v", g)
	}

	fontGroup := groups[1]
	if fontGroup.URL != font || fontGroup.Kind != "network_http" || fontGroup.Status != 404 {
		t.Fatalf("font group should be keyed by URL and prefer the HTTP 404: %+v", fontGroup)
	}
	if fontGroup.Count != 2 || len(fontGroup.Related) != 1 || len(fontGroup.IDs) != 3 {
		t.Fatalf("font group should fold network events and attach the font message: %+v", fontGroup)
	}

	if g := groups[2]; g.URL != model || g.Count != 1 || len(g.Related) != 0 {
		t.Fatalf("model 404 group wrong: %+v", g)
	}
	if g := groups[3]; g.Level != "warn" || g.Count != 1 {
		t.Fatalf("unrelated URL mention should stay separate: %+v", g)
	}
}

func TestURLsInText(t *testing.T) {
	got := urlsInText(`Loading module from “http://localhost:5173/src/main.js” was blocked; see (https://x.test/a).`)
	if len(got) != 2 || got[0] != "http://localhost:5173/src/main.js" || got[1] != "https://x.test/a" {
		t.Fatalf("urlsInText = %v", got)
	}
}

func TestFaviconMissIsNotAnError(t *testing.T) {
	b := NewEventBuffer(10)
	for _, u := range []string{"http://localhost:5179/favicon.ico", "http://localhost:5179/img/logo.png"} {
		b.HandleBiDiEvent("network.responseCompleted", []byte(`{"context":"c","request":{"url":"`+u+`","method":"GET"},"response":{"status":404,"statusText":"Not Found"}}`))
	}
	errs := b.Query("c", ConsoleQueryOptions{ErrorsOnly: true})
	if len(errs) != 1 || errs[0].URL != "http://localhost:5179/img/logo.png" {
		t.Fatalf("expected only logo.png in errors, got %+v", errs)
	}
	if all := b.Query("c", ConsoleQueryOptions{}); len(all) != 2 || all[0].Level != "warn" {
		t.Fatalf("favicon 404 should stay visible as a warning, got %+v", all)
	}
}
