#!/usr/bin/env python3
"""Agent benchmark: how many tool calls (and tokens) does an agent need to
find the root cause of a broken local web page?

The same Claude Code agent (`claude -p`) gets the same symptom-level prompt in
three conditions:

  bash   Bash/Read/Grep/Glob only (curl, reading sources)
  ffmcp  + Mozilla's firefox-devtools-mcp (launches its own Firefox)
  clilk  + clilk mcp (warm Firefox via WebDriver BiDi, devtap server logs)

Every condition can read the project and reach the dev server. The dev server
runs as a plain background process in `bash`/`ffmcp` (its output goes to a
log outside the project, like a terminal the agent cannot see) and under
`clilk devtap` in `clilk`, which is exactly the capability being measured.

Two suites:

  v1  diagnose only: the agent must name the root cause (graded by regex).
  v2  fix and verify (default): the agent edits the project; afterwards the
      harness opens the page in the shared Firefox and runs the scenario's
      checks. Covers a 113-file project, browser state outside the code
      (a localStorage feature flag) and a canvas sketch with no console error.

Usage (run on the Mac with Firefox, Claude Code and Node installed):

  go build -o bin/clilk ./cmd/clilk
  python3 benchmarks/agent/run.py --preflight
  python3 benchmarks/agent/run.py --runs 1                 # pilot, v2
  python3 benchmarks/agent/run.py --runs 16                # full run, resumable
  python3 benchmarks/agent/run.py --suite v1 --runs 16     # diagnose-only suite
  python3 benchmarks/agent/run.py --report                 # rebuild the report

Results: results-v2/ + REPORT-v2.md (v1: results/ + REPORT.md).
Re-running skips runs that already have a result.
"""

import argparse
import json
import os
import re
import shutil
import signal
import statistics
import subprocess
import sys
import tempfile
import time
from pathlib import Path

HERE = Path(__file__).resolve().parent
REPO = HERE.parent.parent
CLILK = str(REPO / "bin" / "clilk")
# set per suite in main(): v1 = diagnose only, v2 = fix and verify
SUITES = {
    "v1": (HERE / "scenarios", HERE / "results", HERE / "REPORT.md"),
    "v2": (HERE / "scenarios-v2", HERE / "results-v2", HERE / "REPORT-v2.md"),
}
SCENARIOS, RESULTS, REPORT = SUITES["v1"]
SUITES["real"] = (HERE / "scenarios-real", HERE / "results-real", HERE / "REPORT-real.md")

# Real-project scenarios read their code from a local checkout at the buggy
# commit (nothing from that project is stored in this repo).
REAL_REPOS = {"notagen": os.environ.get("NOTAGEN_DIR", str(Path.home() / "Documents/GitHub/notagen"))}
HTTP_PORT = 5180
BIDI_PORT = 9334
CONDITIONS = ["bash", "ffmcp", "clilk"]
FF_PACKAGE = "@mozilla/firefox-devtools-mcp@latest"
DEFAULT_FF_ARGS = ["--headless", "--tool-preset", "developer"]
BASE_TOOLS = ["Bash", "Read", "Grep", "Glob"]
# Skill: without --bare, Claude Code loads the user's own skills (the pilot
# called one in every run); keep the agent the same across machines.
DENIED_TOOLS = ["Edit", "Write", "NotebookEdit", "WebFetch", "WebSearch", "Task", "Skill"]
FIX_TOOLS = BASE_TOOLS + ["Edit", "Write"]
FIX_DENIED = [t for t in DENIED_TOOLS if t not in ("Edit", "Write")]

PROMPT = """You are debugging a local web app.

Project directory: {cwd} (your working directory)
Dev server (already running): {url}

Symptom reported by the user: {symptom}

Find the root cause. Do not modify any files. Use whatever tools you have.
When you are confident, end your answer with exactly one line:
ROOT CAUSE: <one sentence>"""


FIX_PROMPT = """You are working on a local web app.

Project directory: {cwd} (your working directory)
Dev server (already running; it serves the project files, reload to see changes): {url}

Problem reported by the user: {symptom}
Expected: {expected}

Fix it by editing the project files. Keep the fix minimal and do not remove features.
When you are done, end your answer with exactly two lines:
ROOT CAUSE: <one sentence>
FIX: <one sentence>"""


