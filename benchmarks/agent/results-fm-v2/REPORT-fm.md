# On-device model (Apple `fm`): diagnosis from one prompt

- Runs: 135 (9 scenarios × 3 conditions)
- Prompt budget: 7000 characters
- Generated: 2026-12-17 21:29

Conditions: **source** = project files only; **clilk** = runtime evidence only (Firefox load errors, devtap server errors, clilk doctor); **both** = runtime evidence first, then files.

| Scenario | source | clilk | both |
|---|---:|---:|---:|
| big-catalog | 0/5 | 2/5 | 5/5 |
| canvas-layers | 0/5 | 0/5 | 0/5 |
| click-overlay | 0/5 | 0/5 | 0/5 |
| dangling-symlink | 0/5 | 5/5 | 5/5 |
| data-shape | 1/5 | 5/5 | 4/5 |
| flag-state | 0/5 | 0/5 | 2/5 |
| font-path | 0/5 | 2/5 | 5/5 |
| script-before-dom | 1/5 | 0/5 | 0/5 |
| server-env | 3/5 | 1/5 | 5/5 |
| **Total** | **5/45** | **15/45** | **26/45** |

| Condition | Median prompt chars | Median latency | Errors from fm |
|---|---:|---:|---:|
| source | 1,335 | 2.9 s | 0 |
| clilk | 341 | 1.3 s | 0 |
| both | 1,908 | 2.1 s | 0 |

Correct = the ROOT CAUSE line (or the whole answer if missing) matches the scenario's patterns. Prompts are in `results-fm/prompts/`.
