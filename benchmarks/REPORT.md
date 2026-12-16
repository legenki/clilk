# CLILK Benchmark Report

- **Date:** 2026-12-16 20:46:10 CET
- **Machine:** arm64 (Darwin 27.3.0)
- **Binary:** `/Users/andy/Documents/GitHub/clilk/bin/clilk`

## 1. Safety: what plain shell tools get wrong

These are the results that matter most. Each task sets up a trap that a typical
shell one-liner falls into and checks the filesystem afterwards.

| # | Task | Baseline | Baseline median | CLILK median | Cmds | Outcome |
|---:|---|---|---:|---:|---:|---|
| 2 | Cross-Machine Portable Vars & Unset-Variable Guard | sh env expansion + manual test -n / test -e guards | 10.98 ms | 8.12 ms | 4 → 1 | Unset var trap: naive ln -s created broken '/kimi'=True; clilk failed fast naming MODELS_DIR=True |
| 3 | Safe Conflict Handling (Zero Data Loss on Existing Real Dir) | ln -sfn (traps!) or manual [ -e ] + mv backup + ln -s | 11.0 ms | 8.61 ms | 3 → 1 | POSIX ln -sfn silently nested symlink inside dir=True; clilk refused default & backed up custom.otf byte-for-byte=True |
| 4 | Safe Teardown Under Repointed & Replaced Links | find -type l -delete (traps!) or readlink loop + sed exclude | 22.02 ms | 8.07 ms | 5 → 1 | find -delete destroyed repointed link=True; clilk removed only 2 untouched links & preserved real+repointed=True |
| 5 | Full Workspace Diagnostics & Auto-Fix (Broken/Missing/Git/Vite/Docker) | 6-command shell chain (find -L, ls, cat, grep, git status) | 32.65 ms | 7.88 ms | 6 → 1 | Detected 5/5 fault categories (incl. Vite fs.allow & Docker escape), auto-fixed 2 repairable issues in 2383B JSON |

## 2. Live Firefox loop and agent context

**Read the baseline column.** The speedups for tasks 6 and 8 compare a warm
BiDi session against launching a cold headless Firefox per check. That shows
the cost of *not* keeping a browser attached; it is not a comparison with other
warm-browser tools (Playwright connected to a running browser, Mozilla's
`firefox-devtools-mcp`, Chrome DevTools MCP), which were not measured.

| # | Task | Baseline | Baseline median | CLILK median | Cmds | Outcome |
|---:|---|---|---:|---:|---:|---|
| 6 | Live Creative-Coding Loop (5x Reload + JS Eval) | Cold headless Firefox per check (curl cannot run JS) | 1249.24 ms | 31.25 ms (40.0× vs cold launch) | 1 → 2 | 40.0x faster per iteration than cold browser launch; curl cannot execute client JS at all |
| 7 | Real-Time Missing Linked Asset (404 Font) & JS Error Detection | curl -sS -i <url> (misses runtime JS & 404 subresources) | 12.04 ms | 189.46 ms | 1 → 2 | Recall: clilk=2/2 (caught 404 Missing.woff2 + JS console.error) vs curl=0/2 (HTML 200 hides both) |
| 8 | Live Canvas Visual Capture (Warm Screenshot vs Cold --screenshot) | firefox --headless --screenshot (cold launch, loses live state) | 1249.24 ms | 13.96 ms (89.5× vs cold launch) | 1 → 1 | 89.5x faster (14.0ms vs 1249.2ms) + preserves live in-memory canvas state=True |
| 9 | AI Agent Situational Awareness (clilk mcp vs Multi-Command Shell) | 5 ad-hoc shell cmds (unstructured text, no browser/image) | 26.02 ms | 15.34 ms | 5 → 1 | 1 persistent stdio process delivers typed JSON + live browser errors + inline MCP PNG image=True |
| 10 | Zero-API-Key On-Device AI Triage (clilk ask fm vs Manual Context + fm) | 5 shell cmds + manual truncation + fm respond (no browser console) | 3076.21 ms | 5163.9 ms | 6 → 1 | Zero API keys; auto-compacts workspace + doctor + live Firefox 404s under Apple fm's on-device token limit |

## 3. Filesystem timing

Task 1 and the timings in section 1 mostly measure process-spawn overhead:
one `clilk` call versus several shell commands. Differences of 10–25 ms are
real but rarely matter to a person or an agent; the command count and the
outcome column are the useful signal.

| # | Task | Baseline | Baseline median | CLILK median | Cmds | Outcome |
|---:|---|---|---:|---:|---:|---|
| 1 | Multi-Asset Workspace Bootstrap (5 nested symlinks + Git exclude) | mkdir -p + 5x ln -s + append .git/info/exclude | 29.48 ms | 8.59 ms | 7 → 1 | Git clean: baseline=True, clilk=True (idempotent re-apply) |

Total commands across all 10 tasks: `39` with traditional tools → `12` with `clilk`.

## Where CLILK is slower or not the right tool

- **Task 7** (detecting a 404 font and a console error) takes longer with CLILK than `curl`, because it waits for the page and its subresources to load — but `curl` misses both errors.
- **Task 10** (on-device triage with Apple `fm`) is slower with CLILK; note that the baseline prompt does not include the live browser console.
- **A single throwaway symlink:** `ln -s` takes ~2–3 ms; any Go binary has ~8–15 ms startup.
- **Static HTTP checks:** `curl` is faster when you only need headers and no JavaScript runs.
- **Multi-step E2E or auth test suites:** use Playwright.

## Not measured yet

- A warm-browser baseline (Playwright `connect`, `firefox-devtools-mcp`) for tasks 6–8.
- Agent-level cost: tool calls and tokens an agent needs to diagnose a broken page with and without `clilk mcp`. For agents this matters more than milliseconds.

## Reproducing

```bash
go build -o ./bin/clilk ./cmd/clilk
python3 ./benchmarks/run_bench.py
```

Requires macOS with Firefox in /Applications; task 10 also needs Apple `fm`.
