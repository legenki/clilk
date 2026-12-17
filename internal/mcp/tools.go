package mcp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/legenki/clilk/internal/browser"
	"github.com/legenki/clilk/internal/config"
	"github.com/legenki/clilk/internal/doctor"
	"github.com/legenki/clilk/internal/linker"
	"github.com/legenki/clilk/internal/proc"
	"github.com/legenki/clilk/internal/state"
)

func toolDefinitions() []ToolDefinition {
	return []ToolDefinition{
		{
			Name:        "linked_status",
			Description: "Inspect CLILK project root, active profiles, managed symlink states, and attached live contexts (browser/agent).",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
		},
		{
			Name:        "linked_apply",
			Description: "Apply a declarative symlink profile defined in clilk.yaml.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"profile":       map[string]any{"type": "string", "description": "Profile name to apply"},
					"dry_run":       map[string]any{"type": "boolean", "description": "Preview changes without modifying disk"},
					"force":         map[string]any{"type": "boolean", "description": "Replace conflicting symlinks or back up real paths"},
					"allow_missing": map[string]any{"type": "boolean", "description": "Allow linking to targets that do not exist yet"},
				},
				"required": []string{"profile"},
			},
		},
		{
			Name:        "linked_unlink",
			Description: "Safely remove managed symlinks for a profile (or all active profiles).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"profile": map[string]any{"type": "string", "description": "Profile name to unlink"},
					"all":     map[string]any{"type": "boolean", "description": "Unlink all active profiles"},
					"dry_run": map[string]any{"type": "boolean", "description": "Preview removals without modifying disk"},
				},
			},
		},
		{
			Name:        "linked_doctor",
			Description: "Run CLILK diagnostics (broken symlinks, .git/info/exclude sync, stale browser bridge, Vite server.fs.allow, Docker symlink escapes).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"fix": map[string]any{"type": "boolean", "description": "Attempt safe automatic fixes for repairable issues"},
				},
			},
		},
		{
			Name:        "linked_page_tabs",
			Description: "List open tabs in the attached Firefox browser.",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
		},
		{
			Name:        "linked_page_use",
			Description: "Select a Firefox tab by 1-based index, active tab, or URL/title match pattern.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"index":  map[string]any{"type": "integer", "description": "1-based tab index"},
					"active": map[string]any{"type": "boolean", "description": "Select currently active/visible tab"},
					"match":  map[string]any{"type": "string", "description": "Substring to match against tab URL or title"},
					"focus":  map[string]any{"type": "boolean", "description": "Bring selected tab to front in Firefox"},
				},
			},
		},
		{
			Name:        "linked_page_eval",
			Description: "Evaluate a JavaScript expression in the selected Firefox tab. Refused on tabs outside contexts.browser.eval_allow (local dev origins by default).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"expression":    map[string]any{"type": "string", "description": "JavaScript expression to evaluate"},
					"await_promise": map[string]any{"type": "boolean", "description": "Await returned Promise (default true)"},
				},
				"required": []string{"expression"},
			},
		},
		{
			Name:        "linked_page_console",
			Description: "Read buffered console logs, uncaught JS exceptions, and failed HTTP 4xx/5xx or fetchError asset requests from the selected Firefox tab.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"errors_only":  map[string]any{"type": "boolean", "description": "Only return error entries"},
					"network_only": map[string]any{"type": "boolean", "description": "Only return failed network/asset requests"},
					"console_only": map[string]any{"type": "boolean", "description": "Only return JS console/exception entries"},
					"limit":        map[string]any{"type": "integer", "description": "Max recent entries to return (default 100)"},
					"clear":        map[string]any{"type": "boolean", "description": "Clear buffer after reading"},
					"raw":          map[string]any{"type": "boolean", "description": "Return every entry instead of grouping duplicates (default: grouped, one item per problem with count and related messages)"},
				},
			},
		},
		{
			Name:        "linked_page_open",
			Description: "Open a dev URL (e.g. http://localhost:5173) in a new Firefox tab, or in the selected tab with here=true, and select it. Returns the errors the page produced while loading (JS exceptions, console errors, failed requests; grouped, plus a 500 ms settle window), browser state (storage, service workers) and probe findings (covered controls, single-colour canvases), so a separate linked_page_console call is usually not needed. Only URLs allowed by contexts.browser.eval_allow can be opened.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"url":       map[string]any{"type": "string", "description": "URL to open"},
					"here":      map[string]any{"type": "boolean", "description": "Navigate the selected tab instead of opening a new one"},
					"wait":      map[string]any{"type": "string", "description": "Wait state: none, interactive, or complete (default)"},
					"settle_ms": map[string]any{"type": "integer", "description": "Keep collecting errors this long after load (default 500, -1 to skip)"},
				},
				"required": []string{"url"},
			},
		},
		{
			Name:        "linked_page_reload",
			Description: "Reload the selected Firefox tab (cache bypassed). Returns the errors produced during the reload, grouped, so a separate linked_page_console call is usually not needed.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"ignore_cache":  map[string]any{"type": "boolean", "description": "Bypass cache"},
					"wait":          map[string]any{"type": "string", "description": "Wait state: none, interactive, or complete"},
					"clear_console": map[string]any{"type": "boolean", "description": "Clear buffered console entries before reload"},
					"settle_ms":     map[string]any{"type": "integer", "description": "Keep collecting errors this long after load (default 500, -1 to skip)"},
				},
			},
		},
		{
			Name:        "linked_page_probe",
			Description: "Describe the selected tab as text, for bugs with no console error: controls whose centre is covered by another element (with its position, z-index, pointer-events), disabled controls, fixed/absolute elements covering most of the viewport, and canvas colours from a 32x32 pixel sample (a single colour means nothing visible was drawn on top). Cheaper than a screenshot. Only on tabs allowed by eval_allow.",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			Name:        "linked_page_viewport",
			Description: "Resize the selected Firefox tab's viewport (e.g. width=900, height=800) or reset it to the window size with reset=true. Only on tabs allowed by eval_allow.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"width":  map[string]any{"type": "integer", "description": "Viewport width in CSS pixels (must be > 0 unless reset=true)"},
					"height": map[string]any{"type": "integer", "description": "Viewport height in CSS pixels (must be > 0 unless reset=true)"},
					"reset":  map[string]any{"type": "boolean", "description": "Reset viewport to the browser window size"},
				},
			},
		},
		{
			Name:        "linked_page_screenshot",
			Description: "Capture a PNG screenshot of the selected Firefox tab and return it as an image content block (optionally saving to a file). Refused on tabs outside contexts.browser.eval_allow.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"file": map[string]any{"type": "string", "description": "Optional output file path to save the PNG"},
				},
			},
		},
		{
			Name:        "linked_page_diff",
			Description: "Visually diff two PNGs or compare the live Firefox tab against a baseline PNG, returning changed percentage, bounding box, and an optional inline diff image.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"before":        map[string]any{"type": "string", "description": "Baseline PNG path (defaults to .clilk/baseline.png)"},
					"after":         map[string]any{"type": "string", "description": "Optional second PNG path for offline diff (if omitted, captures live Firefox tab)"},
					"out":           map[string]any{"type": "string", "description": "Optional path to save highlighted visual diff PNG"},
					"threshold":     map[string]any{"type": "integer", "description": "Per-channel tolerance 0-255 (default 8)"},
					"save_baseline": map[string]any{"type": "boolean", "description": "Capture live tab as baseline (.clilk/baseline.png) instead of diffing"},
					"include_image": map[string]any{"type": "boolean", "description": "Include inline PNG diff image block when images differ (default true)"},
				},
			},
		},
		{
			Name:        "linked_proc_status",
			Description: "Inspect the supervised devtap/proc local dev server (running state, child PID, port status, generation, log/error counts).",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
		},
		{
			Name:        "linked_proc_logs",
			Description: "Read buffered stdout/stderr logs from the supervised devtap/proc local dev server. With errors_only, returns problems: each Python traceback or Node stack trace folded into one item (exception line, project frames only, count of library frames dropped).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"errors_only":   map[string]any{"type": "boolean", "description": "Only return errors, folded into problems"},
					"raw":           map[string]any{"type": "boolean", "description": "With errors_only: return error lines one by one instead of problems"},
					"since_restart": map[string]any{"type": "boolean", "description": "Only return logs from the current restart generation"},
					"stream":        map[string]any{"type": "string", "description": "Filter by stdout or stderr"},
					"limit":         map[string]any{"type": "integer", "description": "Max recent log entries (default 100)"},
					"clear":         map[string]any{"type": "boolean", "description": "Clear log buffer after reading"},
				},
			},
		},
		{
			Name:        "linked_proc_restart",
			Description: "Cleanly restart the supervised devtap/proc process group, bumping generation and optionally waiting for its port.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"clear_logs":  map[string]any{"type": "boolean", "description": "Clear log buffer before restarting"},
					"wait_port":   map[string]any{"type": "boolean", "description": "Wait until configured TCP port accepts connections"},
					"timeout_sec": map[string]any{"type": "integer", "description": "Wait timeout in seconds (default 15)"},
				},
			},
		},
	}
}

