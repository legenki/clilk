# CLILK — Command-Line Interface Linking Kit

Lightweight Go CLI for declarative linking of project assets, models, environment profiles, and live Firefox browser contexts.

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

# Cleanly ends only the BiDi session — leaves Firefox open
clilk ctx detach browser
```

## Safety Guarantees

- `profile apply` never silently overwrites real files or directories (with `--force`, existing real paths are moved to a timestamped `.clilk-backup-*` path with an explicit warning).
- `profile unlink` only removes symlinks recorded in `.clilk/state.json` whose target still matches.
- Managed symlinks, `.clilk/`, and `clilk.local.yaml` are automatically kept in `.git/info/exclude` (never modifying project `.gitignore`).
- `ctx detach browser` calls `session.end` (never `browser.close`), leaving Firefox running.
- `doctor` checks config & `${VAR}` resolution, broken/drifted symlinks, `.git/info/exclude` sync, stale browser bridge sockets, Vite `server.fs.allow`, and Docker symlink escapes.

## Roadmap

- **Phase 1 (implemented):** Declarative profiles, safe `apply`/`unlink`, portable `${VAR}` + `clilk.local.yaml` + `~/.config/clilk/vars.yaml`, `.git/info/exclude`, `doctor [--fix]`, `--json`.
- **Phase 2 (implemented):** Firefox WebDriver BiDi background bridge (`clilk ctx attach/detach/list`, `clilk page tabs|use|eval|console|reload|screenshot|title`).
- **Phase 3 (planned):** `clilk mcp` stdio server for external AI agents + optional lightweight `clilk ask`.
