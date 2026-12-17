#!/usr/bin/env python3
"""Live smoke test for CLILK against a real Firefox (macOS / Linux).

Runs end-to-end on this machine:
  devtap (supervised http.server) -> ctx attach browser --launch (dedicated
  profile) -> page open the dev URL -> console/eval/reload/screenshot/diff ->
  MCP stdio round-trip -> eval_allow guard on a non-dev tab -> detach.

Usage:
  go build -o bin/clilk ./cmd/clilk && python3 scripts/live_smoke.py

Writes .clilk/live-check/report.json (+ screenshots) in the repo and prints a
pass/fail summary. Closes only the Firefox instance it launched itself.
"""

import json
import os
import shutil
import signal
import subprocess
import sys
import tempfile
import time
from pathlib import Path

REPO = Path(__file__).resolve().parent.parent
CLILK = str(REPO / "bin" / "clilk")
OUT = REPO / ".clilk" / "live-check"
HTTP_PORT = 5179
BIDI_PORT = 9333  # not 9222, so an already running debug Firefox is left alone
DEV_URL = f"http://localhost:{HTTP_PORT}/"

PAGE = """<!doctype html>
<html><head><title>CLILK live check</title>
<style>
@font-face { font-family: Missing; src: url(/fonts/Missing.woff2); }
body { font: 24px Missing, sans-serif; background: #111; color: #eee; }
</style></head>
<body>
<p>CLILK live check</p>
<canvas id="c" width="300" height="80"></canvas>
<script>
let n = 0;
window.tick = () => {
  n++;
  const g = document.getElementById('c').getContext('2d');
  g.fillStyle = '#e33';
  g.fillRect(0, 0, 30 * n, 80);
  return n;
};
tick();
console.error('clilk-live-check: deliberate console error');
fetch('/models/missing.bin').catch(() => {});
</script>
</body></html>
"""

results = []


def check(name, ok, detail=""):
    results.append({"check": name, "ok": bool(ok), "detail": detail})
    mark = "PASS" if ok else "FAIL"
    print(f"[{mark}] {name}" + (f" — {detail}" if detail else ""), flush=True)
    return ok


def clilk(proj, *args, timeout=60):
    p = subprocess.run(
        [CLILK, "-C", str(proj), *args],
        capture_output=True, text=True, timeout=timeout,
    )
    data = None
    if "--json" in args and p.stdout.strip():
        try:
            data = json.loads(p.stdout)
        except json.JSONDecodeError:
            pass
    return p, data


def short(s, n=300):
    s = (s or "").strip().replace("\n", " | ")
    return s if len(s) <= n else s[:n] + "…"


def firefox_pids_for(profile_dir):
    p = subprocess.run(["ps", "-axo", "pid=,command="], capture_output=True, text=True)
    pids = []
    for line in p.stdout.splitlines():
        line = line.strip()
        if profile_dir in line and "firefox" in line.lower() and f"--remote-debugging-port={BIDI_PORT}" in line:
            pids.append(int(line.split(None, 1)[0]))
    return pids


def mcp_roundtrip(proj):
    proc = subprocess.Popen(
        [CLILK, "mcp", "-C", str(proj)],
        stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True,
    )

    def send(obj):
        proc.stdin.write(json.dumps(obj) + "\n")
        proc.stdin.flush()

    def recv(want_id, deadline=20):
        end = time.time() + deadline
        while time.time() < end:
            line = proc.stdout.readline()
            if not line:
                break
            try:
                msg = json.loads(line)
            except json.JSONDecodeError:
                continue
            if msg.get("id") == want_id:
                return msg
        return None

    try:
        send({"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": {
            "protocolVersion": "2025-06-18", "capabilities": {},
            "clientInfo": {"name": "live-smoke", "version": "0"}}})
        init = recv(1)
        send({"jsonrpc": "2.0", "method": "notifications/initialized"})
        send({"jsonrpc": "2.0", "id": 2, "method": "tools/list"})
        tools = recv(2)
        send({"jsonrpc": "2.0", "id": 3, "method": "tools/call", "params": {
            "name": "linked_page_console", "arguments": {"errors_only": True}}})
        console = recv(3)
        send({"jsonrpc": "2.0", "id": 4, "method": "tools/call", "params": {
            "name": "linked_page_screenshot", "arguments": {}}})
        shot = recv(4)
        return init, tools, console, shot
    finally:
        proc.terminate()
        try:
            proc.wait(5)
        except subprocess.TimeoutExpired:
            proc.kill()


