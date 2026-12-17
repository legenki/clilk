# Agent benchmark: fix and verify

- Agent: Claude Code (`claude -p`), model: sonnet
- Runs: 90 (6 scenarios × 3 conditions)
- clilk revision: 61da684, 9fcfe66
- Generated: 2026-12-17 01:15

Conditions: **bash** = Bash/Read/Grep/Glob only; **ffmcp** = + Mozilla firefox-devtools-mcp; **clilk** = + clilk mcp (warm Firefox + devtap logs). All three can read the project and curl the dev server.

## Overall

| Condition | Runs | Fixed (verified in browser) | Median tool calls (successful runs) | Median work calls | Median tokens | Median time | Median cost |
|---|---:|---:|---:|---:|---:|---:|---:|
| bash | 30 | 30/30 (100%) | 5.0 | 5.0 | 77,350 | 11 s | $0.057 |
| ffmcp | 30 | 30/30 (100%) | 9.5 | 8.5 | 133,888 | 14 s | $0.074 |
| clilk | 30 | 30/30 (100%) | 7.0 | 6.0 | 114,535 | 13 s | $0.070 |

## Per scenario

| Scenario | Condition | Fixed (verified in browser) | Median tool calls (all / successful) | Median turns | Median tokens | Median time |
|---|---|---:|---:|---:|---:|---:|
| big-catalog | bash | 5/5 | 6.0 / 6.0 | 7.0 | 144,299 | 18 s |
| big-catalog | ffmcp | 5/5 | 10.0 / 10.0 | 11.0 | 182,066 | 22 s |
| big-catalog | clilk | 5/5 | 8.0 / 8.0 | 9.0 | 172,071 | 18 s |
| canvas-layers | bash | 5/5 | 3.0 / 3.0 | 4.0 | 69,403 | 10 s |
| canvas-layers | ffmcp | 5/5 | 7.0 / 7.0 | 8.0 | 99,119 | 13 s |
| canvas-layers | clilk | 5/5 | 6.0 / 6.0 | 7.0 | 131,014 | 12 s |
| click-overlay | bash | 5/5 | 7.0 / 7.0 | 8.0 | 129,684 | 18 s |
| click-overlay | ffmcp | 5/5 | 9.0 / 9.0 | 10.0 | 166,383 | 17 s |
| click-overlay | clilk | 5/5 | 6.0 / 6.0 | 7.0 | 112,890 | 14 s |
| data-shape | bash | 5/5 | 3.0 / 3.0 | 4.0 | 67,678 | 11 s |
| data-shape | ffmcp | 5/5 | 6.0 / 6.0 | 7.0 | 124,351 | 14 s |
| data-shape | clilk | 5/5 | 6.0 / 6.0 | 7.0 | 124,330 | 13 s |
| flag-state | bash | 5/5 | 3.0 / 3.0 | 4.0 | 71,254 | 13 s |
| flag-state | ffmcp | 5/5 | 14.0 / 14.0 | 15.0 | 160,084 | 20 s |
| flag-state | clilk | 5/5 | 7.0 / 7.0 | 8.0 | 114,133 | 15 s |
| script-before-dom | bash | 5/5 | 5.0 / 5.0 | 6.0 | 67,297 | 9 s |
| script-before-dom | ffmcp | 5/5 | 10.0 / 10.0 | 11.0 | 114,636 | 14 s |
| script-before-dom | clilk | 5/5 | 7.0 / 7.0 | 8.0 | 106,190 | 11 s |

## Notes

- *Fixed* = after the agent finished, the harness opened the page in the shared Firefox and every check in `scenarios-v2/*/scenario.json` passed with no console errors. The agent's own claim is not used.
- *Work calls* = tool calls minus `ToolSearch` (Claude Code loads MCP tool schemas on demand, so MCP conditions pay one or two extra calls for that).
- Tokens include cache reads and writes; the cost column is what Claude Code reports and depends on your plan.
- Runs that failed to execute: 0.
