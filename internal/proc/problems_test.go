package proc

import (
	"strings"
	"testing"
	"time"
)

func lines(level func(string) string, text string) []LogEntry {
	var out []LogEntry
	for i, l := range strings.Split(strings.Trim(text, "\n"), "\n") {
		out = append(out, LogEntry{ID: uint64(i + 1), Level: level(l), Text: l, Timestamp: time.Unix(int64(i), 0)})
	}
	return out
}

// what python's http.server printed in the live benchmark (shortened)
const pyLog = `127.0.0.1 - - [17/Dec/2026 02:30:01] "GET / HTTP/1.1" 200 -
----------------------------------------
Exception occurred during processing of request from ('127.0.0.1', 53211)
Traceback (most recent call last):
  File "/opt/homebrew/Cellar/python@3.15/3.15.3/Frameworks/Python.framework/Versions/3.15/lib/python3.15/socketserver.py", line 697, in process_request_thread
    self.finish_request(request, client_address)
    ~~~~~~~~~~~~~~~~~~~^^^^^^^^^^^^^^^^^^^^^^^^^
  File "/opt/homebrew/Cellar/python@3.15/3.15.3/Frameworks/Python.framework/Versions/3.15/lib/python3.15/http/server.py", line 474, in handle
    self.handle_one_request()
  File "/private/var/folders/xx/T/webapp-1/project/server.py", line 18, in do_GET
    body = json.dumps(load_config()).encode()
  File "/private/var/folders/xx/T/webapp-1/project/server.py", line 8, in load_config
    with open(os.environ["APP_CONFIG"]) as f:
  File "<frozen os>", line 717, in __getitem__
KeyError: 'APP_CONFIG'
----------------------------------------
----------------------------------------
Exception occurred during processing of request from ('127.0.0.1', 53214)
Traceback (most recent call last):
  File "/opt/homebrew/Cellar/python@3.15/3.15.3/Frameworks/Python.framework/Versions/3.15/lib/python3.15/socketserver.py", line 697, in process_request_thread
    self.finish_request(request, client_address)
  File "/private/var/folders/xx/T/webapp-1/project/server.py", line 18, in do_GET
    body = json.dumps(load_config()).encode()
  File "/private/var/folders/xx/T/webapp-1/project/server.py", line 8, in load_config
    with open(os.environ["APP_CONFIG"]) as f:
  File "<frozen os>", line 717, in __getitem__
KeyError: 'APP_CONFIG'
----------------------------------------`

func TestExtractProblemsPythonTraceback(t *testing.T) {
	ps := ExtractProblems(lines(ClassifyLogLevel, pyLog), "/var/folders/xx/T/webapp-1/project")
	if len(ps) != 1 {
		t.Fatalf("expected one problem, got %d: %+v", len(ps), ps)
	}
	p := ps[0]
	if p.Kind != "traceback" || p.Text != "KeyError: 'APP_CONFIG'" || p.Count != 2 {
		t.Fatalf("unexpected problem: %+v", p)
	}
	if len(p.Frames) != 2 || p.Frames[1] != `server.py:8 in load_config: with open(os.environ["APP_CONFIG"]) as f:` ||
		p.Frames[0] != "server.py:18 in do_GET: body = json.dumps(load_config()).encode()" {
		t.Fatalf("expected only the two project frames, got %v", p.Frames)
	}
	if p.OmittedFrames != 3 || !strings.HasPrefix(p.Context, "Exception occurred during processing") {
		t.Fatalf("omitted=%d context=%q", p.OmittedFrames, p.Context)
	}
}

func TestExtractProblemsNodeStackAndLines(t *testing.T) {
	log := `server listening on 5173
TypeError: Cannot read properties of undefined (reading 'map')
    at renderList (/app/src/server/render.js:42:17)
    at Layer.handle [as handle_request] (/app/node_modules/express/lib/router/layer.js:95:5)
    at process.processTicksAndRejections (node:internal/process/task_queues:95:5)
Error: listen EADDRINUSE: address already in use :::5173
Error: listen EADDRINUSE: address already in use :::5173`
	ps := ExtractProblems(lines(ClassifyLogLevel, log))
	if len(ps) != 2 {
		t.Fatalf("expected 2 problems, got %+v", ps)
	}
	if ps[0].Kind != "stack" || len(ps[0].Frames) != 1 || ps[0].Frames[0] != "/app/src/server/render.js:42 in renderList" || ps[0].OmittedFrames != 2 {
		t.Fatalf("stack problem wrong: %+v", ps[0])
	}
	if ps[1].Kind != "line" || ps[1].Count != 2 {
		t.Fatalf("repeated line should fold: %+v", ps[1])
	}
}

func TestExtractProblemsKeepsProjectInternalPathAndHTTPStatus(t *testing.T) {
	log := `TypeError: token expired
    at verify (/app/src/internal/auth.js:12:5)
    at Module._load (internal/modules/cjs/loader.js:800:12)
Error: HTTP 404 Not Found
Error: HTTP 500 Internal Server Error`
	ps := ExtractProblems(lines(ClassifyLogLevel, log))
	if len(ps) != 3 {
		t.Fatalf("expected 3 distinct problems (stack + 404 + 500), got %d: %+v", len(ps), ps)
	}
	if ps[0].Kind != "stack" || len(ps[0].Frames) != 1 || ps[0].Frames[0] != "/app/src/internal/auth.js:12 in verify" || ps[0].OmittedFrames != 1 {
		t.Fatalf("expected /app/src/internal/auth.js kept and internal/modules omitted, got %+v", ps[0])
	}
	if ps[1].Text != "Error: HTTP 404 Not Found" || ps[2].Text != "Error: HTTP 500 Internal Server Error" {
		t.Fatalf("HTTP 404 and 500 should stay distinct, got %+v and %+v", ps[1], ps[2])
	}
}