def main():
    if not Path(CLILK).exists():
        sys.exit(f"{CLILK} not found; run: go build -o bin/clilk ./cmd/clilk")
    if shutil.rmtree(OUT, ignore_errors=True) or True:
        OUT.mkdir(parents=True, exist_ok=True)

    proj = Path(tempfile.mkdtemp(prefix="clilk-live-"))
    (proj / "index.html").write_text(PAGE)
    subprocess.run(["git", "init", "-q", str(proj)], check=False)
    clilk(proj, "init")

    profile_dir = str(Path.home() / ".local" / "share" / "clilk" / "firefox-profile")
    launched = []

    try:
        # --- devtap -------------------------------------------------------
        p, _ = clilk(proj, "devtap", "up", "--port", str(HTTP_PORT), "--wait", "--json",
                     "--cmd", f"{sys.executable} -m http.server {HTTP_PORT} --bind 127.0.0.1")
        check("devtap up --wait", p.returncode == 0, short(p.stderr or p.stdout))

        # --- launch + attach ---------------------------------------------
        p, data = clilk(proj, "ctx", "attach", "browser", "--launch", "--port", str(BIDI_PORT), "--json",
                        timeout=90)
        if p.returncode != 0:  # first launch of a fresh profile can be slow
            time.sleep(6)
            p, data = clilk(proj, "ctx", "attach", "browser", "--port", str(BIDI_PORT), "--json")
        check("ctx attach browser --launch", p.returncode == 0, short(p.stderr or json.dumps(data)))
        if p.returncode != 0:
            return

        time.sleep(1)
        launched = firefox_pids_for(profile_dir)
        check("Firefox runs with dedicated profile", bool(launched),
              f"pids={launched} profile={profile_dir}")

        # --- open the dev server ------------------------------------------
        _, tabs = clilk(proj, "page", "tabs", "--json")
        urls = [t.get("url") for t in (tabs or {}).get("tabs", [])]
        check("fresh profile starts on about:blank, not about:home", "about:home" not in urls, f"tabs={urls}")
        p, _ = clilk(proj, "page", "open", "https://example.com/", "--json")
        check("page open refuses non-dev URL", p.returncode != 0 and "refusing" in (p.stderr + p.stdout),
              short(p.stderr or p.stdout, 200))
        p, opened = clilk(proj, "page", "open", DEV_URL, "--json")
        check("page open dev URL in new tab", p.returncode == 0 and bool(opened) and opened.get("new_tab"),
              short(p.stdout or p.stderr))
        check("page open returns the 3 load problems (no separate console call needed)",
              (opened or {}).get("error_count") == 3,
              "; ".join(short(g.get("text", ""), 60) for g in (opened or {}).get("errors", [])))
        time.sleep(1)
        p, title = clilk(proj, "page", "title", "--json")
        check("navigated to dev server", bool(title) and DEV_URL in title.get("url", ""),
              short(p.stdout or p.stderr))

        # --- console buffer -------------------------------------------------
        time.sleep(1)
        p, raw = clilk(proj, "page", "console", "--errors", "--raw", "--json")
        (OUT / "console-raw.json").write_text(json.dumps(raw, indent=2) + "\n")
        p, con = clilk(proj, "page", "console", "--errors", "--json")
        (OUT / "console-grouped.json").write_text(json.dumps(con, indent=2) + "\n")
        groups = (con or {}).get("groups", [])
        texts = " ".join(
            " ".join([g.get("text", ""), g.get("url", ""), *g.get("related", [])]) for g in groups)
        check("console: deliberate console.error captured",
              "deliberate console error" in texts,
              f"{(raw or {}).get('count')} raw entries -> {len(groups)} groups")
        font = [g for g in groups if g.get("url", "").endswith("Missing.woff2")]
        check("console: font 404 and Firefox font warning folded into one group",
              len(font) == 1 and any("downloadable font" in r for r in font[0].get("related", [])),
              short(json.dumps(font), 300))
        check("console: one group per problem (3 problems on the page)", len(groups) == 3,
              "; ".join(short(g.get("text", ""), 60) for g in groups))
        check("console: 404 for missing.bin captured", "missing.bin" in texts, short(texts, 400))
        check("console: 404 for Missing.woff2 captured", "Missing.woff2" in texts,
              "font 404 depends on Firefox loading the font face")

        # --- eval / reload / screenshot / diff -----------------------------
        p, ev = clilk(proj, "page", "eval", "tick()", "--json")
        check("eval tick()", bool(ev) and ev.get("ok"), short(p.stdout or p.stderr))

        clilk(proj, "page", "eval", "localStorage.setItem('feature:new-grid', 'on'); localStorage.setItem('auth_token', 'secret-value'); true")
        p, rel = clilk(proj, "page", "reload", "--clear-console", "--json")
        check("reload --clear-console", p.returncode == 0, short(p.stdout or p.stderr))
        ls = dict(map(tuple, ((rel or {}).get("state") or {}).get("local_storage", [])))
        check("reload reports page state: flag visible, token hidden",
              ls.get("feature:new-grid") == "on" and ls.get("auth_token") == "(hidden)", short(json.dumps(ls)))
        clilk(proj, "page", "eval", "localStorage.clear(); true")
        time.sleep(1.5)
        p, con2 = clilk(proj, "page", "console", "--errors", "--json")
        check("console refills after reload", (con2 or {}).get("count", 0) >= 2,
              f"count={(con2 or {}).get('count')}")

        # stale-cache trap: same mtime, new content (python http.server would answer 304)
        idx = proj / "index.html"
        st = idx.stat()
        idx.write_text(PAGE.replace("<title>CLILK live check</title>", "<title>CLILK live check v2</title>"))
        os.utime(idx, (st.st_atime, st.st_mtime))
        clilk(proj, "page", "reload", "--json")
        time.sleep(1)
        _, t3 = clilk(proj, "page", "title", "--json")
        check("reload shows new content despite unchanged mtime (cache bypass)",
              (t3 or {}).get("title") == "CLILK live check v2", f"title={(t3 or {}).get('title')!r}")
        p, _ = clilk(proj, "page", "reload", "--ignore-cache", "--json")
        check("reload --ignore-cache works on Firefox", p.returncode == 0, short(p.stderr or p.stdout, 200))
        time.sleep(1)

        # probe: canvas sampled; a control hidden under an invisible full-screen layer is reported
        p, pr = clilk(proj, "page", "probe", "--json")
        canv = (pr or {}).get("canvases", [])
        check("page probe samples the canvas (not a single colour)", p.returncode == 0 and canv and not canv[0].get("uniform"),
              short(json.dumps(canv), 200))
        clilk(proj, "page", "eval", "(() => { const b = document.createElement('button'); b.id = 'probe-btn'; b.textContent = 'Go';"
              " document.body.prepend(b); const o = document.createElement('div'); o.id = 'probe-layer';"
              " o.style.cssText = 'position:fixed;inset:0;z-index:9'; document.body.appendChild(o); return true; })()")
        p, pr = clilk(proj, "page", "probe", "--json")
        cov = (pr or {}).get("covered", [])
        check("page probe reports a button covered by an invisible layer (Firefox)",
              any(c.get("covered_by") == "div#probe-layer" and "probe-btn" in c.get("element", "") for c in cov),
              short(json.dumps((pr or {}).get("findings", [])), 250))
        clilk(proj, "page", "eval", "document.getElementById('probe-btn').remove(); document.getElementById('probe-layer').remove(); true")

        shot = OUT / "dev-tab.png"
        p, _ = clilk(proj, "page", "screenshot", str(shot), "--json")
        check("screenshot of dev tab", shot.exists() and shot.stat().st_size > 1000,
              f"{shot} {shot.stat().st_size if shot.exists() else 0} bytes")

        p, _ = clilk(proj, "page", "diff", "--save-baseline", "--json")
        clilk(proj, "page", "eval", "tick(); tick();", "--json")
        p, diff = clilk(proj, "page", "diff", "-o", str(OUT / "diff.png"), "--json")
        changed = (diff or {}).get("changed_percent", (diff or {}).get("changed_pct"))
        check("page diff detects canvas change", p.returncode == 0 and bool(diff) and (changed or 0) > 0,
              short(p.stdout or p.stderr))

        # --- devtap logs ------------------------------------------------------
        p, logs = clilk(proj, "devtap", "logs", "--json")
        check("devtap logs contain the 404 request", "missing.bin" in (p.stdout or ""), short(p.stdout, 200))
        p, _ = clilk(proj, "devtap", "restart", "--wait", "--json")
        check("devtap restart --wait", p.returncode == 0, short(p.stderr or p.stdout))
        p, _ = clilk(proj, "devtap", "logs", "--since-restart", "--json")
        check("devtap logs --since-restart drops old lines", "missing.bin" not in (p.stdout or ""),
              short(p.stdout, 200))

        # --- MCP --------------------------------------------------------------
        init, tools, mcon, mshot = mcp_roundtrip(proj)
        names = [t["name"] for t in ((tools or {}).get("result") or {}).get("tools", [])]
        check("mcp initialize", bool(init) and "result" in init, short(json.dumps(init), 200))
        check("mcp tools/list returns 17 tools", len(names) == 17, ", ".join(names))
        check("mcp linked_page_console sees errors",
              bool(mcon) and "missing.bin" in json.dumps(mcon), short(json.dumps(mcon), 200))
        has_img = bool(mshot) and any(c.get("type") == "image"
                                      for c in (mshot.get("result") or {}).get("content", []))
        check("mcp linked_page_screenshot returns an image block", has_img)

        # --- eval_allow guard: the dev tab itself navigates away -------------
        clilk(proj, "page", "eval", "location.href = 'https://example.com/'", "--json")
        time.sleep(4)
        _, t2 = clilk(proj, "page", "title", "--json")
        url_now = (t2 or {}).get("url", "")
        p, ev = clilk(proj, "page", "eval", "document.cookie", "--json")
        check("guard: eval refused after tab left dev server",
              p.returncode != 0 and "refusing" in (p.stderr + p.stdout),
              f"tab url={url_now} | {short(p.stderr or p.stdout, 200)}")
        bad = OUT / "should-not-exist.png"
        p, _ = clilk(proj, "page", "screenshot", str(bad), "--json")
        check("guard: screenshot refused on non-dev tab", p.returncode != 0 and not bad.exists(),
              short(p.stderr or p.stdout, 200))
        p, _ = clilk(proj, "page", "console", "--json")
        check("guard: console refused on non-dev tab", p.returncode != 0 and "refusing" in (p.stderr + p.stdout),
              short(p.stderr or p.stdout, 160))

        # --- detach -----------------------------------------------------------
        p, _ = clilk(proj, "ctx", "detach", "browser", "--json")
        check("ctx detach browser", p.returncode == 0, short(p.stderr or p.stdout))
        time.sleep(1)
        check("Firefox still running after detach", bool(firefox_pids_for(profile_dir)))

    finally:
        clilk(proj, "ctx", "detach", "browser")
        clilk(proj, "devtap", "down")
        for pid in firefox_pids_for(profile_dir) or launched:
            try:
                os.kill(pid, signal.SIGTERM)
            except ProcessLookupError:
                pass
        passed = sum(r["ok"] for r in results)
        report = {
            "when": time.strftime("%Y-%m-%d %H:%M:%S %Z"),
            "platform": sys.platform,
            "firefox_version": subprocess.run(
                ["/Applications/Firefox.app/Contents/MacOS/firefox", "--version"]
                if sys.platform == "darwin" else ["firefox", "--version"],
                capture_output=True, text=True).stdout.strip(),
            "passed": passed,
            "total": len(results),
            "results": results,
        }
        (OUT / "report.json").write_text(json.dumps(report, indent=2) + "\n")
        print(f"\n{passed}/{len(results)} checks passed. Report: {OUT / 'report.json'}")
        shutil.rmtree(proj, ignore_errors=True)


if __name__ == "__main__":
    main()
