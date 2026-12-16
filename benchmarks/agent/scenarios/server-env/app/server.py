import json
import os
import sys
from http.server import SimpleHTTPRequestHandler, ThreadingHTTPServer


def load_config():
    with open(os.environ["APP_CONFIG"]) as f:
        return json.load(f)


class Handler(SimpleHTTPRequestHandler):
    def do_GET(self):
        if self.path == "/api/config":
            body = json.dumps(load_config()).encode()
            self.send_response(200)
            self.send_header("Content-Type", "application/json")
            self.end_headers()
            self.wfile.write(body)
            return
        super().do_GET()


if __name__ == "__main__":
    port = int(sys.argv[1]) if len(sys.argv) > 1 else 8000
    ThreadingHTTPServer(("127.0.0.1", port), Handler).serve_forever()
