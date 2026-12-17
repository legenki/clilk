#!/usr/bin/env python3
"""Does runtime evidence help a small on-device model diagnose a bug?

Apple's on-device Foundation Model (`fm` CLI) has no tool calling and a
context window of about 4k tokens, so this is a one-shot test: the harness
collects evidence, puts it in one prompt, and grades the ROOT CAUSE line
with the same patterns as the Claude benchmark.

Conditions (same symptom, same prompt budget):

  source  project files, truncated to the budget ("the model reads the code")
  clilk   runtime evidence only: page load errors from Firefox (grouped),
          page state, page probe, dev server problems from devtap, doctor
  both    runtime evidence first, then project files in the remaining budget

Scenarios: the six v1 diagnose tasks plus big-catalog, flag-state and
canvas-layers from v2. Evidence is collected once per scenario (the page and
server are deterministic); each prompt is then sent to fm --runs times.

Usage (macOS 26+ with Apple Intelligence, on the Mac with Firefox):

  go build -o bin/clilk ./cmd/clilk
  python3 benchmarks/agent/fm_bench.py --runs 5
  python3 benchmarks/agent/fm_bench.py --report

Results: benchmarks/agent/results-fm/ (results.jsonl, prompts/) and REPORT-fm.md.
"""

import argparse
import json
import shutil
import statistics
import subprocess
import sys
import tempfile
import time
from pathlib import Path

import run  # same helpers and scenarios as the Claude benchmark

HERE = Path(__file__).resolve().parent
OUT = HERE / "results-fm"
REPORT = HERE / "REPORT-fm.md"
SKIP_DIRS = {".git", ".clilk", "node_modules", ".vite-cache"}
CONDITIONS = ["source", "clilk", "both"]
V2_EXTRA = ["big-catalog", "flag-state", "canvas-layers"]
TEXT_EXT = {".html", ".js", ".mjs", ".jsx", ".ts", ".tsx", ".css", ".py", ".json", ".yaml", ".yml", ".txt", ".md"}

INSTRUCTIONS = ("You are debugging a local web app. Read the symptom and the evidence, then explain the root cause. "
                "End with exactly one line: ROOT CAUSE: <one sentence>")


# --------------------------------------------------------------------------
# evidence

def source_listing(proj, budget, per_file=1600):
    """index.html first, then the rest by path; each file capped, the whole thing capped."""
    files = [p for p in sorted(proj.rglob("*")) if p.is_file() and not SKIP_DIRS.intersection(p.relative_to(proj).parts)
             and p.suffix in TEXT_EXT and p.name not in ("clilk.local.yaml", "vite.bench.config.ts")]
    files.sort(key=lambda p: (p.name != "index.html", str(p)))
    out, used = [], 0
    names = [str(p.relative_to(proj)) for p in files]
    header = "Project files: " + ", ".join(names[:60]) + (" …" if len(names) > 60 else "") + "\n"
    out.append(header)
    used += len(header)
    for p in files:
        body = p.read_text(errors="replace")
        if len(body) > per_file:
            body = body[:per_file] + "\n… (truncated)"
        block = f"\n--- {p.relative_to(proj)} ---\n{body}\n"
        if used + len(block) > budget:
            break
        out.append(block)
        used += len(block)
    return "".join(out)


OVERLAP_JS = """(() => { const a = document.querySelector(%s), b = document.querySelector(%s);
  if (!a || !b) return 'missing'; const ra = a.getBoundingClientRect(), rb = b.getBoundingClientRect();
  const w = Math.min(ra.right, rb.right) - Math.max(ra.left, rb.left), h = Math.min(ra.bottom, rb.bottom) - Math.max(ra.top, rb.top);
  return w > 0 && h > 0 ? 'overlap' : 'none'; })()"""


