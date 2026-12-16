# CLILK 10-Task Empirical Benchmark Report

- **Date:** 2026-12-16 20:46:10 CET
- **Machine:** arm64 (Darwin 27.3.0)
- **Binary:** `/Users/andy/Documents/GitHub/clilk/bin/clilk`

## Summary Table (Measured Real-World Data)

| # | Task | Old Tools (Median) | CLILK (Median) | Cmds (Old → CLILK) | Key Advantage / Safety Verification |
|---:|---|---:|---:|---:|---|
| 1 | Multi-Asset Workspace Bootstrap (5 nested symlinks + Git exclude) | 29.48 ms | 8.59 ms | 7 → 1 | Git clean: baseline=True, clilk=True (idempotent re-apply) |
| 2 | Cross-Machine Portable Vars & Unset-Variable Guard | 10.98 ms | 8.12 ms | 4 → 1 | Unset var trap: naive ln -s created broken '/kimi'=True; clilk failed fast naming MODELS_DIR=True |
| 3 | Safe Conflict Handling (Zero Data Loss on Existing Real Dir) | 11.0 ms | 8.61 ms | 3 → 1 | POSIX ln -sfn silently nested symlink inside dir=True; clilk refused default & backed up custom.otf byte-for-byte=True |
| 4 | Safe Teardown Under Repointed & Replaced Links | 22.02 ms | 8.07 ms | 5 → 1 | find -delete destroyed repointed link=True; clilk removed only 2 untouched links & preserved real+repointed=True |
| 5 | Full Workspace Diagnostics & Auto-Fix (Broken/Missing/Git/Vite/Docker) | 32.65 ms | 7.88 ms | 6 → 1 | Detected 5/5 fault categories (incl. Vite fs.allow & Docker escape), auto-fixed 2 repairable issues in 2383B JSON |
| 6 | Live Creative-Coding Loop (5x Reload + JS Eval) | 1249.24 ms | 31.25 ms (**40.0× faster**) | 1 → 2 | 40.0x faster per iteration than cold browser launch; curl cannot execute client JS at all |
| 7 | Real-Time Missing Linked Asset (404 Font) & JS Error Detection | 12.04 ms | 189.46 ms | 1 → 2 | Recall: clilk=2/2 (caught 404 Missing.woff2 + JS console.error) vs curl=0/2 (HTML 200 hides both) |
| 8 | Live Canvas Visual Capture (Warm Screenshot vs Cold --screenshot) | 1249.24 ms | 13.96 ms (**89.5× faster**) | 1 → 1 | 89.5x faster (14.0ms vs 1249.2ms) + preserves live in-memory canvas state=True |
| 9 | AI Agent Situational Awareness (clilk mcp vs Multi-Command Shell) | 26.02 ms | 15.34 ms | 5 → 1 | 1 persistent stdio process delivers typed JSON + live browser errors + inline MCP PNG image=True |
| 10 | Zero-API-Key On-Device AI Triage (clilk ask fm vs Manual Context + fm) | 3076.21 ms | 5163.9 ms | 6 → 1 | Zero API keys; auto-compacts workspace + doctor + live Firefox 404s under Apple fm's on-device token limit |

**Total commands across all 10 tasks:** `39` (traditional tools) → **`12`** (`clilk`, **3.2× fewer invocations**).

## Honest Engineering Tradeoffs (Where Traditional Tools Still Win)

- **Single throwaway symlink:** A raw `ln -s a b` syscall executes in ~2–3 ms, whereas spawning a Go binary (`clilk`) has a fixed ~8–15 ms process startup overhead. CLILK pulls ahead as soon as you manage multi-link profiles, `.git/info/exclude`, safe conflict/teardown guards, or cross-machine variables.
- **Static HTTP checks (`curl`):** `curl` is faster (~10 ms) when you only need raw HTTP headers of a static URL without executing JavaScript or loading subresources (CSS/fonts/WebGL). CLILK wins whenever client-side JS, 404 subresources, or rendered canvas frames matter.
- **Heavy browser test suites:** CLILK intentionally does not replace Playwright for multi-step E2E form/auth test matrices — it optimizes the *warm, interactive single-tab* creative coding and agentic debugging loop.

## Reproducing This Benchmark

```bash
go build -o ./bin/clilk ./cmd/clilk
python3 ./benchmarks/run_bench.py
```
