#!/usr/bin/env python3
"""Check that each real-project scenario reproduces its bug and that the
project's own fix commit removes it, in a real browser (Playwright, any
Chromium). Run before benchmarking: a scenario that does not reproduce on
this machine (e.g. a localhost/IPv6 behaviour that differs by OS or Node
version) is reported and should be skipped.

  python3 benchmarks/agent/validate_real.py [--chrome PATH] [scenario ...]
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

import run

run.SCENARIOS, run.RESULTS, run.REPORT = run.SUITES["real"]


def wait_http(url, timeout=40):
    import urllib.request
    end = time.time() + timeout
    while time.time() < end:
        try:
            urllib.request.urlopen(url, timeout=2)
            return True
        except Exception:
            time.sleep(0.3)
    return False


def observe(browser, sc, url):
    w, h = (int(x) for x in sc.get("viewport", "1280x900").split("x"))
    page = browser.new_page(viewport={"width": w, "height": h})
    errors, statuses = [], []
    page.on("console", lambda m: m.type == "error" and errors.append(m.text[:200]))
    page.on("pageerror", lambda e: errors.append("pageerror: " + str(e)[:200]))
    page.on("response", lambda r: statuses.append((r.status, r.url)))
    page.goto(url)
    page.wait_for_timeout(2500)
    obs = {"errors": errors, "bad_responses": [(s, u) for s, u in statuses if s >= 400 and not u.endswith("favicon.ico")],
           "root_children": page.evaluate("document.getElementById('root')?.childElementCount ?? -1")}
    ov = sc.get("expect", {}).get("overlap")
    if ov:
        obs["overlap"] = page.evaluate("""([a, b]) => {
            const ra = document.querySelector(a)?.getBoundingClientRect(), rb = document.querySelector(b)?.getBoundingClientRect();
            if (!ra || !rb) return null;
            const w = Math.min(ra.right, rb.right) - Math.max(ra.left, rb.left), h = Math.min(ra.bottom, rb.bottom) - Math.max(ra.top, rb.top);
            return w > 0 && h > 0 ? Math.round(w) + 'x' + Math.round(h) : 'none'; }""", ov)
    page.close()
    return obs


def symptom(sc, obs):
    e = sc.get("expect", {})
    hits = []
    if e.get("page_errors") and (obs["errors"] or obs["bad_responses"]):
        hits.append("errors")
    if e.get("overlap") and obs.get("overlap") not in (None, "none"):
        hits.append("overlap")
    return hits


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--chrome")
    ap.add_argument("scenarios", nargs="*")
    args = ap.parse_args()
    scen = run.load_scenarios(args.scenarios or None)
    ok_all = True
    with sync_playwright() as pw:
        browser = pw.chromium.launch(executable_path=args.chrome) if args.chrome else pw.chromium.launch()
        for name, sc in scen.items():
            res = {}
            for variant in ("bug", "fix"):
                root = Path(tempfile.mkdtemp())
                proj = run.prepare_project(name, dict(sc), root, variant)
                logf = open(root / "server.log", "w")
                p = subprocess.Popen(run.server_cmd(sc), shell=True, cwd=proj, stdout=logf, stderr=subprocess.STDOUT,
                                     start_new_session=True)
                try:
                    url = f"http://127.0.0.1:{run.HTTP_PORT}/"
                    if not wait_http(url):
                        res[variant] = {"start_failed": (root / "server.log").read_text()[-600:]}
                        continue
                    obs = observe(browser, sc, f"http://localhost:{run.HTTP_PORT}/")
                    obs["server_log_errors"] = [l for l in (root / "server.log").read_text().splitlines()
                                                if "error" in l.lower()][:3]
                    res[variant] = obs
                finally:
                    import os, signal
                    try:
                        os.killpg(p.pid, signal.SIGTERM)
                        p.wait(10)
                    except Exception:
                        pass
                    logf.close()
                    shutil.rmtree(root, ignore_errors=True)
            bug, fix = res.get("bug", {}), res.get("fix", {})
            good = bool(symptom(sc, bug)) and not symptom(sc, fix) and "start_failed" not in bug and "start_failed" not in fix
            ok_all &= good
            print(f"[{'ok' if good else 'FAIL'}] {name}")
            for v in ("bug", "fix"):
                print(f"    {v}: {json.dumps(res.get(v), ensure_ascii=False)[:420]}")
        browser.close()
    sys.exit(0 if ok_all else 1)


if __name__ == "__main__":
    main()
