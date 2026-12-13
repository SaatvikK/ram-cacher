#!/usr/bin/env python3
"""Throwaway test backend for project-cache.

Usage: scratch-api.py [port]   (default 8082, binds 127.0.0.1)

Endpoints:
  /        JSON echo: service, port, path, time
  /health  200 {"status": "ok"}
  /slow    sleeps 3 s, then 200 (for watching a held request)
"""

import json
import sys
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

PORT = int(sys.argv[1]) if len(sys.argv) > 1 else 8082


class Handler(BaseHTTPRequestHandler):
    def _send(self, code, body):
        data = json.dumps(body).encode()
        self.send_response(code)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def do_GET(self):
        if self.path == "/health":
            self._send(200, {"status": "ok"})
        elif self.path == "/slow":
            time.sleep(3)
            self._send(200, {"status": "ok", "slept": 3})
        else:
            self._send(200, {
                "service": "scratch-api2",
                "port": PORT,
                "path": self.path,
                "time": time.strftime("%Y-%m-%dT%H:%M:%S%z"),
            })


if __name__ == "__main__":
    ThreadingHTTPServer(("127.0.0.1", PORT), Handler).serve_forever()
