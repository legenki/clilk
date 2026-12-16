# CLILK

**Keep your dev server and a Firefox tab warm, so you — or your AI agent — can see logs, console errors, failed asset requests and screenshots in one call.** Plus safe, declarative symlinks for assets and models shared between projects.

One Go binary. Works from the terminal (every command has `--json`) and as an MCP server for Claude Code, Cursor, Grok or any other MCP client.

```bash
clilk devtap up --port 5173 --wait -- npm run dev     # supervised dev server
clilk ctx attach browser --launch                     # dedicated Firefox profile
clilk page open http://localhost:5173
clilk page console --errors                           # JS errors + 404s since attach
clilk page eval "redraw()"
clilk page screenshot shot.png
```

## Why

- **Agents lose track of long-running processes.** A backgrounded `npm run dev` dies, its output scrolls away, and nobody knows when the port is ready. `clilk devtap` supervises the process group, keeps a log ring buffer per restart and waits for the port — failing fast if the process crashes.
- **Most agent browser tooling is Chrome-only and starts a fresh browser.** CLILK attaches to Firefox over WebDriver BiDi and keeps buffering `console.*`, uncaught exceptions and 4xx/5xx/failed requests from the moment you attach — including the ones a page reload would otherwise wipe.
- **`ln -s` has sharp edges.** `ln -sfn` silently nests a link inside an existing directory, `find -type l -delete` removes links you repointed by hand, and an unset `$VAR` produces a link to `/kimi`. `clilk profile apply/unlink` plans everything first, refuses to overwrite real files, backs them up only with `--force`, and only ever removes links it created.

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
| `linked_proc_logs` | Buffered stdout/stderr, optionally errors only or since the last restart |
| `linked_proc_restart` | Clean process-group restart, optionally waiting for the port |
| `linked_page_open` | Open a dev URL in a new tab (or the selected one) and select it |
| `linked_page_tabs` / `linked_page_use` | List Firefox tabs, select one by index, active tab or URL match |
| `linked_page_console` | Console logs, JS exceptions and failed requests for the selected tab, grouped by problem (a 404 and Firefox's own warning about the same URL become one item) |
| `linked_page_eval` | Evaluate JS in the selected tab (dev origins only, see Security) |
| `linked_page_reload` | Reload, optionally bypassing cache and clearing the console buffer |
| `linked_page_screenshot` | PNG returned as an MCP image block (dev origins only) |
| `linked_page_diff` | Pixel diff of the live tab against a baseline, with bounding box |
| `linked_status` | Project root, active profiles, link states, attached contexts |
| `linked_apply` / `linked_unlink` | Apply or safely remove a symlink profile (supports `dry_run`) |
| `linked_doctor` | Diagnostics, optionally with safe auto-fixes |

A typical agent loop is *edit → `linked_proc_logs` → `linked_page_reload` → `linked_page_console` → `linked_page_screenshot`* without ever starting a new browser.

## Dev server: `clilk devtap`

```bash
clilk devtap up --port 5173 --wait -- npm run dev
# or configure contexts.proc in clilk.yaml and run: clilk devtap up --wait
clilk devtap status
clilk devtap logs --errors --since-restart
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

clilk page open http://localhost:5173 [--here]   # new tab (or the selected one), then select it

clilk page tabs
clilk page use --match "localhost:5173" [--focus]
clilk page title
clilk page console [--errors] [--network] [--console] [--clear] [--raw]   # one line per problem; --raw for every entry
clilk page eval "redraw()"
clilk page reload [--ignore-cache] [--clear-console]
clilk page screenshot [file.png]

clilk page diff --save-baseline
clilk page diff -o diff.png [--threshold 8] [--fail-on-diff]
clilk page diff before.png after.png -o diff.png --json   # offline, no browser needed

clilk ctx detach browser             # ends the BiDi session, leaves Firefox open
```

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
- **Eval and screenshots only on dev origins.** `page eval`, `page screenshot`, `page diff` and `page open` refuse tabs whose current URL is outside `contexts.browser.eval_allow`. The default is `localhost`, `127.0.0.1`, `::1`, `0.0.0.0`, `*.localhost`, `*.test`, `file:` and `about:blank`. `page open` uses the same list, so an agent cannot point the browser at arbitrary sites either. Add LAN hosts or staging domains explicitly (`192.168.1.20:5173`, `*.staging.example.com`); `"*"` turns the guard off. The URL is checked on every call, so a tab that navigated away from your dev server stops being reachable. Eval is arbitrary JavaScript — the allowlist limits *where* it runs, not *what* it does.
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

`benchmarks/agent/` runs the same Claude Code agent with Bash only, with Mozilla's `firefox-devtools-mcp`, and with `clilk mcp`:

- **v1, diagnose:** five small seeded bugs; the agent names the root cause. Pilot result: all three conditions diagnose correctly and Bash needs the fewest tool calls, because the whole answer is in 2–9 small files. Browser tools add confirmation steps there, not speed.
- **v2, fix and verify** (default): six tasks where the agent must edit the project, and the harness then checks the page in Firefox itself — a 113-file storefront where the bug only shows at runtime, a feature flag that lives in the user's browser (localStorage), a canvas sketch that renders wrong without any console error, and three of the v1 bugs. `validate_scenarios.py` proves each check fails on the bug and passes on a reference fix.

See [benchmarks/agent/run.py](benchmarks/agent/run.py); reports land in `benchmarks/agent/REPORT-v2.md` (v2) and `REPORT.md` (v1).

`scripts/live_smoke.py` is an end-to-end check against a real Firefox.

## License

MIT — see [LICENSE](LICENSE).
