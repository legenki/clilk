package agent

import (
	"context"
	"encoding/json"
	"time"

	"clilk/internal/browser"
	"clilk/internal/doctor"
	"clilk/internal/linker"
)

type BrowserSnapshot struct {
	SelectedURL   string                 `json:"selected_url,omitempty"`
	SelectedTitle string                 `json:"selected_title,omitempty"`
	ConsoleCount  int                    `json:"console_count"`
	Console       []browser.ConsoleEntry `json:"console,omitempty"`
}

type ContextSnapshot struct {
	ProjectRoot    string              `json:"project_root"`
	ActiveProfiles []string            `json:"active_profiles,omitempty"`
	Links          []linker.LinkStatus `json:"links,omitempty"`
	DoctorIssues   []doctor.Issue      `json:"doctor_issues,omitempty"`
	Browser        *BrowserSnapshot    `json:"browser,omitempty"`
}

func CollectSnapshot(ctx context.Context, projectRoot string) *ContextSnapshot {
	return CollectSnapshotWithLimit(ctx, projectRoot, 50)
}

func CollectSnapshotWithLimit(ctx context.Context, projectRoot string, consoleLimit int) *ContextSnapshot {
	if consoleLimit <= 0 {
		consoleLimit = 50
	}
	snap := &ContextSnapshot{
		ProjectRoot: projectRoot,
	}

	if st, err := linker.Status(projectRoot); err == nil {
		snap.ActiveProfiles = st.ActiveProfiles
		snap.Links = st.Links
	}

	if doc, err := doctor.Run(projectRoot, false); err == nil {
		for _, iss := range doc.Issues {
			if iss.Severity != doctor.SeverityOK {
				snap.DoctorIssues = append(snap.DoctorIssues, iss)
			}
		}
	}

	if client, _, err := browser.ConnectedClient(projectRoot); err == nil {
		bSnap := &BrowserSnapshot{}
		tctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		if title, terr := client.Title(tctx); terr == nil {
			bSnap.SelectedTitle = title.Title
			bSnap.SelectedURL = title.URL
		}
		if cons, cerr := client.Console(tctx, browser.ConsoleRequest{Limit: consoleLimit}); cerr == nil {
			bSnap.ConsoleCount = cons.Count
			bSnap.Console = cons.Entries
		}
		cancel()
		snap.Browser = bSnap
	}

	return snap
}

func (s *ContextSnapshot) RenderJSON() string {
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return "{}"
	}
	return string(b)
}

func (s *ContextSnapshot) RenderCompact(maxChars int) string {
	raw := s.RenderJSON()
	if maxChars > 0 && len(raw) > maxChars {
		return raw[:maxChars] + "\n... (truncated)"
	}
	return raw
}