func (s *Server) callTool(ctx context.Context, name string, rawArgs json.RawMessage) ToolResult {
	switch name {
	case "linked_status":
		return s.toolStatus(ctx)
	case "linked_apply":
		return s.toolApply(rawArgs)
	case "linked_unlink":
		return s.toolUnlink(rawArgs)
	case "linked_doctor":
		return s.toolDoctor(rawArgs)
	case "linked_page_tabs":
		return s.toolPageTabs(ctx)
	case "linked_page_use":
		return s.toolPageUse(ctx, rawArgs)
	case "linked_page_eval":
		return s.toolPageEval(ctx, rawArgs)
	case "linked_page_console":
		return s.toolPageConsole(ctx, rawArgs)
	case "linked_page_open":
		return s.toolPageOpen(ctx, rawArgs)
	case "linked_page_reload":
		return s.toolPageReload(ctx, rawArgs)
	case "linked_page_probe":
		return s.toolPageProbe(ctx)
	case "linked_page_viewport":
		return s.toolPageViewport(ctx, rawArgs)
	case "linked_page_screenshot":
		return s.toolPageScreenshot(ctx, rawArgs)
	case "linked_page_diff":
		return s.toolPageDiff(ctx, rawArgs)
	case "linked_proc_status":
		return s.toolProcStatus(ctx)
	case "linked_proc_logs":
		return s.toolProcLogs(ctx, rawArgs)
	case "linked_proc_restart":
		return s.toolProcRestart(ctx, rawArgs)
	default:
		return errorToolResult(fmt.Errorf("unknown tool: %s", name))
	}
}