# --------------------------------------------------------------------------
# helpers

def sh(args, cwd=None, env=None, timeout=60, check=False):
    p = subprocess.run(args, cwd=cwd, env=env, capture_output=True, text=True, timeout=timeout)
    if check and p.returncode != 0:
        raise RuntimeError(f"{' '.join(map(str, args))} failed: {p.stderr or p.stdout}")
    return p


def clilk(proj, *args, env=None, timeout=60, check=False):
    return sh([CLILK, "-C", str(proj), *args], env=env, timeout=timeout, check=check)


def wait_port(port, timeout=15):
    import socket
    end = time.time() + timeout
    while time.time() < end:
        with socket.socket() as s:
            s.settimeout(0.3)
            if s.connect_ex(("127.0.0.1", port)) == 0:
                return True
        time.sleep(0.2)
    return False


def load_scenarios(names=None):
    out = {}
    for d in sorted(SCENARIOS.iterdir()):
        if d.is_dir() and (d / "scenario.json").exists() and (not names or d.name in names):
            out[d.name] = json.loads((d / "scenario.json").read_text())
    return out


def deps_dir(sc):
    """node_modules shared by real-project scenarios (default: the project's own)."""
    return os.environ.get("BENCH_DEPS_DIR") or str(Path(REAL_REPOS[sc["project"]]) / "node_modules")


def server_cmd(sc):
    if sc.get("server") == "vite":
        vite = f"node {deps_dir(sc)}/vite/bin/vite.js --config vite.bench.config.ts --port {HTTP_PORT} --strictPort --host 127.0.0.1"
        if sc.get("backend"):
            return f"sh -c 'node {sc['backend']} & exec {vite}'"
        return vite
    if sc.get("server") == "custom":
        return sc["server_cmd"].format(python=sys.executable, port=HTTP_PORT)
    return f"{sys.executable} -m http.server {HTTP_PORT} --bind 127.0.0.1"


def mcp_list_tools(command, args, env=None, timeout=120):
    """Minimal MCP stdio client: initialize + tools/list."""
    proc = subprocess.Popen([command, *args], stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                            stderr=subprocess.DEVNULL, text=True, env=env)
    try:
        def send(o):
            proc.stdin.write(json.dumps(o) + "\n")
            proc.stdin.flush()

        def recv(want, deadline):
            while time.time() < deadline:
                line = proc.stdout.readline()
                if not line:
                    return None
                try:
                    m = json.loads(line)
                except json.JSONDecodeError:
                    continue
                if m.get("id") == want:
                    return m
            return None

        end = time.time() + timeout
        send({"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": {
            "protocolVersion": "2025-06-18", "capabilities": {},
            "clientInfo": {"name": "clilk-bench", "version": "0"}}})
        if not recv(1, end):
            return None
        send({"jsonrpc": "2.0", "method": "notifications/initialized"})
        send({"jsonrpc": "2.0", "id": 2, "method": "tools/list"})
        res = recv(2, end)
        return [t["name"] for t in ((res or {}).get("result") or {}).get("tools", [])]
    finally:
        proc.terminate()
        try:
            proc.wait(10)
        except subprocess.TimeoutExpired:
            proc.kill()


def detect_bare():
    p = sh(["claude", "--bare", "-p", "Reply with the single word OK.", "--max-turns", "1",
            "--output-format", "json"], timeout=120)
    try:
        return p.returncode == 0 and "ok" in json.loads(p.stdout).get("result", "").lower()
    except (json.JSONDecodeError, AttributeError):
        return False


# --------------------------------------------------------------------------
# one run

def extract_real(sc, variant, dest):
    """Write the scenario's files at its bug (or fix) revision into dest."""
    spec = sc["source"][variant]
    snap = os.environ.get("REAL_SOURCE_DIR")  # offline: <dir>/<scenario>/<variant>/...
    if snap:
        src = Path(snap) / sc["_name"] / variant
        shutil.copytree(src, dest, dirs_exist_ok=True)
        return
    repo = REAL_REPOS[sc["project"]]
    if not Path(repo, ".git").exists():
        raise RuntimeError(f"{sc['project']} checkout not found at {repo} (set NOTAGEN_DIR)")
    tar = subprocess.run(["git", "-C", repo, "archive", "--format=tar", spec["rev"], *spec["paths"]],
                         capture_output=True, check=True).stdout
    subprocess.run(["tar", "-x", "-C", str(dest)], input=tar, check=True)


