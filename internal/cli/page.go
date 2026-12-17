package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/legenki/clilk/internal/browser"
	"github.com/legenki/clilk/internal/output"
)

func newPageCmd(opts *rootOptions) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "page",
		Short: "Inspect and control an attached Firefox browser tab",
	}

	cmd.AddCommand(
		newPageTabsCmd(opts),
		newPageUseCmd(opts),
		newPageEvalCmd(opts),
		newPageConsoleCmd(opts),
		newPageOpenCmd(opts),
		newPageProbeCmd(opts),
		newPageViewportCmd(opts),
		newPageReloadCmd(opts),
		newPageScreenshotCmd(opts),
		newPageDiffCmd(opts),
		newPageTitleCmd(opts),
	)
	return cmd
}

func newPageTabsCmd(opts *rootOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "tabs",
		Short: "List open tabs in the attached browser",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := opts.projectDir()
			if err != nil {
				return err
			}
			client, _, err := browser.ConnectedClient(dir)
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()

			res, err := client.Tabs(ctx)
			if err != nil {
				return err
			}
			if opts.jsonOut {
				return output.WriteJSON(cmd.OutOrStdout(), res)
			}

			out := cmd.OutOrStdout()
			if len(res.Tabs) == 0 {
				_, _ = fmt.Fprintln(out, "No open tabs found.")
				return nil
			}
			tw := output.NewTabWriter(out)
			_, _ = fmt.Fprintln(tw, "SEL\t#\tTITLE\tURL")
			for _, t := range res.Tabs {
				sel := " "
				if t.Selected {
					sel = "*"
				}
				title := t.Title
				if title == "" {
					title = "(untitled)"
				}
				_, _ = fmt.Fprintf(tw, "%s\t%d\t%s\t%s\n", sel, t.Index, title, t.URL)
			}
			_ = tw.Flush()
			return nil
		},
	}
}

func newPageUseCmd(opts *rootOptions) *cobra.Command {
	var active bool
	var match string
	var focus bool

	cmd := &cobra.Command{
		Use:   "use [<index>]",
		Short: "Select a tab by 1-based index, --active, or --match",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := opts.projectDir()
			if err != nil {
				return err
			}
			req := browser.UseRequest{
				Active: active,
				Match:  match,
				Focus:  focus,
			}
			if len(args) == 1 {
				idx, convErr := strconv.Atoi(args[0])
				if convErr != nil || idx <= 0 {
					return fmt.Errorf("invalid tab index %q: expected positive integer", args[0])
				}
				req.Index = idx
			}
			if req.Index == 0 && !req.Active && req.Match == "" {
				return fmt.Errorf("specify a tab index, --active, or --match <pattern>")
			}

			client, _, err := browser.ConnectedClient(dir)
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()

			tab, err := client.Use(ctx, req)
			if err != nil {
				return err
			}
			if opts.jsonOut {
				return output.WriteJSON(cmd.OutOrStdout(), tab)
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Using tab [%d] %s (%s)\n", tab.Index, tab.Title, tab.URL)
			return nil
		},
	}

	cmd.Flags().BoolVar(&active, "active", false, "Select the currently active/visible tab")
	cmd.Flags().StringVar(&match, "match", "", "Select the first tab matching URL or title substring")
	cmd.Flags().BoolVar(&focus, "focus", false, "Bring the selected tab to front in Firefox")
	return cmd
}

func newPageEvalCmd(opts *rootOptions) *cobra.Command {
	var noAwait bool

	cmd := &cobra.Command{
		Use:   "eval <expression>",
		Short: "Evaluate JavaScript in the selected tab",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := opts.projectDir()
			if err != nil {
				return err
			}
			client, _, err := browser.ConnectedClient(dir)
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()

			res, err := client.Eval(ctx, browser.EvalRequest{
				Expression:   args[0],
				AwaitPromise: !noAwait,
			})
			if err != nil {
				return err
			}

			if opts.jsonOut {
				if err := output.WriteJSON(cmd.OutOrStdout(), res); err != nil {
					return err
				}
				if !res.OK {
					return &ExitError{Code: 1}
				}
				return nil
			}

			if !res.OK {
				msg := "JavaScript exception"
				if res.Exception != nil {
					msg = fmt.Sprintf("%s (line %d, col %d)", res.Exception.Text, res.Exception.LineNumber, res.Exception.ColumnNumber)
				}
				_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "error: %s\n", msg)
				return &ExitError{Code: 1}
			}
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), res.Formatted)
			return nil
		},
	}

	cmd.Flags().BoolVar(&noAwait, "no-await", false, "Do not await returned Promises")
	return cmd
}

