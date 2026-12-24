#!/usr/bin/env python3
"""Mock OpenCode upstream for offline gateway testing.

- GET /zen/v1/models           -> lists big-pickle (free) + gpt-5
- GET /cdn-cgi/trace          -> fake egress probe (ip=203.0.113.99)
- POST /inference/openai/v1/chat/completions
    exit tag exitA -> 429 FreeUsageLimitError + Retry-After: 60
    exit tag exitB -> 200 "pong" + _gate shape checks
Every request is appended to /tmp/mock-gate.log for later assertions.
"""
import http.server
import json
import os
import re
import socketserver

MODELS = {
    "data": [
        {"id": "big-pickle", "name": "Big Pickle",
         "api": {"chat-completions": {"base_url": "/inference/openai/v1"}}},
        {"id": "gpt-5", "name": "GPT-5"},
    ]
}

SESSION_RE = re.compile(r"^ses_[0-9a-f]{9}ffe[0-9A-Za-z]{14}$")

def gate_checks(body_text, headers):
    """Verify the free-tier wire shape the gateway must force."""
    out = {}
    try:
        b = json.loads(body_text)
    except Exception:
        return {"body_json": False}
    out["body_json"] = True
    out["stream"] = b.get("stream") is True
    names = set()
    for t in b.get("tools") or []:
        fn = t.get("function") if isinstance(t.get("function"), dict) else {}
        n = fn.get("name") or t.get("name")
        if n:
            names.add(n)
    out["tools_bash"] = "bash" in names
    out["tools_read"] = "read" in names
    env_ok = False
    for m in b.get("messages") or []:
        if not isinstance(m, dict):
            continue
        if m.get("role") in ("system", "developer"):
            c = m.get("content")
            text = c if isinstance(c, str) else json.dumps(c)
            if "<env>" in text and "Working directory:" in text:
                env_ok = True
    out["env_block"] = env_ok
    sess = headers.get("x-opencode-session", "")
    out["session_canonical"] = bool(SESSION_RE.match(sess))
    out["session"] = sess
    out["ua_v2_cli"] = "opencode/latest" in headers.get("user-agent", "")
    out["client_cli"] = headers.get("x-opencode-client") == "cli"
    return out


class H(http.server.BaseHTTPRequestHandler):
    def log_message(self, *a):
        pass

    def _send(self, code, obj, extra=None):
        data = json.dumps(obj).encode()
        self.send_response(code)
        self.send_header("Content-Type", "application/json")
        for k, v in (extra or {}).items():
            self.send_header(k, v)
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def do_GET(self):
        if self.path == "/zen/v1/models":
            self._send(200, MODELS)
        elif self.path == "/cdn-cgi/trace":
            body = "ip=203.0.113.99\ncolo=LAX\n"
            self.send_response(200)
            self.send_header("Content-Type", "text/plain")
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body.encode())
        else:
            self._send(404, {"error": "unknown path " + self.path})

    def do_POST(self):
        exit_tag = self.headers.get("X-MOCK-EXIT", "exitB")
        ln = int(self.headers.get("Content-Length", 0) or 0)
        body_text = self.rfile.read(ln).decode() if ln else ""
        if self.path == "/inference/openai/v1/chat/completions":
            with open("/tmp/mock-gate.log", "a") as f:
                f.write(json.dumps({"exit": exit_tag,
                                     "body": body_text[:400],
                                     "session": self.headers.get("x-opencode-session", "")}) + "\n")
            if exit_tag == "exitA":
                self._send(429,
                           {"error": {"message": "FreeUsageLimitError: free limit reached for this IP",
                                       "type": "rate_limit"}},
                           extra={"Retry-After": "60"})
            else:
                self._send(200, {
                    "id": "chatcmpl-mock",
                    "choices": [{"message": {"role": "assistant", "content": "pong"},
                                 "finish_reason": "stop"}],
                    "model": "big-pickle",
                    "_mock_exit": exit_tag,
                    "_gate": gate_checks(body_text, {k.lower(): v for k, v in self.headers.items()}),
                })
        else:
            self._send(404, {"error": "unknown path " + self.path})


if __name__ == "__main__":
    class T(socketserver.ThreadingMixIn, http.server.HTTPServer):
        daemon_threads = True
    open("/tmp/mock-gate.log", "w").close()
    srv = T(("127.0.0.1", int(os.environ.get("MOCK_PORT", "9900"))), H)
    print("mock upstream on :" + srv.server_address[1].__str__(), flush=True)
    srv.serve_forever()