def runtime_evidence(sc, proj, root, url):
    """What clilk can tell: page load errors, dev server errors, doctor issues.
    Also returns whether the scenario's symptom reproduced (harness-only check)."""
    run.prepare_user_browser(sc if sc.get("browser_state") else {**sc, "mode": "fix"}, root, url)
    p = run.clilk(proj, "ctx", "attach", "browser", "--launch", "--port", str(run.BIDI_PORT), timeout=90)
    if p.returncode != 0:
        time.sleep(5)
        run.clilk(proj, "ctx", "attach", "browser", "--port", str(run.BIDI_PORT), check=True)
    overlap = None
    try:
        if sc.get("viewport"):
            run.clilk(proj, "page", "viewport", sc["viewport"], check=True)
        settle = "3000" if sc.get("server") == "vite" else "1000"  # Vite compiles TSX on first load
        opened = json.loads(run.clilk(proj, "page", "open", url, "--here", "--settle-ms", settle, "--json",
                                      check=True, timeout=60).stdout)
        probe = json.loads(run.clilk(proj, "page", "probe", "--json", timeout=30).stdout or "{}")
        ov = sc.get("expect", {}).get("overlap")
        if ov:
            ev = json.loads(run.clilk(proj, "page", "eval", OVERLAP_JS % (json.dumps(ov[0]), json.dumps(ov[1])),
                                      "--json").stdout or "{}")
            overlap = ev.get("value")
    finally:
        if sc.get("viewport"):
            run.clilk(proj, "page", "viewport", "reset")
        run.clilk(proj, "ctx", "detach", "browser", timeout=30)

    lines = [f"Browser: page load errors ({opened.get('error_count', 0)}):"]
    for g in opened.get("errors", []):
        tag = f"{g['kind']}" + (f" {g['status']}" if g.get("status") else "")
        lines.append(f"- [{tag}] {g['text'][:300]}" + (f" (x{g['count']})" if g.get("count", 1) > 1 else ""))
        for r in g.get("related", [])[:2]:
            lines.append(f"    related: {r[:200]}")
    if not opened.get("errors"):
        lines.append("- none")

    st = opened.get("state") or {}
    if st:
        lines.append("Browser state for this page (outside the code):")
        lines += [f"- localStorage {k} = {v}" for k, v in st.get("local_storage", [])]
        lines += [f"- sessionStorage {k} = {v}" for k, v in st.get("session_storage", [])]
        lines += [f"- service worker {s}" for s in st.get("service_workers", [])]
        lines += [f"- cache {c}" for c in st.get("caches", [])]

    lines.append("Page probe (what a click would hit, overlays, canvas pixels):")
    lines += [f"- {f}" for f in probe.get("findings", [])] or ["- nothing unusual"]

    # devtap folds each traceback into one problem: exception line + project frames
    problems = json.loads(run.clilk(proj, "devtap", "logs", "--errors", "--json").stdout or "{}").get("problems", [])
    lines.append("Dev server: errors in its output:")
    for pr in problems[-5:]:
        lines.append(f"- [{pr['kind']}] {pr['text'][:200]}" + (f" (x{pr['count']})" if pr.get("count", 1) > 1 else ""))
        if pr.get("context"):
            lines.append(f"    while: {pr['context'][:150]}")
        lines += [f"    at {f}" for f in pr.get("frames", [])[:6]]
    if not problems:
        lines.append("- none")

    doc = json.loads(run.clilk(proj, "doctor", "--json").stdout or "{}")
    issues = [i for i in doc.get("issues", []) if i.get("severity") in ("warn", "error")]
    lines.append("Workspace check (clilk doctor):")
    lines += [f"- [{i['severity']}] {i['path']}: {i['message'][:200]}" for i in issues] or ["- no problems"]

    exp = sc.get("expect", {})
    repro = {}
    if exp.get("page_errors"):
        repro["page_errors"] = opened.get("error_count", 0) > 0
    if exp.get("server_errors"):
        repro["server_errors"] = bool(problems)
    if exp.get("overlap"):
        repro["overlap"] = overlap == "overlap"
    return "\n".join(lines), repro


def build_prompt(sc, condition, source, runtime, budget):
    head = f"Symptom reported by the user: {sc['symptom']}\n\n"
    if condition == "source":
        body = source
    elif condition == "clilk":
        body = "Runtime evidence:\n" + runtime
    else:
        rt = "Runtime evidence:\n" + runtime + "\n\n"
        body = rt + source[: max(0, budget - len(rt))]
    return (head + body)[: budget + len(head)]


# --------------------------------------------------------------------------
# fm

def ask_fm(prompt, model=None, timeout=90):
    cmd = ["fm", "respond", "--no-stream", "-i", INSTRUCTIONS]
    if model:
        cmd += ["--model", model]
    cmd.append(prompt)
    t0 = time.time()
    try:
        p = subprocess.run(cmd, capture_output=True, text=True, timeout=timeout, stdin=subprocess.DEVNULL)
    except subprocess.TimeoutExpired:
        return 124, "", f"fm did not answer within {timeout}s", round(time.time() - t0, 1)
    return p.returncode, p.stdout.strip(), p.stderr.strip(), round(time.time() - t0, 1)


