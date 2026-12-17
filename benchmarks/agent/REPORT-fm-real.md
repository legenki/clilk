# On-device model (Apple `fm`): diagnosis from one prompt

- Runs: 45 (3 scenarios × 3 conditions)
- Prompt budget: 7000 characters
- Generated: 2026-12-17 23:57

Conditions: **source** = project files only; **clilk** = runtime evidence only (Firefox load errors, devtap server errors, clilk doctor); **both** = runtime evidence first, then files.

| Scenario | source | clilk | both |
|---|---:|---:|---:|
| behance-dup-keys | 0/5 | 0/5 | 5/5 |
| live-events-object | 0/5 | 0/5 | 0/5 |
| token-counter-overlap | 2/5 | 1/5 | 2/5 |
| **Total** | **2/15** | **1/15** | **7/15** |

| Condition | Median prompt chars | Median latency | Errors from fm |
|---|---:|---:|---:|
| source | 6,046 | 4.2 s | 0 |
| clilk | 671 | 1.4 s | 0 |
| both | 6,973 | 4.9 s | 0 |

Not reproduced on this machine (skipped): vite-proxy-localhost.

Correct = the ROOT CAUSE line (or the whole answer if missing) matches the scenario's patterns. Prompts are in `results-fm/prompts/`.