func newPageConsoleCmd(opts *rootOptions) *cobra.Command {
	var errorsOnly bool
	var networkOnly bool
	var consoleOnly bool
	var limit int
	var clear bool
	var raw bool

	cmd := &cobra.Command{
		Use:   "console",
		Short: "Show buffered console logs and failed asset requests (4xx/5xx/fetch errors)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := opts.projectDir()
			if err != nil {
				return err
			}
			client, _, err := browser.ConnectedClient(dir)
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()

			res, err := client.Console(ctx, browser.ConsoleRequest{
				ErrorsOnly:  errorsOnly,
				NetworkOnly: networkOnly,
				ConsoleOnly: consoleOnly,
				Limit:       limit,
				Clear:       clear,
				Raw:         raw,
			})
			if err != nil {
				return err
			}

			if opts.jsonOut {
				return output.WriteJSON(cmd.OutOrStdout(), res)
			}

			out := cmd.OutOrStdout()
			if res.Count == 0 {
				_, _ = fmt.Fprintln(out, "No console or failed network entries buffered.")
				return nil
			}
			if res.Grouped {
				tw := output.NewTabWriter(out)
				for _, g := range res.Groups {
					times := ""
					if g.Count > 1 {
						times = fmt.Sprintf("  (x%d)", g.Count)
					}
					_, _ = fmt.Fprintf(tw, "%s\t[%s]\t%s%s\n", g.FirstSeen.Local().Format("15:04:05"), consoleTag(g.Kind, g.Level), g.Text, times)
					for _, r := range g.Related {
						_, _ = fmt.Fprintf(tw, "\t\t  related: %s\n", r)
					}
				}
				_ = tw.Flush()
				if res.Count != len(res.Groups) {
					_, _ = fmt.Fprintf(out, "%d entries grouped into %d problems (--raw to see all)\n", res.Count, len(res.Groups))
				}
				return nil
			}
			tw := output.NewTabWriter(out)
			for _, e := range res.Entries {
				_, _ = fmt.Fprintf(tw, "%s\t[%s]\t%s\n", e.Timestamp.Local().Format("15:04:05"), consoleTag(e.Kind, e.Level), e.Text)
			}
			_ = tw.Flush()
			return nil
		},
	}

	cmd.Flags().BoolVar(&errorsOnly, "errors", false, "Show only errors (console errors, uncaught exceptions, failed requests)")
	cmd.Flags().BoolVar(&networkOnly, "network", false, "Show only failed network/asset requests (4xx/5xx/fetch errors)")
	cmd.Flags().BoolVar(&consoleOnly, "console", false, "Show only JS console/exception entries")
	cmd.Flags().IntVar(&limit, "limit", 100, "Maximum number of recent entries to display (0 for all)")
	cmd.Flags().BoolVar(&clear, "clear", false, "Clear buffered entries for this tab after displaying")
	cmd.Flags().BoolVar(&raw, "raw", false, "Show every buffered entry instead of grouping duplicates of the same problem")
	return cmd
}

func printLoadErrors(out io.Writer, le browser.LoadErrors) {
	defer printPageState(out, le.State)
	defer func() {
		for _, f := range le.Findings {
			_, _ = fmt.Fprintf(out, "Probe: %s\n", f)
		}
	}()
	if le.ErrorCount == 0 {
		_, _ = fmt.Fprintf(out, "No errors during load (+%dms).\n", le.SettleMs)
		return
	}
	_, _ = fmt.Fprintf(out, "%d problem(s) during load (+%dms):\n", le.ErrorCount, le.SettleMs)
	for _, g := range le.Errors {
		times := ""
		if g.Count > 1 {
			times = fmt.Sprintf("  (x%d)", g.Count)
		}
		_, _ = fmt.Fprintf(out, "  [%s] %s%s\n", consoleTag(g.Kind, g.Level), g.Text, times)
		for _, r := range g.Related {
			_, _ = fmt.Fprintf(out, "      related: %s\n", r)
		}
	}
}

func printPageState(out io.Writer, st *browser.PageState) {
	if st == nil {
		return
	}
	_, _ = fmt.Fprintln(out, "Browser state for this page:")
	for _, kv := range st.LocalStorage {
		_, _ = fmt.Fprintf(out, "  localStorage   %s = %s\n", kv[0], kv[1])
	}
	for _, kv := range st.SessionStorage {
		_, _ = fmt.Fprintf(out, "  sessionStorage %s = %s\n", kv[0], kv[1])
	}
	for _, sw := range st.ServiceWorkers {
		_, _ = fmt.Fprintf(out, "  service worker %s\n", sw)
	}
	for _, c := range st.Caches {
		_, _ = fmt.Fprintf(out, "  cache          %s\n", c)
	}
}