func (s *Server) toolStatus(ctx context.Context) ToolResult {
	type statusPayload struct {
		*linker.StatusReport
		BrowserHealth *browser.HealthResponse `json:"browser_health,omitempty"`
		Note          string                  `json:"note,omitempty"`
	}

	rep, err := linker.Status(s.projectRoot)
	payload := statusPayload{}
	if err != nil {
		if !errors.Is(err, config.ErrConfigNotFound) {
			return errorToolResult(err)
		}
		st, stErr := state.Load(s.projectRoot)
		if stErr != nil {
			return errorToolResult(stErr)
		}
		payload.StatusReport = &linker.StatusReport{
			ProjectRoot:    s.projectRoot,
			ActiveProfiles: st.ActiveProfiles,
			Profiles:       []linker.ProfileSummary{},
			Links:          []linker.LinkStatus{},
			Contexts:       st.Contexts,
		}
		payload.Note = "clilk.yaml not found in project root"
	} else {
		payload.StatusReport = rep
	}

	if br, ok := payload.Contexts["browser"]; ok && br.Socket != "" {
		hctx, cancel := context.WithTimeout(ctx, 1200*time.Millisecond)
		h, herr := browser.NewBridgeClient(br.Socket).Health(hctx)
		cancel()
		if herr == nil && h.OK {
			payload.BrowserHealth = h
		}
	}

	return jsonTextResult(payload, false)
}

func (s *Server) toolApply(rawArgs json.RawMessage) ToolResult {
	var args struct {
		Profile      string `json:"profile"`
		DryRun       bool   `json:"dry_run"`
		Force        bool   `json:"force"`
		AllowMissing bool   `json:"allow_missing"`
	}
	if len(rawArgs) > 0 {
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorToolResult(fmt.Errorf("invalid arguments: %w", err))
		}
	}
	if args.Profile == "" {
		return errorToolResult(errors.New("profile is required"))
	}
	res, err := linker.Apply(s.projectRoot, args.Profile, linker.ApplyOptions{
		DryRun:       args.DryRun,
		Force:        args.Force,
		AllowMissing: args.AllowMissing,
	})
	if err != nil {
		return errorToolResult(err)
	}
	return jsonTextResult(res, false)
}