def prepare_project(name, sc, root, variant="bug"):
    proj = root / "project"
    if sc.get("suite") == "real":
        sc["_name"] = name
        shutil.copytree(SCENARIOS / name / "app", proj, copy_function=shutil.copy)
        extract_real(sc, "bug", proj)
        if variant == "fix":
            extract_real(sc, "fix", proj)
        shutil.copy(SCENARIOS / "_common_vite.bench.config.ts", proj / "vite.bench.config.ts")
        (proj / "node_modules").symlink_to(deps_dir(sc))
        os.environ["BENCH_DEPS_DIR"] = os.path.realpath(deps_dir(sc))
        sh(["git", "init", "-q", str(proj)])
        (proj / ".gitignore").write_text("node_modules\n.vite-cache\n")
        git = ["git", "-C", str(proj), "-c", "user.name=dev", "-c", "user.email=dev@example.com"]
        sh(git + ["add", "-A"])
        sh(git + ["commit", "-q", "-m", "current state"])
        return proj
    proj = root / "project"
    shutil.copytree(SCENARIOS / name / "app", proj, symlinks=True, copy_function=shutil.copy,
                    ignore=shutil.ignore_patterns(".keep"))
    if sc.get("generator"):
        sh([sys.executable, str(SCENARIOS / name / sc["generator"]), str(proj)], check=True)
    sh(["git", "init", "-q", str(proj)])
    git = ["git", "-C", str(proj), "-c", "user.name=dev", "-c", "user.email=dev@example.com"]
    sh(git + ["add", "-A"])
    sh(git + ["commit", "-q", "-m", "current state"])
    if sc.get("setup") == "dangling_models_link":
        models = root / "shared-models"
        models.mkdir()
        (proj / "clilk.local.yaml").write_text(f"vars:\n  MODELS_DIR: {models}\n")
        clilk(proj, "profile", "apply", "models", "--allow-missing", check=True)
    return proj


def start_server(cond, sc, proj, root):
    """Returns a stop() function."""
    cmd = server_cmd(sc)
    if cond == "clilk":
        clilk(proj, "devtap", "up", "--port", str(HTTP_PORT), "--wait", "--cmd", cmd, check=True, timeout=30)
        return lambda: clilk(proj, "devtap", "down", timeout=30)
    # Like a terminal the agent cannot read. A log file is not invisible: in the
    # pilot the agent found it through lsof on the server PID.
    p = subprocess.Popen(cmd, shell=True, cwd=proj, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
                         start_new_session=True)
    if not wait_port(HTTP_PORT):
        raise RuntimeError("dev server did not start")

    def stop():
        try:
            os.killpg(p.pid, signal.SIGTERM)
            p.wait(10)
        except Exception:
            pass
    return stop


def mcp_config(cond, proj, url, ff_args):
    if cond == "bash":
        return {"mcpServers": {}}
    if cond == "clilk":
        return {"mcpServers": {"clilk": {"command": CLILK, "args": ["mcp", "-C", str(proj)]}}}
    return {"mcpServers": {"firefox": {
        "command": "npx", "args": ["-y", FF_PACKAGE, *ff_args, "--start-url", url]}}}


def prepare_browser(cond, proj, url):
    if cond != "clilk":
        return lambda: None
    p = clilk(proj, "ctx", "attach", "browser", "--launch", "--port", str(BIDI_PORT), timeout=90)
    if p.returncode != 0:
        time.sleep(5)
        clilk(proj, "ctx", "attach", "browser", "--port", str(BIDI_PORT), check=True)
    clilk(proj, "page", "open", url, "--here", check=True, timeout=30)
    time.sleep(1)
    return lambda: clilk(proj, "ctx", "detach", "browser", timeout=30)