func consoleTag(kind, level string) string {
	tag := strings.ToUpper(level)
	if kind == "network_http" || kind == "network_error" {
		tag = "NET:" + tag
	}
	return tag
}

func newPageViewportCmd(opts *rootOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "viewport <width>x<height> | reset",
		Short: "Resize the selected tab's viewport (e.g. 900x800 for a narrow laptop window)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var w, h int
			if args[0] != "reset" {
				parts := strings.Split(strings.ToLower(args[0]), "x")
				if len(parts) != 2 {
					return fmt.Errorf("expected <width>x<height>, e.g. 900x800, or 'reset'")
				}
				var werr, herr error
				w, werr = strconv.Atoi(parts[0])
				h, herr = strconv.Atoi(parts[1])
				if werr != nil || herr != nil || w <= 0 || h <= 0 {
					return fmt.Errorf("expected <width>x<height>, e.g. 900x800, or 'reset'")
				}
			}
			dir, err := opts.projectDir()
			if err != nil {
				return err
			}
			client, _, err := browser.ConnectedClient(dir)
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			if err := client.Viewport(ctx, browser.ViewportRequest{Width: w, Height: h}); err != nil {
				return err
			}
			if opts.jsonOut {
				return output.WriteJSON(cmd.OutOrStdout(), map[string]int{"width": w, "height": h})
			}
			if w == 0 {
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), "Viewport reset to the window size.")
			} else {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Viewport set to %dx%d.\n", w, h)
			}
			return nil
		},
	}
}

func newPageProbeCmd(opts *rootOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "probe",
		Short: "Describe the page as text: covered or disabled controls, large overlays, canvas colours",
		Long: "Checks what a click on each visible control would hit, lists fixed/absolute elements covering\n" +
			"most of the viewport, and samples canvas pixels. For bugs that produce no console error.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := opts.projectDir()
			if err != nil {
				return err
			}
			client, _, err := browser.ConnectedClient(dir)
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			res, err := client.Probe(ctx, browser.ProbeRequest{})
			if err != nil {
				return err
			}
			if opts.jsonOut {
				return output.WriteJSON(cmd.OutOrStdout(), res)
			}
			out := cmd.OutOrStdout()
			_, _ = fmt.Fprintf(out, "Viewport %s, %d visible controls checked.\n", res.Viewport, res.InteractiveChecked)
			if len(res.Findings) == 0 {
				_, _ = fmt.Fprintln(out, "Nothing unusual: no covered or disabled controls, no large overlays, no canvases.")
			}
			for _, f := range res.Findings {
				_, _ = fmt.Fprintf(out, "- %s\n", f)
			}
			return nil
		},
	}
}

func newPageOpenCmd(opts *rootOptions) *cobra.Command {
	var here bool
	var wait string
	var settle int

	cmd := &cobra.Command{
		Use:   "open <url>",
		Short: "Open a dev URL in a new tab (or the selected tab with --here) and select it",
		Long: "Open a URL in the attached Firefox and select that tab.\n\n" +
			"Only URLs allowed by contexts.browser.eval_allow can be opened (local dev origins by default).",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := opts.projectDir()
			if err != nil {
				return err
			}
			client, _, err := browser.ConnectedClient(dir)
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()

			res, err := client.Open(ctx, browser.OpenRequest{URL: args[0], Here: here, Wait: wait, SettleMs: settle})
			if err != nil {
				return err
			}
			if opts.jsonOut {
				return output.WriteJSON(cmd.OutOrStdout(), res)
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Opened %s\n", res.URL)
			printLoadErrors(cmd.OutOrStdout(), res.LoadErrors)
			return nil
		},
	}

	cmd.Flags().BoolVar(&here, "here", false, "Navigate the selected tab instead of opening a new one")
	cmd.Flags().IntVar(&settle, "settle-ms", 0, "Keep collecting errors this long after load (default 500, -1 to skip)")
	cmd.Flags().StringVar(&wait, "wait", "complete", "Wait readiness state: none, interactive, or complete")
	return cmd
}

