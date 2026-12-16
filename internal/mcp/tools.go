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

	"clilk/internal/browser"
	"clilk/internal/config"
	"clilk/internal/doctor"
	"clilk/internal/linker"
	"clilk/internal/state"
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
			Description: "Evaluate a JavaScript expression in the selected Firefox tab.",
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
				},
			},
		},
		{
			Name:        "linked_page_reload",
			Description: "Reload the selected Firefox tab.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"ignore_cache":  map[string]any{"type": "boolean", "description": "Bypass cache"},
					"wait":          map[string]any{"type": "string", "description": "Wait state: none, interactive, or complete"},
					"clear_console": map[string]any{"type": "boolean", "description": "Clear buffered console entries before reload"},
				},
			},
		},
		{
			Name:        "linked_page_screenshot",
			Description: "Capture a PNG screenshot of the selected Firefox tab and return it as an image content block (optionally saving to a file).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"file": map[string]any{"type": "string", "description": "Optional output file path to save the PNG"},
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
	case "linked_page_reload":
		return s.toolPageReload(ctx, rawArgs)
	case "linked_page_screenshot":
		return s.toolPageScreenshot(ctx, rawArgs)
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
