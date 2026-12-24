#!/usr/bin/env python3
"""Minimal HTTP exit proxy for pool testing.

Usage: exit_proxy.py <port> <tag>
Forwards absolute-URI HTTP requests to the mock upstream (http://127.0.0.1:9900),
injecting X-MOCK-EXIT: <tag> so the mock keys its behaviour (429 vs 200) per exit.
"""
import http.client
import http.server
import socket
import socketserver
import sys
import threading
from urllib.parse import urlsplit

PORT = int(sys.argv[1])
TAG = sys.argv[2]
UP = "http://127.0.0.1:9900"
UPHOST, UPPORT = urlsplit(UP).hostname, urlsplit(UP).port


class Proxy(http.server.BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, *a):
        pass

    def _forward(self):
        target = self.path
        if not target.startswith("http"):
            target = "http://%s%s" % (self.headers.get("Host", UPHOST), target)
        sp = urlsplit(target)
        host, port = sp.hostname, sp.port or 80
        path = sp.path or "/"
        if sp.query:
            path += "?" + sp.query
        ln = int(self.headers.get("Content-Length", 0) or 0)
        body = self.rfile.read(ln) if ln else None
        conn = http.client.HTTPConnection(host, port, timeout=30)
        hdrs = {}
        for k, v in self.headers.items():
            if k.lower() in ("connection", "proxy-connection", "host"):
                continue
            hdrs[k] = v
        hdrs["Host"] = host
        hdrs["X-MOCK-EXIT"] = TAG
        conn.request(self.command, path, body=body, headers=hdrs)
        resp = conn.getresponse()
        raw = resp.read()
        self.send_response(resp.status)
        for k, v in resp.getheaders():
            if k.lower() in ("connection", "content-length", "transfer-encoding"):
                continue
            self.send_header(k, v)
        self.send_header("Content-Length", str(len(raw)))
        self.end_headers()
        self.wfile.write(raw)
        conn.close()

    do_GET = do_POST = do_PUT = do_DELETE = do_HEAD = _forward

    def do_CONNECT(self):
        host, _, p = self.path.partition(":")
        hport = int(p) if p else 80
        try:
            remote = socket.create_connection((host, hport), timeout=15)
        except OSError:
            self.send_response(502)
            self.send_header("Content-Length", "0")
            self.end_headers()
            return
        self.send_response(200, "Connection Established")
        self.end_headers()

        def pump(src, dst):
            try:
                while True:
                    b = src.recv(65536)
                    if not b:
                        break
                    dst.sendall(b)
            except OSError:
                pass
            try:
                dst.close()
            except OSError:
                pass

        threading.Thread(target=pump, args=(self.connection, remote), daemon=True).start()
        threading.Thread(target=pump, args=(remote, self.connection), daemon=True).start()


class T(socketserver.ThreadingMixIn, http.server.HTTPServer):
    daemon_threads = True


if __name__ == "__main__":
    srv = T(("127.0.0.1", PORT), Proxy)
    print("exit proxy %s on :%d" % (TAG, PORT), flush=True)
    srv.serve_forever()