# --------------------------------------------------------------------------
# report

def render_report(recs):
    missing = sorted({r["scenario"] for r in recs if r.get("not_reproduced")})
    recs = [r for r in recs if not r.get("not_reproduced")]
    if not recs and missing:
        return "# fm benchmark\n\nNo scenario reproduced: " + ", ".join(missing) + "\n"
    if not recs:
        return "# fm benchmark\n\nNo results yet.\n"
    scen = sorted({r["scenario"] for r in recs})
    lines = ["# On-device model (Apple `fm`): diagnosis from one prompt", "",
             f"- Runs: {len(recs)} ({len(scen)} scenarios × {len(CONDITIONS)} conditions)",
             f"- Prompt budget: {recs[0].get('budget')} characters", f"- Generated: {time.strftime('%Y-%m-%d %H:%M')}", "",
             "Conditions: **source** = project files only; **clilk** = runtime evidence only (Firefox load errors, "
             "devtap server errors, clilk doctor); **both** = runtime evidence first, then files.", "",
             "| Scenario | source | clilk | both |", "|---|---:|---:|---:|"]
    tot = {c: [0, 0] for c in CONDITIONS}
    for s in scen:
        row = [s]
        for c in CONDITIONS:
            rs = [r for r in recs if r["scenario"] == s and r["condition"] == c]
            ok = sum(bool(r.get("correct")) for r in rs)
            tot[c][0] += ok
            tot[c][1] += len(rs)
            row.append(f"{ok}/{len(rs)}" if rs else "–")
        lines.append("| " + " | ".join(row) + " |")
    lines.append("| **Total** | " + " | ".join(
        f"**{tot[c][0]}/{tot[c][1]}**" if tot[c][1] else "–" for c in CONDITIONS) + " |")
    lines += ["", "| Condition | Median prompt chars | Median latency | Errors from fm |", "|---|---:|---:|---:|"]
    for c in CONDITIONS:
        rs = [r for r in recs if r["condition"] == c]
        if rs:
            lines.append(f"| {c} | {statistics.median([r['prompt_chars'] for r in rs]):,.0f} | "
                         f"{statistics.median([r.get('latency_s') or 0 for r in rs]):.1f} s | "
                         f"{sum(bool(r.get('error')) for r in rs)} |")
    if missing:
        lines += ["", "Not reproduced on this machine (skipped): " + ", ".join(missing) + "."]
    lines += ["", "Correct = the ROOT CAUSE line (or the whole answer if missing) matches the scenario's patterns. "
              "Prompts are in `results-fm/prompts/`.", ""]
    return "\n".join(lines)