func (s *Server) toolUnlink(rawArgs json.RawMessage) ToolResult {
	var args struct {
		Profile string `json:"profile"`
		All     bool   `json:"all"`
		DryRun  bool   `json:"dry_run"`
	}
	if len(rawArgs) > 0 {
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorToolResult(fmt.Errorf("invalid arguments: %w", err))
		}
	}
	res, err := linker.Unlink(s.projectRoot, args.Profile, linker.UnlinkOptions{
		DryRun: args.DryRun,
		All:    args.All,
	})
	if err != nil {
		return errorToolResult(err)
	}
	return jsonTextResult(res, false)
}

func (s *Server) toolDoctor(rawArgs json.RawMessage) ToolResult {
	var args struct {
		Fix bool `json:"fix"`
	}
	if len(rawArgs) > 0 {
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorToolResult(fmt.Errorf("invalid arguments: %w", err))
		}
	}
	rep, err := doctor.Run(s.projectRoot, args.Fix)
	if err != nil {
		return errorToolResult(err)
	}
	return jsonTextResult(rep, false)
}

func (s *Server) toolPageTabs(ctx context.Context) ToolResult {
	client, _, err := browser.ConnectedClient(s.projectRoot)
	if err != nil {
		return errorToolResult(err)
	}
	tctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	res, err := client.Tabs(tctx)
	if err != nil {
		return errorToolResult(err)
	}
	return jsonTextResult(res, false)
}

func (s *Server) toolPageUse(ctx context.Context, rawArgs json.RawMessage) ToolResult {
	var args browser.UseRequest
	if len(rawArgs) > 0 {
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorToolResult(fmt.Errorf("invalid arguments: %w", err))
		}
	}
	client, _, err := browser.ConnectedClient(s.projectRoot)
	if err != nil {
		return errorToolResult(err)
	}
	tctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	res, err := client.Use(tctx, args)
	if err != nil {
		return errorToolResult(err)
	}
	return jsonTextResult(res, false)
}

func (s *Server) toolPageEval(ctx context.Context, rawArgs json.RawMessage) ToolResult {
	var args struct {
		Expression   string `json:"expression"`
		AwaitPromise *bool  `json:"await_promise"`
	}
	if len(rawArgs) > 0 {
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorToolResult(fmt.Errorf("invalid arguments: %w", err))
		}
	}
	if args.Expression == "" {
		return errorToolResult(errors.New("expression is required"))
	}
	awaitPromise := true
	if args.AwaitPromise != nil {
		awaitPromise = *args.AwaitPromise
	}
	client, _, err := browser.ConnectedClient(s.projectRoot)
	if err != nil {
		return errorToolResult(err)
	}
	tctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	res, err := client.Eval(tctx, browser.EvalRequest{
		Expression:   args.Expression,
		AwaitPromise: awaitPromise,
	})
	if err != nil {
		return errorToolResult(err)
	}
	return jsonTextResult(res, !res.OK)
}

func (s *Server) toolPageConsole(ctx context.Context, rawArgs json.RawMessage) ToolResult {
	var args browser.ConsoleRequest
	args.Limit = 100
	if len(rawArgs) > 0 {
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorToolResult(fmt.Errorf("invalid arguments: %w", err))
		}
	}
	client, _, err := browser.ConnectedClient(s.projectRoot)
	if err != nil {
		return errorToolResult(err)
	}
	tctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	res, err := client.Console(tctx, args)
	if err != nil {
		return errorToolResult(err)
	}
	return jsonTextResult(res, false)
}

func (s *Server) toolPageProbe(ctx context.Context) ToolResult {
	client, _, err := browser.ConnectedClient(s.projectRoot)
	if err != nil {
		return errorToolResult(err)
	}
	tctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	res, err := client.Probe(tctx, browser.ProbeRequest{})
	if err != nil {
		return errorToolResult(err)
	}
	return jsonTextResult(res, false)
}

func (s *Server) toolPageOpen(ctx context.Context, rawArgs json.RawMessage) ToolResult {
	var args browser.OpenRequest
	if err := json.Unmarshal(rawArgs, &args); err != nil || args.URL == "" {
		return errorToolResult(fmt.Errorf("invalid arguments: url is required"))
	}
	client, _, err := browser.ConnectedClient(s.projectRoot)
	if err != nil {
		return errorToolResult(err)
	}
	tctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	res, err := client.Open(tctx, args)
	if err != nil {
		return errorToolResult(err)
	}
	return jsonTextResult(res, false)
}

