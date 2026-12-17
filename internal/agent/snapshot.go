package agent

import (
	"context"
	"encoding/json"
	"time"

	"github.com/legenki/clilk/internal/browser"
	"github.com/legenki/clilk/internal/doctor"
	"github.com/legenki/clilk/internal/linker"
	"github.com/legenki/clilk/internal/proc"
)

type BrowserSnapshot struct {
	SelectedURL   string                 `json:"selected_url,omitempty"`
	SelectedTitle string                 `json:"selected_title,omitempty"`
	ConsoleCount  int                    `json:"console_count"`
	Console       []browser.ConsoleGroup `json:"console,omitempty"`
	State         *browser.PageState     `json:"state,omitempty"`
	ProbeFindings []string               `json:"probe_findings,omitempty"`
}

type ProcSnapshot struct {
	Running       bool              `json:"running"`
	Command       string            `json:"command,omitempty"`
	Port          int               `json:"port,omitempty"`
	PortListening bool              `json:"port_listening,omitempty"`
	Generation    int               `json:"generation"`
	ErrorCount    int               `json:"error_count"`
	RecentErrors  []proc.LogProblem `json:"recent_errors,omitempty"`
}

type ContextSnapshot struct {
	ProjectRoot    string              `json:"project_root"`
	ActiveProfiles []string            `json:"active_profiles,omitempty"`
	Links          []linker.LinkStatus `json:"links,omitempty"`
	DoctorIssues   []doctor.Issue      `json:"doctor_issues,omitempty"`
	Browser        *BrowserSnapshot    `json:"browser,omitempty"`
	Proc           *ProcSnapshot       `json:"proc,omitempty"`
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
		tctx, cancel := context.WithTimeout(ctx, 4*time.Second)
		if title, terr := client.Title(tctx); terr == nil {
			bSnap.SelectedTitle = title.Title
			bSnap.SelectedURL = title.URL
		}
		if cons, cerr := client.Console(tctx, browser.ConsoleRequest{Limit: consoleLimit}); cerr == nil {
			bSnap.ConsoleCount = cons.Count
			bSnap.Console = cons.Groups
		}
		if st, serr := client.State(tctx); serr == nil && st != nil {
			bSnap.State = st
		}
		if probe, perr := client.Probe(tctx, browser.ProbeRequest{}); perr == nil && len(probe.Findings) > 0 {
			bSnap.ProbeFindings = probe.Findings
		}
		cancel()
		snap.Browser = bSnap
	}

	if pClient, _, err := proc.ConnectedClient(projectRoot); err == nil {
		pctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		if pst, serr := pClient.Status(pctx); serr == nil {
			pSnap := &ProcSnapshot{
				Running:       pst.Running,
				Command:       pst.Command,
				Port:          pst.Port,
				PortListening: pst.PortListening,
				Generation:    pst.Generation,
				ErrorCount:    pst.ErrorCount,
			}
			if logs, lerr := pClient.Logs(pctx, proc.LogQueryRequest{ErrorsOnly: true, SinceRestart: true, Limit: 15}); lerr == nil {
				pSnap.RecentErrors = logs.Problems
			}
			snap.Proc = pSnap
		}
		cancel()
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
