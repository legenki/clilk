# CLILK — Command-Line Interface Linking Kit

Lightweight Go CLI for declarative linking of project assets, models, environment profiles, live Firefox browser contexts, and AI agents (via MCP or `clilk ask`).

## Quickstart

### Phase 1 — Filesystem Profiles & Diagnostics

```bash
# Build
go build -o ./bin/clilk ./cmd/clilk

# Initialize clilk.yaml (and optional machine-local vars in clilk.local.yaml)
clilk init --var SHARED_FONTS=~/Creative/Shared/Fonts

# Add declarative links (arrow -> or → is optional)
clilk add assets/fonts '->' '${SHARED_FONTS}' --profile sketch
clilk add assets/images ~/Creative/Shared/Images --profile sketch

# Preview and apply a profile
clilk profile apply sketch --dry-run
clilk profile apply sketch

# Inspect state & run diagnostics (all commands support --json)
clilk status
clilk status --json
clilk doctor
clilk doctor --fix

# Safely unlink managed symlinks
clilk profile unlink sketch
```

### Phase 2 — Live Firefox Context (WebDriver BiDi)

Start Firefox with remote debugging enabled (no `geckodriver` needed):

```bash
# macOS
/Applications/Firefox.app/Contents/MacOS/firefox --remote-debugging-port=9222
# or let CLILK launch it:
clilk ctx attach browser --launch
```

Attach CLILK's lightweight background bridge (buffers `console.*`, JS exceptions, and 4xx/5xx/failed asset requests over a local Unix socket):

```bash
clilk ctx attach browser [--port 9222] [--match "localhost:5173"]
clilk ctx list

clilk page tabs
clilk page use 2
clilk page use --active
clilk page use --match "localhost:5173" [--focus]

clilk page title
clilk page eval "redraw()"
clilk page console [--errors] [--network] [--clear]
clilk page reload [--ignore-cache] [--clear-console]
clilk page screenshot [file.png]

# Visual pixel diff (live tab vs baseline or two PNGs offline)
clilk page diff --save-baseline
clilk page diff -o diff.png [--threshold 8] [--fail-on-diff]
clilk page diff before.png after.png -o diff.png --json

# Cleanly ends only the BiDi session — leaves Firefox open
clilk ctx detach browser
```

### DevTap — Supervised Dev Server & Log Ring Buffer (`clilk devtap` / `clilk proc`)

Keep a warm background supervisor around your local dev server (Vite, Go, Python, ML inference) with clean process-group teardown (no orphan child processes), restart-generation log filtering, and fail-fast `wait-port`:

```bash
# Start a supervised dev server and wait until its port is ready
clilk devtap up --port 5173 --wait -- npm run dev
# (or configure contexts.proc in clilk.yaml and run `clilk devtap up --wait`)

clilk devtap status
clilk devtap logs --errors --since-restart
clilk devtap restart --wait
clilk devtap wait-port 5173 --timeout 15s
clilk devtap down
```

### Phase 3 — MCP Server & Lightweight `clilk ask`

#### 1. Expose CLILK to external AI agents (`clilk mcp`)

`clilk mcp` runs a pure stdio JSON-RPC 2.0 MCP server exposing 10 `linked_*` tools (`linked_status`, `linked_apply`, `linked_unlink`, `linked_doctor`, `linked_page_tabs`, `linked_page_use`, `linked_page_eval`, `linked_page_console`, `linked_page_reload`, `linked_page_screenshot` returning native MCP PNG image blocks):

```bash
# Print a ready-to-paste MCP client JSON snippet for the current project
clilk mcp --print-config

# Run directly over stdio
clilk mcp -C /path/to/project
```

#### 2. Quick terminal queries (`clilk ask`) — keyless local CLIs & API providers

Use signed-in/on-device local CLIs **without any API key** (`agy`, `claude`, `fm`), or OpenAI-compatible HTTP APIs (`grok`, `local` / Ollama, `openai`):

```bash
# Direct shorthand — no API key needed for agy, claude, or Apple fm!
clilk ask agy "проверь консоль и скажи, какие ассеты не загрузились"
clilk ask claude "разбери ошибки на странице"
clilk ask fm "кратко опиши статус проекта"
clilk ask grok "объясни предупреждения doctor"

# Interactive session with CLILK context (no prompt needed in a TTY)
clilk ask agy
clilk ask claude
clilk ask fm

# Piped stdin works too
clilk page console --errors | clilk ask fm

# Or attach a default provider once, then omit the provider name
clilk ctx attach agent agy
clilk ask "что не так с профилями?"

# Give claude live access to CLILK's 10 MCP tools
clilk ask claude "перезагрузи вкладку и проверь 404" --with-tools

clilk ctx detach agent
```

## Safety Guarantees

- `profile apply` never silently overwrites real files or directories (with `--force`, existing real paths are moved to a timestamped `.clilk-backup-*` path with an explicit warning).
- `profile unlink` only removes symlinks recorded in `.clilk/state.json` whose target still matches.
- Managed symlinks, `.clilk/`, and `clilk.local.yaml` are automatically kept in `.git/info/exclude` (never modifying project `.gitignore`).
- `ctx detach browser` calls `session.end` (never `browser.close`), leaving Firefox running.
- `ctx attach agent` never writes raw API keys to disk (stores only env var name); `clilk ask` is strictly read-only.
- `doctor` checks config & `${VAR}` resolution, broken/drifted symlinks, `.git/info/exclude` sync, stale browser bridge sockets, Vite `server.fs.allow`, and Docker symlink escapes.

## Roadmap

- **Phase 1 (implemented):** Declarative profiles, safe `apply`/`unlink`, portable `${VAR}` + `clilk.local.yaml` + `~/.config/clilk/vars.yaml`, `.git/info/exclude`, `doctor [--fix]`, `--json`.
- **Phase 2 (implemented):** Firefox WebDriver BiDi background bridge (`clilk ctx attach/detach/list`, `clilk page tabs|use|eval|console|reload|screenshot|title`).
- **Phase 3 (implemented):** `clilk mcp` stdio server for external AI agents + lightweight `clilk ask` & `clilk ctx attach/detach agent`.