func newPageReloadCmd(opts *rootOptions) *cobra.Command {
	var ignoreCache bool
	var wait string
	var clearConsole bool
	var settle int

	cmd := &cobra.Command{
		Use:   "reload",
		Short: "Reload the selected tab",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := opts.projectDir()
			if err != nil {
				return err
			}
			client, _, err := browser.ConnectedClient(dir)
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()

			res, err := client.Reload(ctx, browser.ReloadRequest{
				IgnoreCache:  ignoreCache,
				Wait:         wait,
				ClearConsole: clearConsole,
				SettleMs:     settle,
			})
			if err != nil {
				return err
			}
			if opts.jsonOut {
				return output.WriteJSON(cmd.OutOrStdout(), res)
			}
			if res.URL != "" {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Reloaded %s\n", res.URL)
			} else {
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), "Reloaded selected tab.")
			}
			printLoadErrors(cmd.OutOrStdout(), res.LoadErrors)
			return nil
		},
	}

	cmd.Flags().BoolVar(&ignoreCache, "ignore-cache", false, "Hard reload bypassing browser cache")
	cmd.Flags().StringVar(&wait, "wait", "complete", "Wait readiness state: none, interactive, or complete")
	cmd.Flags().BoolVar(&clearConsole, "clear-console", false, "Clear buffered console entries before reloading")
	cmd.Flags().IntVar(&settle, "settle-ms", 0, "Keep collecting errors this long after load (default 500, -1 to skip)")
	return cmd
}

type screenshotFileResult struct {
	Context string `json:"context"`
	Path    string `json:"path"`
	Bytes   int    `json:"bytes"`
}

func newPageScreenshotCmd(opts *rootOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "screenshot [file]",
		Short: "Capture a PNG screenshot of the selected tab",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := opts.projectDir()
			if err != nil {
				return err
			}
			client, _, err := browser.ConnectedClient(dir)
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()

			pngBytes, ctxID, err := client.Screenshot(ctx, "")
			if err != nil {
				return err
			}

			outPath := ""
			if len(args) == 1 {
				outPath = args[0]
				if !filepath.IsAbs(outPath) {
					outPath = filepath.Join(dir, outPath)
				}
			} else {
				outPath = filepath.Join(dir, fmt.Sprintf("clilk-screenshot-%s.png", time.Now().Format("20060102-150405")))
			}

			if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
				return fmt.Errorf("create screenshot dir: %w", err)
			}
			if err := os.WriteFile(outPath, pngBytes, 0o644); err != nil {
				return fmt.Errorf("write screenshot %s: %w", outPath, err)
			}

			res := screenshotFileResult{
				Context: ctxID,
				Path:    outPath,
				Bytes:   len(pngBytes),
			}
			if opts.jsonOut {
				return output.WriteJSON(cmd.OutOrStdout(), res)
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Saved screenshot (%d bytes) → %s\n", res.Bytes, res.Path)
			return nil
		},
	}
}

func newPageTitleCmd(opts *rootOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "title",
		Short: "Print the title and URL of the selected tab",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := opts.projectDir()
			if err != nil {
				return err
			}
			client, _, err := browser.ConnectedClient(dir)
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()

			res, err := client.Title(ctx)
			if err != nil {
				return err
			}
			if opts.jsonOut {
				return output.WriteJSON(cmd.OutOrStdout(), res)
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s (%s)\n", res.Title, res.URL)
			return nil
		},
	}
}

