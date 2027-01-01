"""Made-up test upstream (test/container): every POST gets one reply of the model it asked for.
The reply ends with the last word of the prompt, as a prompt that asks for one word wants.
A prompt with the word TOOLS:a,b is answered with a Bash tool call of each of those ids."""
import http.server
import itertools
import json
import sys

number = itertools.count(1)


class Handler(http.server.BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def do_POST(self):
        asked = json.loads(self.rfile.read(int(self.headers.get("Content-Length") or 0)) or b"{}")
        prompt = str((asked.get("messages") or [{}])[-1].get("content") or "nothing")
        ids = [w[6:].split(",") for w in prompt.split() if w.startswith("TOOLS:")]
        content = [{"type": "tool_use", "id": i, "name": "Bash", "input": {"command": "echo made-up " + i}} for i in (ids[0] if ids else [])]
        content = content or [{"type": "text", "text": "A made-up reply from the test upstream. " + prompt.split()[-1]}]
        body = json.dumps({
            "id": f"msg_made_up_{next(number)}", "type": "message", "role": "assistant",
            "model": asked.get("model", "claude-fake-1"),
            "content": content,
            "stop_reason": "tool_use" if ids else "end_turn", "stop_sequence": None,
            "usage": {"input_tokens": 12, "output_tokens": 9},
        }).encode()
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def log_message(self, fmt, *args):
        pass


http.server.ThreadingHTTPServer(("127.0.0.1", int(sys.argv[1])), Handler).serve_forever()
