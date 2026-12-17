# CLILK

**Let your AI agent see and check what you see: your dev server's logs, your Firefox tab's errors, pixels and state.** Plus safe, declarative symlinks for assets and models shared between projects.

One Go binary. Works from the terminal (every command has `--json`) and as an MCP server for Claude Code, Cursor, Grok or any other MCP client.

```bash
clilk devtap up --port 5173 --wait -- npm run dev     # supervised dev server with a log buffer
clilk ctx attach browser --launch                     # Firefox with a dedicated dev profile
clilk page open http://localhost:5173                 # opens the page and reports load errors
clilk page eval "redraw()"
clilk page screenshot shot.png
```

## What it is good for — and what it is not

We measured it (see [Benchmarks](#benchmarks)). With a strong model and a bug whose cause is in the code, an agent with plain Bash finds and fixes it **in fewer tool calls** than the same agent with CLILK or Mozilla's `firefox-devtools-mcp`: it reads the source, and browser tools mostly add confirmation steps. CLILK does not make diagnosis faster. What it adds:

- **Verification.** The agent can reload the page it just changed and see that the error is gone, the button is clickable, the canvas shows the right pixels — instead of claiming success from reading code. In our benchmark CLILK needed fewer calls and tokens than `firefox-devtools-mcp` for the same results.
- **Your browser, not a fresh one.** CLILK attaches to the Firefox you develop in, so state that lives outside the code — a localStorage feature flag, a service worker, a session — is visible to the agent.
- **Long-running processes.** A backgrounded `npm run dev` dies, its output scrolls away, and nobody knows when the port is ready. `clilk devtap` supervises the process group, keeps a log ring buffer per restart and waits for the port, failing fast if the process crashes.
- **Firefox.** Most agent browser tooling is Chrome-first. CLILK speaks WebDriver BiDi to Firefox, buffers `console.*`, exceptions and failed requests from the moment you attach, and groups duplicates into one item per problem.
- **Symlinks without sharp edges.** `ln -sfn` silently nests a link inside an existing directory, `find -type l -delete` removes links you repointed by hand, and an unset `$VAR` produces a link to `/kimi`. `clilk profile apply/unlink` plans everything first, refuses to overwrite real files and only ever removes links it created.

## Install

```bash
go install github.com/legenki/clilk/cmd/clilk@latest
# or from a checkout
go build -o ./bin/clilk ./cmd/clilk
```

Requires Go 1.24+. Firefox is needed only for the `page` commands; no geckodriver.

## Use it from an AI agent (MCP)

```bash
clilk mcp --print-config        # ready-to-paste JSON for your MCP client
```

| Tool | What it does |
|---|---|
| `linked_proc_status` | Is the dev server up, which PID, which port, which restart generation |
| `linked_proc_logs` | Buffered stdout/stderr; with `errors_only`, each traceback or stack trace folded into one problem (exception, project frames) |
| `linked_proc_restart` | Clean process-group restart, optionally waiting for the port |
| `linked_page_open` | Open a dev URL in a new tab (or the selected one), select it, and return the errors from the load |
| `linked_page_tabs` / `linked_page_use` | List Firefox tabs, select one by index, active tab or URL match |
| `linked_page_console` | Console logs, JS exceptions and failed requests for the selected tab, grouped by problem (a 404 and Firefox's own warning about the same URL become one item) |
| `linked_page_eval` | Evaluate JS in the selected tab (dev origins only, see Security) |
| `linked_page_reload` | Reload (cache bypassed) and return the errors from the reload |
| `linked_page_probe` | The page as text, for bugs without errors: covered or disabled controls, large overlays, canvas colours |
| `linked_page_viewport` | Resize the selected tab's viewport (`width`, `height`) or `reset` it to the window size (dev origins only) |
| `linked_page_screenshot` | PNG returned as an MCP image block (dev origins only) |
| `linked_page_diff` | Pixel diff of the live tab against a baseline, with bounding box |
| `linked_status` | Project root, active profiles, link states, attached contexts |
| `linked_apply` / `linked_unlink` | Apply or safely remove a symlink profile (supports `dry_run`) |
| `linked_doctor` | Diagnostics, optionally with safe auto-fixes |

A typical agent loop is *edit → `linked_page_reload` (returns the new errors) → `linked_page_screenshot` or `linked_page_eval` to check the result → `linked_proc_logs` if the server misbehaves*, without ever starting a new browser.

## Dev server: `clilk devtap`

```bash
clilk devtap up --port 5173 --wait -- npm run dev
# or configure contexts.proc in clilk.yaml and run: clilk devtap up --wait
clilk devtap status
clilk devtap logs --errors --since-restart   # one item per traceback/stack: exception + project frames
clilk devtap restart --wait
clilk devtap wait-port 5173 --timeout 15s
clilk devtap down                    # kills the whole process group, no orphans
```

`clilk proc` is the same command under its original name.

## Firefox: `clilk page`

```bash
clilk ctx attach browser --launch    # starts Firefox with a dedicated dev profile
# or attach to one you started yourself:
#   firefox -profile ~/.local/share/clilk/firefox-profile -no-remote -new-instance --remote-debugging-port=9222
clilk ctx attach browser --match "localhost:5173"

clilk page open http://localhost:5173 [--here]   # new tab (or the selected one); prints errors from the load

clilk page tabs
clilk page use --match "localhost:5173" [--focus]
clilk page title
clilk page console [--errors] [--network] [--console] [--clear] [--raw]   # one line per problem; --raw for every entry
clilk page eval "redraw()"
clilk page reload [--ignore-cache] [--clear-console]      # prints errors from the reload
clilk page probe                     # covered/disabled controls, overlays, canvas colours, as text
clilk page viewport 900x800          # resize viewport (or 'reset' to restore window size)
clilk page screenshot [file.png]

clilk page diff --save-baseline
clilk page diff -o diff.png [--threshold 8] [--fail-on-diff]
clilk page diff before.png after.png -o diff.png --json   # offline, no browser needed

clilk ctx detach browser             # ends the BiDi session, leaves Firefox open
```

`page open` and `page reload` also report browser state that changes behaviour without being in the code: localStorage and sessionStorage keys (values of keys that look secret are hidden), service workers and caches.

While attached, the bridge disables the browser cache for its session, like DevTools' "Disable cache": in a dev loop files change under the same URLs, and a stale page sends agents chasing ghosts. Set `contexts.browser.cache: default` to keep normal caching. `page open` and `page reload` wait for the load plus 500 ms (`--settle-ms`) and report the errors from that window.

## Linked assets: `clilk profile`

```bash
clilk init --var SHARED_FONTS=~/Creative/Shared/Fonts   # machine-local vars go to clilk.local.yaml
clilk add assets/fonts '${SHARED_FONTS}' --profile sketch
clilk add models/kimi '${MODELS_DIR}/kimi-latest' --profile local-gpu

clilk profile apply sketch --dry-run
clilk profile apply sketch
clilk profile unlink sketch
clilk status
clilk doctor [--fix]
```

```yaml
# clilk.yaml — committed; paths with ${VARS} stay portable across machines
version: 1
profiles:
  sketch:
    assets/fonts: ${SHARED_FONTS}
    assets/images: ~/Creative/Shared/Images
contexts:
  browser:
    port: 9222
    eval_allow: [localhost, 127.0.0.1, "*.test"]   # optional, see Security
  proc:
    command: npm run dev
    port: 5173
```

Keys are paths inside the project (they become symlinks); values are where they point.

- `apply` validates and plans every link before touching disk. Existing real files or directories are never overwritten; with `--force` they are moved to a timestamped `.clilk-backup-*` path.
- `unlink` removes only links recorded in `.clilk/state.json` whose target still matches.
- Managed links, `.clilk/` and `clilk.local.yaml` are kept in `.git/info/exclude`; your `.gitignore` is never modified.
- `doctor` checks config and `${VAR}` resolution, broken or drifted links, `.git/info/exclude`, stale bridge sockets, Vite `server.fs.allow` (Vite refuses to serve files behind symlinks outside the root) and symlinks that escape a Docker build context.

## Security

CLILK hands a real browser and a real shell process to whatever drives it, often an AI agent. The defaults are meant to keep that blast radius small:

- **Dedicated Firefox profile.** `--launch` starts Firefox with `~/.local/share/clilk/firefox-profile`, not your everyday profile. While the debugging port is open, any local process can drive that browser, so it should not be the one signed in to your mail or bank. Use `--firefox-profile default` (or `contexts.browser.profile: default`) only if you accept that.
- **Page actions only on dev origins.** `page eval`, `page console`, `page reload`, `page probe`, `page viewport`, `page screenshot`, `page diff` and `page open` refuse tabs whose current URL is outside `contexts.browser.eval_allow`. The default is `localhost`, `127.0.0.1`, `::1`, `0.0.0.0`, `*.localhost`, `*.test`, `about:blank`, and `file:` URLs inside the project directory. `page open` uses the same list, so an agent cannot point the browser at arbitrary sites either. Add LAN hosts, staging domains, or explicit `"file:"` if needed (`192.168.1.20:5173`, `*.staging.example.com`); `"*"` turns the guard off. The URL is checked on every call, so a tab that navigated away from your dev server stops being reachable. Eval is arbitrary JavaScript — the allowlist limits *where* it runs, not *what* it does.
- Firefox's own pages (`about:home`, `about:newtab`) cannot be scripted over WebDriver BiDi at all; CLILK says so and points to `page open`.
- `page tabs` still lists the URLs and titles of all open tabs.
- The bridge listens on a Unix socket with mode `0600`. `ctx detach browser` calls `session.end`, never `browser.close`.
- `ctx attach agent` stores only the name of the API-key environment variable, never the key.

## Experimental: `clilk ask`

A thin wrapper that runs a local agent CLI (`agy`, `claude`, Apple `fm`) or an OpenAI-compatible API (`grok`, `local`/Ollama, `openai`) with a compact CLILK snapshot in the prompt. Handy for one-off questions; if your agent already speaks MCP, prefer `clilk mcp`.

```bash
clilk page console --errors | clilk ask fm
clilk ask claude "why do fonts 404 after reload?" --with-tools
```

For API providers `--with-tools` exposes a small tool loop (status, doctor, tabs, console, eval — eval still subject to `eval_allow`). For `claude` it passes CLILK's MCP server, and Claude Code's own permission settings decide which tools may run.

## When not to use CLILK

- One throwaway symlink: `ln -s` is fine.
- Multi-step E2E or auth test suites: use Playwright.
- Chrome-only workflows: Chrome DevTools MCP is the more natural fit.
- Firefox automation where you don't need dev-server supervision or linked assets: compare with Mozilla's `firefox-devtools-mcp`.

## Benchmarks

`benchmarks/` contains a reproducible 10-task suite (`python3 benchmarks/run_bench.py`, macOS + Firefox). The results that matter most are the safety cases — see [benchmarks/REPORT.md](benchmarks/REPORT.md) for what was measured and against which baseline.

`benchmarks/agent/` runs the same Claude Code agent (Sonnet) with Bash only, with Mozilla's `firefox-devtools-mcp`, and with `clilk mcp`.

**v2, fix and verify** — 6 tasks × 3 conditions × 5 runs = 90 runs. The agent edits the project; afterwards the harness opens the page in Firefox and runs the scenario's checks itself (the agent's claim is not used). Tasks: a 113-file storefront where one product price is a string, a feature flag that lives in the user's browser, a canvas sketch whose layers draw in the wrong order (no console error), a click swallowed by an invisible overlay, a JSON shape mismatch, a script that runs before the DOM.

| | Bash only | + firefox-devtools-mcp | + clilk |
|---|---:|---:|---:|
| Fixed, verified in the browser | 30/30 | 30/30 | 30/30 |
| Median tool calls | 5 | 9.5 | 7 |
| Median tokens | 77k | 134k | 115k |
| Median wall time | 11.1 s | 14.4 s | 13.1 s |
| Total cost of 30 runs | $1.95 | $2.45 | $2.20 |

What this says:

- **Every condition fixed every bug.** For a strong model on bugs whose cause is in the code, a browser is not needed to succeed, and plain Bash is the cheapest way there.
- **When the agent does need a browser, it improvises one.** In the overlay task the Bash agent launched a headless browser from the shell in 5 of 5 runs and ended up costing more than CLILK (130k vs 113k tokens, 7 vs 6 calls).
- **CLILK vs `firefox-devtools-mcp`:** fewer calls (7 vs 9.5), about 14% fewer tokens, faster in 5 of 6 tasks. Both reached the same results.
- Making `page open`/`reload` return load errors cut separate console calls from 0.67 to 0.03 per run.

Limits (Claude runs): one model, 5 runs per cell, small and medium projects; the user's Claude Code plugins were active (same for all conditions). Per-run data: `benchmarks/agent/results-v2/`, report: `REPORT-v2.md`. An earlier diagnose-only suite (v1) showed the same pattern.

**Small on-device model (Apple `fm`)** — no tool calling and a ~4k-token context, so the harness hands it one prompt with a 7000-character evidence budget (`fm_bench.py`, 9 scenarios × 3 conditions × 5 runs). We ran it four times while improving what CLILK reports (540 answers):

| What `fm` sees | Run 1 | Run 2 | Run 3 | Run 4 (current) |
|---|---:|---:|---:|---:|
| Project files only | 5/45 | 5/45 | 6/45 | 4/45 |
| CLILK runtime evidence only (load errors, devtap problems, page state, page probe, doctor) | 17/45 | 15/45 | 17/45 | 20/45 |
| Runtime evidence + project files | 26/45 | 26/45 | 25/45 | **29/45** |

For a small model, runtime evidence is what makes the diagnosis possible: the 113-file storefront (0/5 from files — only 17 files fit — vs 5/5 with evidence that names `toFixed`), a dangling symlink (0/5 → 4–5/5 via `doctor`), a missing env var (2–4/5 → 5/5 combined). Folding tracebacks into problems cut the combined prompt by 43% at the same accuracy — but only after keeping the source line under each project frame: without `with open(os.environ["APP_CONFIG"])` the env-var scenario fell from 5/5 to 1/5 (run 2). Where there is no error to report, `page probe` (run 4) closed one gap: the click-swallowing overlay went from 0–1/5 to 5/5, because the probe names the layer that a click at the button's centre hits (two of the five answers still misstate its pointer-events). The canvas sketch stayed at 0/15: "the canvas shows a single colour" restates the symptom, and the model does not get from there to the reversed layer sort. Reporting the localStorage feature flag (run 3) did not get `fm` to connect it to the bug (≤2/5). With 5 runs per cell, differences of one or two are noise. Run changes: 2 folded tracebacks (without source lines), 3 kept the source lines and added page state, 4 added `page probe`. The combined prompt shrank from 3,237 to about 1,900 characters. Data: `results-fm-v1/` … `results-fm-v3/`, `results-fm/`.

**Held-out check: real bugs from another project.** The scenarios above were written by the same person who built the features, so they can flatter them. As a check, four bugs that the `notagen` project actually shipped and fixed were rebuilt at their buggy commits on the real stack (Vite + React + TSX; code read from a local checkout, not stored here — see `scenarios-real/`). Product features were frozen before running them. One (a localhost/IPv6 proxy bug) did not reproduce on the test machine and was skipped. `fm`, 5 runs each, strict grading (the answer must name the cause, not restate the symptom or the error text):

| What `fm` sees | React duplicate keys | Objects as React children | Fixed badge under the tab bar | Total |
|---|---:|---:|---:|---:|
| Project files only | 0/5 | 0/5 | 2/5 | 2/15 |
| CLILK runtime evidence only | 0/5 | 0/5 | 1/5 | 1/15 |
| Runtime evidence + files | 5/5 | 0/5 | 2/5 | 7/15 |

It generalizes less than the in-house scenarios suggested (47% vs 64% combined). Runtime evidence alone rarely leads the small model past restating the error, and React's own hint ("use an array instead") misled it on the objects-as-children bug every time. A first grading pass, which accepted restated symptoms, had scored 39/45 — the strict numbers are the ones to trust.

`validate_scenarios.py` proves each check fails on the planted bug and passes on a reference fix.

`scripts/live_smoke.py` is an end-to-end check against a real Firefox.

## License

MIT — see [LICENSE](LICENSE).