def parse_transcript(lines):
    tools, result = [], {}
    for line in lines:
        try:
            ev = json.loads(line)
        except json.JSONDecodeError:
            continue
        if ev.get("type") == "assistant":
            for block in (ev.get("message") or {}).get("content", []) or []:
                if block.get("type") == "tool_use":
                    tools.append(block.get("name", "?"))
        elif ev.get("type") == "result":
            result = ev
    usage = result.get("usage") or {}
    return {
        "tool_calls": len(tools),
        "work_calls": len([t for t in tools if t not in ("ToolSearch", "Skill")]),
        "tools": tools,
        "num_turns": result.get("num_turns"),
        "subtype": result.get("subtype"),
        "is_error": result.get("is_error"),
        "duration_ms": result.get("duration_ms"),
        "cost_usd": result.get("total_cost_usd"),
        "input_tokens": usage.get("input_tokens", 0),
        "cache_creation_tokens": usage.get("cache_creation_input_tokens", 0),
        "cache_read_tokens": usage.get("cache_read_input_tokens", 0),
        "output_tokens": usage.get("output_tokens", 0),
        "answer": result.get("result", ""),
        "api_error": result.get("api_error") or (result.get("api_error_type") if result.get("is_error") else None),
    }


def grade(answer, rules):
    lines = [l for l in (answer or "").splitlines() if l.strip().upper().startswith("ROOT CAUSE:")]
    text = lines[-1] if lines else (answer or "")
    ok_all = all(re.search(p, text, re.I) for p in rules.get("all", []))
    ok_any = not rules.get("any") or any(re.search(p, text, re.I) for p in rules["any"])
    return {"correct": bool(ok_all and ok_any), "has_root_cause_line": bool(lines), "graded_text": text[:500]}


def shared_browser(root, label):
    """A throwaway clilk project attached to the shared Firefox ("the user's browser")."""
    d = root / label
    d.mkdir(exist_ok=True)
    p = clilk(d, "ctx", "attach", "browser", "--launch", "--port", str(BIDI_PORT), timeout=90)
    if p.returncode != 0:
        time.sleep(5)
        clilk(d, "ctx", "attach", "browser", "--port", str(BIDI_PORT), check=True)
    return d


def set_storage(d, url, storage):
    clilk(d, "page", "open", url, "--here", check=True, timeout=30)
    js = "localStorage.clear();" + "".join(
        f"localStorage.setItem({json.dumps(k)}, {json.dumps(v)});" for k, v in storage.items())
    clilk(d, "page", "eval", js + " true", check=True)


def prepare_user_browser(sc, root, url):
    """Every run starts from the same browser state, in every condition."""
    if sc.get("mode") != "fix" and not sc.get("browser_state"):
        return
    d = shared_browser(root, "browser-setup")
    try:
        set_storage(d, url, (sc.get("browser_state") or {}).get("localStorage", {}))
    finally:
        clilk(d, "ctx", "detach", "browser", timeout=30)


def verify_fix(sc, root, url):
    """Check the fix in the browser, independent of what the agent claims."""
    v = sc["verify"]
    d = shared_browser(root, "verify")
    out = {"checks": {}}
    try:
        set_storage(d, url, (sc.get("browser_state") or {}).get("localStorage", {}) if v.get("browser_state") else {})
        clilk(d, "page", "open", url, "--here", check=True, timeout=30)
        time.sleep(v.get("wait_ms", 800) / 1000)
        for c in v["checks"]:
            p = clilk(d, "page", "eval", c["js"], "--json")
            try:
                ok = json.loads(p.stdout).get("value") is True
            except (json.JSONDecodeError, AttributeError):
                ok = False
            out["checks"][c["name"]] = ok
        if v.get("no_console_errors"):
            p = clilk(d, "page", "console", "--errors", "--json")
            try:
                con = json.loads(p.stdout)
            except json.JSONDecodeError:
                con = {"count": -1}
            out["console_errors"] = con.get("count", -1)
            out["console_sample"] = [g.get("text", "")[:200] for g in con.get("groups", [])][:3]
        out["fixed"] = all(out["checks"].values()) and out.get("console_errors", 0) == 0
    finally:
        clilk(d, "ctx", "detach", "browser", timeout=30)
    return out


