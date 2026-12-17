# On-device model (Apple `fm`): diagnosis from one prompt

- Runs: 135 (9 scenarios × 3 conditions)
- Prompt budget: 7000 characters
- Generated: 2026-12-17 23:36

Conditions: **source** = project files only; **clilk** = runtime evidence only (Firefox load errors, devtap server errors, clilk doctor); **both** = runtime evidence first, then files.

| Scenario | source | clilk | both |
|---|---:|---:|---:|
| big-catalog | 0/5 | 2/5 | 5/5 |
| canvas-layers | 0/5 | 0/5 | 0/5 |
| click-overlay | 0/5 | 5/5 | 5/5 |
| dangling-symlink | 0/5 | 5/5 | 5/5 |
| data-shape | 0/5 | 4/5 | 2/5 |
| flag-state | 0/5 | 0/5 | 2/5 |
| font-path | 0/5 | 2/5 | 5/5 |
| script-before-dom | 1/5 | 0/5 | 0/5 |
| server-env | 3/5 | 2/5 | 5/5 |
| **Total** | **4/45** | **20/45** | **29/45** |

| Condition | Median prompt chars | Median latency | Errors from fm |
|---|---:|---:|---:|
| source | 1,335 | 2.3 s | 0 |
| clilk | 567 | 1.4 s | 0 |
| both | 1,912 | 2.0 s | 0 |

Correct = the ROOT CAUSE line (or the whole answer if missing) matches the scenario's patterns. Prompts are in `results-fm/prompts/`.
