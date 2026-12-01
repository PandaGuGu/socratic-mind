"""假模型服务：验证 OpenAI 兼容适配器与"后台改配置立刻生效"。

只实现 /v1/chat/completions 与 /v1/models，返回固定文本，便于断言。
"""
import json
import os
import sys
from http.server import BaseHTTPRequestHandler, HTTPServer


class Handler(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def do_GET(self):
        if self.path.endswith("/models"):
            body = {"data": [{"id": "fake-model"}]}
            self.send_response(200)
            self.send_header("Content-Type", "application/json")
            self.end_headers()
            self.wfile.write(json.dumps(body).encode())
            return
        self.send_response(404)
        self.end_headers()

    def do_POST(self):
        length = int(self.headers.get("Content-Length", 0))
        raw = self.rfile.read(length)
        try:
            payload = json.loads(raw)
        except json.JSONDecodeError:
            payload = {}
        messages = payload.get("messages", [])
        system = messages[0]["content"] if messages else ""
        user = messages[-1]["content"] if messages else ""
        # 回一句能通过引用校验的话：带 [1]，且与证据有关。
        bad = os.environ.get("FAKE_BAD") == "1"
        if "证据" in user:
            answer = "根据资料：自动思维是情境与情绪之间的那一层[1]。"
        elif "原想法" in user:
            answer = ("你应该加油，别担心！" if bad
                      else "「我会被问住」是一个预测，上次你也答上来了几题。")
        elif "情境" in user:
            answer = "这一轮你说了汇报前的紧张，并写下了具体的一步。"
        else:
            answer = "（假模型回声）" + user[:20]
        body = {
            "id": "chatcmpl-fake",
            "choices": [{"message": {"role": "assistant", "content": answer}}],
            "usage": {"prompt_tokens": len(system) // 4, "completion_tokens": len(answer) // 4},
        }
        data = json.dumps(body, ensure_ascii=False).encode()
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)


if __name__ == "__main__":
    port = int(sys.argv[1]) if len(sys.argv) > 1 else 18999
    HTTPServer(("127.0.0.1", port), Handler).serve_forever()