def run_one(name, sc, cond, idx, args, bare):
    # neutral name: the path appears in the prompt and must not hint at the bug
    root = Path(tempfile.mkdtemp(prefix="webapp-"))
    url = f"http://localhost:{HTTP_PORT}/"
    stops = []
    rec = {"scenario": name, "condition": cond, "run": idx, "model": args.model, "bare": bare,
           "clilk_rev": args.clilk_rev,
           "started": time.strftime("%Y-%m-%d %H:%M:%S")}
    try:
        proj = prepare_project(name, sc, root)
        stops.append(start_server(cond, sc, proj, root))
        prepare_user_browser(sc, root, url)
        detach = prepare_browser(cond, proj, url)
        stops.append(detach)
        fix = sc.get("mode") == "fix"

        cfg = root / "mcp.json"
        cfg.write_text(json.dumps(mcp_config(cond, proj, url, args.ff_args)))
        allowed = BASE_TOOLS + ({"clilk": ["mcp__clilk"], "ffmcp": ["mcp__firefox"]}.get(cond, []))
        cmd = ["claude", "-p",
               "--output-format", "stream-json", "--verbose",
               "--model", args.model, "--max-turns", str(args.max_turns),
               "--mcp-config", str(cfg), "--strict-mcp-config",
               "--allowedTools", ",".join((FIX_TOOLS if fix else BASE_TOOLS) + allowed[len(BASE_TOOLS):]),
               "--disallowedTools", ",".join(FIX_DENIED if fix else DENIED_TOOLS),
               "--no-session-persistence"]
        if bare:
            cmd.append("--bare")
        prompt = (FIX_PROMPT.format(cwd=proj, url=url, symptom=sc["symptom"], expected=sc["expected"]) if fix
                  else PROMPT.format(cwd=proj, url=url, symptom=sc["symptom"]))
        cmd += ["--", prompt]

        t0 = time.time()
        p = subprocess.run(cmd, cwd=proj, capture_output=True, text=True, timeout=args.timeout)
        rec["wall_s"] = round(time.time() - t0, 1)
        tdir = RESULTS / "transcripts"
        tdir.mkdir(parents=True, exist_ok=True)
        (tdir / f"{name}.{cond}.{idx}.jsonl").write_text(p.stdout)
        if p.returncode != 0 and not p.stdout.strip():
            rec["error"] = (p.stderr or "")[-1000:]
        rec.update(parse_transcript(p.stdout.splitlines()))
        if rec.get("api_error"):
            # usage limit / rate limit / auth: the agent never ran, so this is
            # not a result. main() stops and does not record it.
            rec["aborted"] = rec["api_error"]
            return rec
        g = grade(rec.get("answer"), sc["grade"])
        if fix:
            rec["diagnosis_correct"] = g["correct"]
            rec["has_root_cause_line"] = g["has_root_cause_line"]
            rec["files_changed"] = [l[3:] for l in sh(["git", "-C", str(proj), "status", "--porcelain"]).stdout.splitlines()]
            detach()  # one BiDi session per browser: free it for the verifier
            stops.remove(detach)
            rec["verify"] = verify_fix(sc, root, url)
            rec["correct"] = rec["verify"]["fixed"]
        else:
            rec.update(g)
    except subprocess.TimeoutExpired:
        rec["error"] = f"timeout after {args.timeout}s"
        rec["correct"] = False
    except Exception as e:  # keep going; the record says what broke
        rec["error"] = f"{type(e).__name__}: {e}"
        rec["correct"] = False
    finally:
        for stop in reversed(stops):
            try:
                stop()
            except Exception:
                pass
        shutil.rmtree(root, ignore_errors=True)
    return rec


# --------------------------------------------------------------------------
# report

def load_results():
    f = RESULTS / "results.jsonl"
    if not f.exists():
        return []
    return [json.loads(l) for l in f.read_text().splitlines() if l.strip()]


def med(values):
    values = [v for v in values if isinstance(v, (int, float))]
    return statistics.median(values) if values else None


def fmt(v, nd=0, prefix=""):
    if v is None:
        return "–"
    return f"{prefix}{v:,.{nd}f}"