func (s *Server) toolPageReload(ctx context.Context, rawArgs json.RawMessage) ToolResult {
	var args browser.ReloadRequest
	if len(rawArgs) > 0 {
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorToolResult(fmt.Errorf("invalid arguments: %w", err))
		}
	}
	client, _, err := browser.ConnectedClient(s.projectRoot)
	if err != nil {
		return errorToolResult(err)
	}
	tctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	res, err := client.Reload(tctx, args)
	if err != nil {
		return errorToolResult(err)
	}
	return jsonTextResult(res, false)
}

func (s *Server) toolPageViewport(ctx context.Context, rawArgs json.RawMessage) ToolResult {
	var args struct {
		Width  int  `json:"width"`
		Height int  `json:"height"`
		Reset  bool `json:"reset"`
	}
	if len(rawArgs) > 0 {
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorToolResult(fmt.Errorf("invalid arguments: %w", err))
		}
	}
	w, h := args.Width, args.Height
	if args.Reset {
		w, h = 0, 0
	} else if w <= 0 || h <= 0 {
		return errorToolResult(fmt.Errorf("width and height must both be > 0 (or set reset=true)"))
	}
	client, _, err := browser.ConnectedClient(s.projectRoot)
	if err != nil {
		return errorToolResult(err)
	}
	tctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err := client.Viewport(tctx, browser.ViewportRequest{Width: w, Height: h}); err != nil {
		return errorToolResult(err)
	}
	return jsonTextResult(map[string]any{"ok": true, "width": w, "height": h, "reset": w == 0}, false)
}

func (s *Server) toolPageScreenshot(ctx context.Context, rawArgs json.RawMessage) ToolResult {
	var args struct {
		File string `json:"file"`
	}
	if len(rawArgs) > 0 {
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorToolResult(fmt.Errorf("invalid arguments: %w", err))
		}
	}
	client, _, err := browser.ConnectedClient(s.projectRoot)
	if err != nil {
		return errorToolResult(err)
	}
	tctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	pngBytes, ctxID, err := client.Screenshot(tctx, "")
	if err != nil {
		return errorToolResult(err)
	}

	meta := map[string]any{
		"context": ctxID,
		"bytes":   len(pngBytes),
	}
	if args.File != "" {
		outPath := args.File
		if !filepath.IsAbs(outPath) {
			outPath = filepath.Join(s.projectRoot, outPath)
		}
		if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
			return errorToolResult(fmt.Errorf("create screenshot dir: %w", err))
		}
		if err := os.WriteFile(outPath, pngBytes, 0o644); err != nil {
			return errorToolResult(fmt.Errorf("write screenshot: %w", err))
		}
		meta["path"] = outPath
	}

	metaJSON, _ := json.Marshal(meta)
	return ToolResult{
		Content: []ContentBlock{
			{
				Type:     "image",
				Data:     base64.StdEncoding.EncodeToString(pngBytes),
				MimeType: "image/png",
			},
			{
				Type: "text",
				Text: string(metaJSON),
			},
		},
	}
}