func newPageDiffCmd(opts *rootOptions) *cobra.Command {
	var outPath string
	var saveAfter string
	var threshold int
	var saveBaseline bool
	var failOnDiff bool

	cmd := &cobra.Command{
		Use:   "diff [before.png] [after.png]",
		Short: "Visually diff two PNG screenshots or compare the live Firefox tab against a baseline",
		Args:  cobra.MaximumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := opts.projectDir()
			if err != nil {
				return err
			}

			resolvePath := func(p string) string {
				if filepath.IsAbs(p) {
					return p
				}
				return filepath.Join(dir, p)
			}

			captureLive := func() ([]byte, error) {
				client, _, err := browser.ConnectedClient(dir)
				if err != nil {
					return nil, err
				}
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				defer cancel()
				pngBytes, _, err := client.Screenshot(ctx, "")
				return pngBytes, err
			}

			if saveBaseline {
				pngBytes, err := captureLive()
				if err != nil {
					return err
				}
				bPath := browser.BaselinePath(dir)
				if len(args) == 1 {
					bPath = resolvePath(args[0])
				}
				if err := os.MkdirAll(filepath.Dir(bPath), 0o755); err != nil {
					return err
				}
				if err := os.WriteFile(bPath, pngBytes, 0o644); err != nil {
					return err
				}
				res := screenshotFileResult{Path: bPath, Bytes: len(pngBytes)}
				if opts.jsonOut {
					return output.WriteJSON(cmd.OutOrStdout(), res)
				}
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Saved baseline (%d bytes) → %s\n", res.Bytes, res.Path)
				return nil
			}

			var beforePath, afterPath string
			var beforeBytes, afterBytes []byte

			switch len(args) {
			case 0:
				beforePath = browser.BaselinePath(dir)
				beforeBytes, err = os.ReadFile(beforePath)
				if err != nil {
					return fmt.Errorf("read baseline %s: %w (run 'clilk page diff --save-baseline' first)", beforePath, err)
				}
				afterBytes, err = captureLive()
				if err != nil {
					return err
				}
			case 1:
				beforePath = resolvePath(args[0])
				beforeBytes, err = os.ReadFile(beforePath)
				if err != nil {
					return fmt.Errorf("read before PNG %s: %w", beforePath, err)
				}
				afterBytes, err = captureLive()
				if err != nil {
					return err
				}
			case 2:
				beforePath = resolvePath(args[0])
				afterPath = resolvePath(args[1])
				beforeBytes, err = os.ReadFile(beforePath)
				if err != nil {
					return fmt.Errorf("read before PNG %s: %w", beforePath, err)
				}
				afterBytes, err = os.ReadFile(afterPath)
				if err != nil {
					return fmt.Errorf("read after PNG %s: %w", afterPath, err)
				}
			}

			if saveAfter != "" {
				ap := resolvePath(saveAfter)
				if err := os.MkdirAll(filepath.Dir(ap), 0o755); err != nil {
					return err
				}
				if err := os.WriteFile(ap, afterBytes, 0o644); err != nil {
					return err
				}
				afterPath = ap
			}

			res, diffPNG, err := browser.DiffPNG(beforeBytes, afterBytes, browser.DiffOptions{
				Threshold:     threshold,
				GenerateImage: outPath != "",
			})
			if err != nil {
				return err
			}
			res.BeforePath = beforePath
			res.AfterPath = afterPath

			if outPath != "" && len(diffPNG) > 0 {
				dp := resolvePath(outPath)
				if err := os.MkdirAll(filepath.Dir(dp), 0o755); err != nil {
					return err
				}
				if err := os.WriteFile(dp, diffPNG, 0o644); err != nil {
					return err
				}
				res.DiffImagePath = dp
			}

			if opts.jsonOut {
				if err := output.WriteJSON(cmd.OutOrStdout(), res); err != nil {
					return err
				}
			} else {
				out := cmd.OutOrStdout()
				if res.Identical {
					_, _ = fmt.Fprintf(out, "IDENTICAL (0/%d px changed, threshold=%d, %.1fms)\n",
						res.TotalPixels, res.Threshold, res.DurationMs)
				} else {
					bboxStr := ""
					if res.BoundingBox != nil {
						bboxStr = fmt.Sprintf(", bbox=(x=%d,y=%d,w=%d,h=%d)",
							res.BoundingBox.X, res.BoundingBox.Y, res.BoundingBox.Width, res.BoundingBox.Height)
					}
					_, _ = fmt.Fprintf(out, "DIFF %.3f%% changed (%d/%d px%s, threshold=%d, %.1fms)\n",
						res.ChangedPercent, res.ChangedPixels, res.TotalPixels, bboxStr, res.Threshold, res.DurationMs)
				}
				if res.DiffImagePath != "" {
					_, _ = fmt.Fprintf(out, "Diff image → %s\n", res.DiffImagePath)
				}
			}

			if failOnDiff && !res.Identical {
				return &ExitError{Code: 1}
			}
			return nil
		},
	}

	cmd.Flags().StringVarP(&outPath, "out", "o", "", "Write highlighted visual diff PNG to this path")
	cmd.Flags().StringVar(&saveAfter, "save-after", "", "Also save the captured live screenshot to this path")
	cmd.Flags().IntVar(&threshold, "threshold", browser.DefaultDiffThreshold, "Per-channel pixel tolerance (0-255)")
	cmd.Flags().BoolVar(&saveBaseline, "save-baseline", false, "Capture live Firefox tab as baseline (.clilk/baseline.png or [file])")
	cmd.Flags().BoolVar(&failOnDiff, "fail-on-diff", false, "Exit with code 1 if images differ")
	return cmd
}