def render_report(recs):
    if not recs:
        return "# Agent benchmark\n\nNo results yet.\n"
    tokens = lambda r: (r.get("input_tokens", 0) + r.get("cache_creation_tokens", 0)
                        + r.get("cache_read_tokens", 0) + r.get("output_tokens", 0))
    fix_mode = any("verify" in r for r in recs)
    ok_label = "Fixed (verified in browser)" if fix_mode else "Correct"
    scen = sorted({r["scenario"] for r in recs})
    conds = [c for c in CONDITIONS if any(r["condition"] == c for r in recs)]
    models = sorted({r.get("model", "?") for r in recs})

    title = "fix and verify" if fix_mode else "tool calls to a correct diagnosis"
    lines = [f"# Agent benchmark: {title}", "",
             f"- Agent: Claude Code (`claude -p`), model: {', '.join(models)}",
             f"- Runs: {len(recs)} ({len(scen)} scenarios × {len(conds)} conditions)",
             f"- clilk revision: {', '.join(sorted({r.get('clilk_rev') or '?' for r in recs}))}",
             f"- Generated: {time.strftime('%Y-%m-%d %H:%M')}", "",
             "Conditions: **bash** = Bash/Read/Grep/Glob only; **ffmcp** = + Mozilla firefox-devtools-mcp; "
             "**clilk** = + clilk mcp (warm Firefox + devtap logs). All three can read the project and curl the dev server.", "",
             "## Overall", "",
             f"| Condition | Runs | {ok_label} | Median tool calls (successful runs) | Median work calls | Median tokens | Median time | Median cost |",
             "|---|---:|---:|---:|---:|---:|---:|---:|"]
    for c in conds:
        rs = [r for r in recs if r["condition"] == c]
        ok = [r for r in rs if r.get("correct")]
        lines.append(f"| {c} | {len(rs)} | {len(ok)}/{len(rs)} ({100 * len(ok) / len(rs):.0f}%) | "
                     f"{fmt(med([r.get('tool_calls') for r in ok]), 1)} | {fmt(med([r.get('work_calls') for r in ok]), 1)} | "
                     f"{fmt(med([tokens(r) for r in rs]))} | "
                     f"{fmt(med([r.get('wall_s') for r in rs]), 0)} s | {fmt(med([r.get('cost_usd') for r in rs]), 3, '$')} |")

    lines += ["", "## Per scenario", "",
              f"| Scenario | Condition | {ok_label} | Median tool calls (all / successful) | Median turns | Median tokens | Median time |",
              "|---|---|---:|---:|---:|---:|---:|"]
    for s in scen:
        for c in conds:
            rs = [r for r in recs if r["scenario"] == s and r["condition"] == c]
            if not rs:
                continue
            ok = [r for r in rs if r.get("correct")]
            lines.append(f"| {s} | {c} | {len(ok)}/{len(rs)} | {fmt(med([r.get('tool_calls') for r in rs]), 1)} / "
                         f"{fmt(med([r.get('tool_calls') for r in ok]), 1)} | {fmt(med([r.get('num_turns') for r in rs]), 1)} | "
                         f"{fmt(med([tokens(r) for r in rs]))} | {fmt(med([r.get('wall_s') for r in rs]), 0)} s |")

    errs = [r for r in recs if r.get("error")]
    lines += ["", "## Notes", "",
              ("- *Fixed* = after the agent finished, the harness opened the page in the shared Firefox and every "
               "check in `scenarios-v2/*/scenario.json` passed with no console errors. The agent's own claim is not used."
               if fix_mode else
               "- *Correct* = the final `ROOT CAUSE:` line matches the scenario's grading patterns "
               "(see `scenarios/*/scenario.json`); runs without that line are graded on the whole answer."),
              "- *Work calls* = tool calls minus `ToolSearch` (Claude Code loads MCP tool schemas on demand, "
              "so MCP conditions pay one or two extra calls for that).",
              "- Tokens include cache reads and writes; the cost column is what Claude Code reports and depends on your plan.",
              f"- Runs that failed to execute: {len(errs)}." + (" See `error` in results.jsonl." if errs else ""),
              ""]
    return "\n".join(lines)


# --------------------------------------------------------------------------

def preflight(args):
    ok = True

    def say(good, msg):
        nonlocal ok
        ok &= bool(good)
        print(("[ok]   " if good else "[FAIL] ") + msg, flush=True)

    say(Path(CLILK).exists(), f"clilk binary at {CLILK}")
    v = sh(["claude", "--version"])
    say(v.returncode == 0, f"claude CLI: {v.stdout.strip() or v.stderr.strip()}")
    say(shutil.which("npx"), "npx (for firefox-devtools-mcp)")
    bare = detect_bare()
    print(f"[info] --bare mode {'works' if bare else 'not usable here; runs will use normal mode'}")
    print(f"[info] fetching {FF_PACKAGE} tool list (first run downloads it)...", flush=True)
    names = mcp_list_tools("npx", ["-y", FF_PACKAGE, *args.ff_args, "--start-url", "about:blank"])
    say(bool(names), f"firefox-devtools-mcp tools ({len(names or [])}): {', '.join(names or [])}")
    if names:
        joined = " ".join(names).lower()
        say("console" in joined, "firefox-devtools-mcp exposes console tools")
        say("network" in joined, "firefox-devtools-mcp exposes network tools")
    print("\nPreflight passed." if ok else "\nPreflight found problems; fix them before a full run.")
    return ok