func (s *Server) toolPageDiff(ctx context.Context, rawArgs json.RawMessage) ToolResult {
	var args struct {
		Before       string `json:"before"`
		After        string `json:"after"`
		Out          string `json:"out"`
		Threshold    *int   `json:"threshold"`
		SaveBaseline bool   `json:"save_baseline"`
		IncludeImage *bool  `json:"include_image"`
	}
	if len(rawArgs) > 0 {
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorToolResult(fmt.Errorf("invalid arguments: %w", err))
		}
	}

	resolvePath := func(p string) string {
		if filepath.IsAbs(p) {
			return p
		}
		return filepath.Join(s.projectRoot, p)
	}
	captureLive := func() ([]byte, error) {
		client, _, err := browser.ConnectedClient(s.projectRoot)
		if err != nil {
			return nil, err
		}
		tctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		pngBytes, _, err := client.Screenshot(tctx, "")
		return pngBytes, err
	}

	if args.SaveBaseline {
		pngBytes, err := captureLive()
		if err != nil {
			return errorToolResult(err)
		}
		bPath := browser.BaselinePath(s.projectRoot)
		if args.Before != "" {
			bPath = resolvePath(args.Before)
		}
		if err := os.MkdirAll(filepath.Dir(bPath), 0o755); err != nil {
			return errorToolResult(err)
		}
		if err := os.WriteFile(bPath, pngBytes, 0o644); err != nil {
			return errorToolResult(err)
		}
		return jsonTextResult(map[string]any{"baseline_path": bPath, "bytes": len(pngBytes)}, false)
	}

	beforePath := browser.BaselinePath(s.projectRoot)
	if args.Before != "" {
		beforePath = resolvePath(args.Before)
	}
	beforeBytes, err := os.ReadFile(beforePath)
	if err != nil {
		return errorToolResult(fmt.Errorf("read before PNG %s: %w", beforePath, err))
	}

	var afterBytes []byte
	var afterPath string
	if args.After != "" {
		afterPath = resolvePath(args.After)
		afterBytes, err = os.ReadFile(afterPath)
		if err != nil {
			return errorToolResult(fmt.Errorf("read after PNG %s: %w", afterPath, err))
		}
	} else {
		afterBytes, err = captureLive()
		if err != nil {
			return errorToolResult(err)
		}
	}

	threshold := browser.DefaultDiffThreshold
	if args.Threshold != nil {
		threshold = *args.Threshold
	}
	includeImage := true
	if args.IncludeImage != nil {
		includeImage = *args.IncludeImage
	}

	res, diffPNG, err := browser.DiffPNG(beforeBytes, afterBytes, browser.DiffOptions{
		Threshold:     threshold,
		GenerateImage: includeImage || args.Out != "",
	})
	if err != nil {
		return errorToolResult(err)
	}
	res.BeforePath = beforePath
	res.AfterPath = afterPath

	if args.Out != "" && len(diffPNG) > 0 {
		outPath := resolvePath(args.Out)
		if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
			return errorToolResult(err)
		}
		if err := os.WriteFile(outPath, diffPNG, 0o644); err != nil {
			return errorToolResult(err)
		}
		res.DiffImagePath = outPath
	}

	resJSON, _ := json.MarshalIndent(res, "", "  ")
	blocks := make([]ContentBlock, 0, 2)
	if includeImage && !res.Identical && len(diffPNG) > 0 {
		blocks = append(blocks, ContentBlock{
			Type:     "image",
			Data:     base64.StdEncoding.EncodeToString(diffPNG),
			MimeType: "image/png",
		})
	}
	blocks = append(blocks, ContentBlock{
		Type: "text",
		Text: string(resJSON),
	})
	return ToolResult{Content: blocks}
}

func (s *Server) toolProcStatus(ctx context.Context) ToolResult {
	client, _, err := proc.ConnectedClient(s.projectRoot)
	if err != nil {
		return errorToolResult(err)
	}
	tctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	st, err := client.Status(tctx)
	if err != nil {
		return errorToolResult(err)
	}
	return jsonTextResult(st, false)
}

func (s *Server) toolProcLogs(ctx context.Context, rawArgs json.RawMessage) ToolResult {
	var args proc.LogQueryRequest
	args.Limit = 100
	if len(rawArgs) > 0 {
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorToolResult(fmt.Errorf("invalid arguments: %w", err))
		}
	}
	client, _, err := proc.ConnectedClient(s.projectRoot)
	if err != nil {
		return errorToolResult(err)
	}
	tctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	res, err := client.Logs(tctx, args)
	if err != nil {
		return errorToolResult(err)
	}
	return jsonTextResult(res, false)
}

func (s *Server) toolProcRestart(ctx context.Context, rawArgs json.RawMessage) ToolResult {
	var args struct {
		ClearLogs  bool `json:"clear_logs"`
		WaitPort   bool `json:"wait_port"`
		TimeoutSec int  `json:"timeout_sec"`
	}
	if len(rawArgs) > 0 {
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorToolResult(fmt.Errorf("invalid arguments: %w", err))
		}
	}
	timeout := 15 * time.Second
	if args.TimeoutSec > 0 {
		timeout = time.Duration(args.TimeoutSec) * time.Second
	}
	client, _, err := proc.ConnectedClient(s.projectRoot)
	if err != nil {
		return errorToolResult(err)
	}
	tctx, cancel := context.WithTimeout(ctx, timeout+10*time.Second)
	defer cancel()
	st, err := client.Restart(tctx, args.ClearLogs)
	if err != nil {
		return errorToolResult(err)
	}
	if args.WaitPort && st.Port > 0 {
		if _, werr := client.WaitPort(tctx, st.Port, timeout); werr != nil {
			return errorToolResult(werr)
		}
		if fresh, ferr := client.Status(tctx); ferr == nil {
			st = fresh
		}
	}
	return jsonTextResult(st, false)
}
