#!/usr/bin/env python3
"""Sanity-check v2 scenarios without an agent.

For every scenario: the planted bug must make at least one check fail (or
produce a console error), and the scenario's reference_fix must make every
check pass with a clean console. Uses Playwright with any Chromium/Chrome:

  pip install playwright && python3 -m playwright install chromium
  python3 benchmarks/agent/validate_scenarios.py [--chrome /path/to/chrome]

The benchmark itself verifies in Firefox through clilk; this script only
guards the scenarios and checks against mistakes (a check that passes on the
bug, or fails on a correct fix).
"""

import argparse
import json
import shutil
import subprocess
import sys
import tempfile
import time
from pathlib import Path

from playwright.sync_api import sync_playwright

HERE = Path(__file__).resolve().parent
SCEN = HERE / "scenarios-v2"
PORT = 5199


def prepare(name, sc, dest):
    shutil.copytree(SCEN / name / "app", dest, ignore=shutil.ignore_patterns(".keep"))
    if sc.get("generator"):
        subprocess.run([sys.executable, str(SCEN / name / sc["generator"]), str(dest)], check=True)


def apply_fix(sc, proj):
    for f in sc["reference_fix"]:
        p = proj / f["file"]
        text = p.read_text()
        assert f["find"] in text, f"reference_fix: {f['find']!r} not in {f['file']}"
        p.write_text(text.replace(f["find"], f["replace"], 1))


def run_checks(browser, sc, url):
    v = sc["verify"]
    ctx = browser.new_context(viewport={"width": 1280, "height": 900})
    page = ctx.new_page()
    errors = []
    page.on("console", lambda m: m.type == "error" and errors.append("console: " + m.text))
    page.on("pageerror", lambda e: errors.append("pageerror: " + str(e)))
    page.on("response", lambda r: r.status >= 400 and not r.url.endswith("/favicon.ico")
            and errors.append(f"http {r.status} {r.url}"))
    storage = (sc.get("browser_state") or {}).get("localStorage", {})
    if storage:
        page.goto(url)
        page.evaluate("s => { localStorage.clear(); for (const [k, v] of Object.entries(s)) localStorage.setItem(k, v); }", storage)
        errors.clear()
    page.goto(url)
    page.wait_for_timeout(v.get("wait_ms", 800))
    results = {}
    for c in v["checks"]:
        try:
            results[c["name"]] = page.evaluate(c["js"]) is True
        except Exception as e:  # a throwing check counts as failed
            results[c["name"]] = False
            errors.append(f"check threw: {e}")
    ctx.close()
    return results, errors


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--chrome", help="Chrome/Chromium executable (default: Playwright's)")
    ap.add_argument("scenarios", nargs="*")
    args = ap.parse_args()

    names = args.scenarios or sorted(d.name for d in SCEN.iterdir() if (d / "scenario.json").exists())
    ok_all = True
    with sync_playwright() as pw:
        browser = pw.chromium.launch(executable_path=args.chrome) if args.chrome else pw.chromium.launch()
        for name in names:
            sc = json.loads((SCEN / name / "scenario.json").read_text())
            root = Path(tempfile.mkdtemp())
            proj = root / "p"
            prepare(name, sc, proj)
            srv = subprocess.Popen([sys.executable, "-m", "http.server", str(PORT), "--bind", "127.0.0.1"],
                                   cwd=proj, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
            time.sleep(0.6)
            url = f"http://localhost:{PORT}/"
            try:
                bug_checks, bug_errors = run_checks(browser, sc, url)
                apply_fix(sc, proj)
                fix_checks, fix_errors = run_checks(browser, sc, url)
            finally:
                srv.terminate()
                srv.wait()
                shutil.rmtree(root, ignore_errors=True)
            bug_detected = not all(bug_checks.values()) or (sc["verify"].get("no_console_errors") and bug_errors)
            fix_passes = all(fix_checks.values()) and not (sc["verify"].get("no_console_errors") and fix_errors)
            good = bool(bug_detected and fix_passes)
            ok_all &= good
            print(f"[{'ok' if good else 'FAIL'}] {name}")
            print(f"    bug: checks={bug_checks} errors={bug_errors[:2]}")
            print(f"    fix: checks={fix_checks} errors={fix_errors[:2]}")
        browser.close()
    sys.exit(0 if ok_all else 1)


if __name__ == "__main__":
    main()