def main():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--suite", choices=sorted(SUITES), default="v2",
                    help="v1: diagnose only; v2: fix and verify in the browser (default)")
    ap.add_argument("--runs", type=int, default=16)
    ap.add_argument("--scenarios", nargs="*")
    ap.add_argument("--conditions", nargs="*", default=CONDITIONS, choices=CONDITIONS)
    ap.add_argument("--model", default="sonnet")
    ap.add_argument("--max-turns", type=int, default=25)
    ap.add_argument("--timeout", type=int, default=900, help="seconds per agent run")
    ap.add_argument("--ff-args", nargs="*", default=DEFAULT_FF_ARGS,
                    help="extra args for firefox-devtools-mcp (default: %(default)s)")
    ap.add_argument("--bare", choices=["auto", "on", "off"], default="auto")
    ap.add_argument("--preflight", action="store_true")
    ap.add_argument("--report", action="store_true", help="only rebuild REPORT.md")
    args = ap.parse_args()
    global SCENARIOS, RESULTS, REPORT
    SCENARIOS, RESULTS, REPORT = SUITES[args.suite]
    rev = sh(["git", "-C", str(REPO), "rev-parse", "--short", "HEAD"]).stdout.strip()
    dirty = sh(["git", "-C", str(REPO), "status", "--porcelain", "--", "cmd", "internal"]).stdout.strip()
    args.clilk_rev = rev + ("-dirty" if dirty else "")

    if args.preflight:
        sys.exit(0 if preflight(args) else 1)
    if args.report:
        REPORT.write_text(render_report(load_results()))
        print(f"Wrote {REPORT}")
        return

    if not Path(CLILK).exists():
        sys.exit(f"{CLILK} not found; run: go build -o bin/clilk ./cmd/clilk")
    scenarios = load_scenarios(args.scenarios)
    bare = {"on": True, "off": False}.get(args.bare)
    if bare is None:
        bare = detect_bare()
    print(f"bare mode: {bare}", flush=True)

    RESULTS.mkdir(parents=True, exist_ok=True)
    done = {(r["scenario"], r["condition"], r["run"], r.get("model")) for r in load_results()}
    plan = [(i, s, c) for i in range(1, args.runs + 1) for s in scenarios for c in args.conditions
            if (s, c, i, args.model) not in done]
    print(f"{len(plan)} runs to do ({len(done)} already recorded)", flush=True)

    for n, (i, s, c) in enumerate(plan, 1):
        print(f"[{n}/{len(plan)}] {s} / {c} / run {i} ... ", end="", flush=True)
        rec = run_one(s, scenarios[s], c, i, args, bare)
        if rec.get("aborted"):
            print(f"STOPPED: Claude Code returned {rec['aborted']!r}: {rec.get('answer', '')[:120]}")
            print("Nothing recorded for this run. Re-run the same command later; finished runs are kept.")
            sys.exit(2)
        with open(RESULTS / "results.jsonl", "a") as f:
            f.write(json.dumps(rec) + "\n")
        status = "ERROR " + rec["error"][:80] if rec.get("error") else ("correct" if rec.get("correct") else "wrong")
        print(f"{status}, {rec.get('tool_calls', '?')} tool calls, {rec.get('wall_s', '?')} s", flush=True)
        REPORT.write_text(render_report(load_results()))

    # close the Firefox instance the clilk condition launched
    ps = sh(["ps", "-axo", "pid=,command="])
    for line in ps.stdout.splitlines():
        if f"--remote-debugging-port={BIDI_PORT}" in line and "firefox" in line.lower():
            try:
                os.kill(int(line.split(None, 1)[0]), signal.SIGTERM)
            except (ProcessLookupError, ValueError):
                pass
    print(f"\nDone. Report: {REPORT}")


if __name__ == "__main__":
    main()
