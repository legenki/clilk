# CLILK — Command-Line Interface Linking Kit

Lightweight Go CLI for declarative linking of project assets, models, environment profiles, and live contexts.

## Quickstart (Phase 1 — Filesystem Profiles & Diagnostics)

```bash
# Build
go build -o ./bin/clilk ./cmd/clilk

# Initialize clilk.yaml (and optional machine-local vars in clilk.local.yaml)
clilk init --var SHARED_FONTS=~/Creative/Shared/Fonts

# Add declarative links (arrow -> or → is optional)
clilk add assets/fonts -> '${SHARED_FONTS}' --profile sketch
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

## Safety Guarantees

- `profile apply` never silently overwrites real files or directories (with `--force`, existing real paths are moved to a timestamped `.clilk-backup-*` path with an explicit warning).
- `profile unlink` only removes symlinks recorded in `.clilk/state.json` whose target still matches.
- Managed symlinks, `.clilk/`, and `clilk.local.yaml` are automatically kept in `.git/info/exclude` (never modifying project `.gitignore`).
- `doctor` checks config & `${VAR}` resolution, broken/drifted symlinks, `.git/info/exclude` sync, Vite `server.fs.allow`, and Docker symlink escapes.

## Roadmap

- **Phase 1 (implemented):** Declarative profiles, safe `apply`/`unlink`, portable `${VAR}` + `clilk.local.yaml` + `~/.config/clilk/vars.yaml`, `.git/info/exclude`, `doctor [--fix]`, `--json`.
- **Phase 2 (planned):** Firefox WebDriver BiDi background bridge (`clilk ctx attach browser`, `clilk page tabs|use|eval|console|reload|screenshot`).
- **Phase 3 (planned):** `clilk mcp` stdio server for external AI agents + optional lightweight `clilk ask`.