def main():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--runs", type=int, default=5)
    ap.add_argument("--budget", type=int, default=7000, help="max characters of evidence per prompt")
    ap.add_argument("--model", help="fm --model value, if your fm supports several")
    ap.add_argument("--scenarios", nargs="*")
    ap.add_argument("--timeout", type=int, default=40, help="seconds per fm call (answers take 1-7 s; fm sometimes hangs)")
    ap.add_argument("--suite", choices=["synthetic", "real"], default="synthetic",
                    help="synthetic: v1 + v2 scenarios; real: bugs from a real project's history (scenarios-real/)")
    ap.add_argument("--report", action="store_true")
    ap.add_argument("--regrade", action="store_true",
                    help="re-apply the scenarios' current grading patterns to stored answers (keeps the old verdict)")
    args = ap.parse_args()
    global OUT, REPORT
    if args.suite == "real":
        OUT, REPORT = HERE / "results-fm-real", HERE / "REPORT-fm-real.md"

    OUT.mkdir(exist_ok=True)
    res_file = OUT / "results.jsonl"
    recs = [json.loads(l) for l in res_file.read_text().splitlines() if l.strip()] if res_file.exists() else []
    if args.regrade:
        run.SCENARIOS = run.SUITES["real"][0] if args.suite == "real" else run.SCENARIOS
        scen = run.load_scenarios()
        if args.suite != "real":
            run.SCENARIOS = run.SUITES["v2"][0]
            scen.update(run.load_scenarios())
        changed = 0
        for r in recs:
            if r.get("not_reproduced") or r["scenario"] not in scen:
                continue
            new = run.grade(r.get("answer", ""), scen[r["scenario"]]["grade"])["correct"] and not r.get("error")
            if new != r["correct"]:
                r.setdefault("correct_before_regrade", r["correct"])
                r["correct"] = new
                changed += 1
        res_file.write_text("".join(json.dumps(r) + "\n" for r in recs))
        REPORT.write_text(render_report(recs))
        print(f"Regraded: {changed} verdicts changed. Report: {REPORT}")
        return
    if args.report:
        REPORT.write_text(render_report(recs))
        print(f"Wrote {REPORT}")
        return
    if not shutil.which("fm"):
        sys.exit("fm CLI not found (needs macOS 26+ with Apple Intelligence)")
    if not Path(run.CLILK).exists():
        sys.exit(f"{run.CLILK} not found; run: go build -o bin/clilk ./cmd/clilk")

    if args.suite == "real":
        run.SCENARIOS = run.SUITES["real"][0]
        plan = [("real", k, v) for k, v in run.load_scenarios().items()]
    else:
        v1 = {k: v for k, v in run.load_scenarios().items()}
        run.SCENARIOS = run.SUITES["v2"][0]
        v2 = {k: v for k, v in run.load_scenarios().items() if k in V2_EXTRA}
        plan = [("v1", k, v) for k, v in v1.items()] + [("v2", k, v) for k, v in v2.items()]
    if args.scenarios:
        plan = [p for p in plan if p[1] in args.scenarios]
    rev = run.sh(["git", "-C", str(run.REPO), "rev-parse", "--short", "HEAD"]).stdout.strip()
    old = {r.get("clilk_rev") for r in recs} - {rev}
    if old:
        sys.exit(f"results-fm/ holds results from clilk {sorted(old)}, this is {rev}; "
                 f"move results-fm/ away to start a clean run")
    done = {(r["scenario"], r.get("condition"), r.get("run")) for r in recs}
    skipped = {r["scenario"] for r in recs if r.get("not_reproduced")}
    (OUT / "prompts").mkdir(exist_ok=True)
    url = f"http://localhost:{run.HTTP_PORT}/"

    for suite, name, sc in plan:
        todo = [(c, i) for c in CONDITIONS for i in range(1, args.runs + 1) if (name, c, i) not in done]
        if not todo or name in skipped:
            continue
        print(f"== {name}: collecting evidence ...", flush=True)
        run.SCENARIOS = run.SUITES[suite][0]
        root = Path(tempfile.mkdtemp(prefix="webapp-"))
        proj = run.prepare_project(name, sc, root)
        stop = run.start_server("clilk", sc, proj, root)
        try:
            source = source_listing(proj, args.budget)
            runtime, repro = runtime_evidence(sc, proj, root, url)
        finally:
            stop()
            shutil.rmtree(root, ignore_errors=True)
        if repro and not any(repro.values()):
            print(f"   NOT REPRODUCED on this machine {repro}: skipping {name}", flush=True)
            with open(res_file, "a") as f:
                f.write(json.dumps({"scenario": name, "not_reproduced": repro, "clilk_rev": rev}) + "\n")
            continue
        prompts = {c: build_prompt(sc, c, source, runtime, args.budget) for c in CONDITIONS}
        for c, ptxt in prompts.items():
            (OUT / "prompts" / f"{name}.{c}.txt").write_text(ptxt)

        for c, i in todo:
            code, answer, err, lat = ask_fm(prompts[c], args.model, args.timeout)
            retried = False
            if code == 124:  # fm hangs now and then on prompts it answered seconds earlier
                print(f"   {c:6} run {i}: fm hung, retrying once", flush=True)
                code, answer, err, lat = ask_fm(prompts[c], args.model, args.timeout)
                retried = True
            g = run.grade(answer, sc["grade"])
            rec = {"scenario": name, "condition": c, "run": i, "budget": args.budget, "clilk_rev": rev,
                   "prompt_chars": len(prompts[c]), "latency_s": lat, "answer": answer[:2000],
                   "correct": g["correct"] and code == 0, "has_root_cause_line": g["has_root_cause_line"],
                   "retried": retried}
            if code != 0:
                rec["error"] = (err or answer)[:500]
            with open(res_file, "a") as f:
                f.write(json.dumps(rec) + "\n")
            print(f"   {c:6} run {i}: {'correct' if rec['correct'] else ('ERROR ' + rec['error'][:80] if rec.get('error') else 'wrong')}"
                  f"  ({lat}s)", flush=True)
            recs.append(rec)
        REPORT.write_text(render_report(recs))

    print(f"\nDone. Report: {REPORT}")


if __name__ == "__main__":
    main()
