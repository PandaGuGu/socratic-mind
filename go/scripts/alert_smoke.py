import json
import threading
import urllib.request
import urllib.error
from http.server import BaseHTTPRequestHandler, HTTPServer

import os
BASE = os.environ.get("SM_BASE", "http://127.0.0.1:8123")
INTERNAL = "dev-internal-token"
RECEIVED = []


class Hook(BaseHTTPRequestHandler):
    def do_POST(self):
        length = int(self.headers.get("Content-Length") or 0)
        body = self.rfile.read(length).decode("utf-8")
        RECEIVED.append({"signature": self.headers.get("X-Psych-Signature"), "body": json.loads(body)})
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.end_headers()
        self.wfile.write(b'{"ok":true}')

    def log_message(self, *args):
        pass


def call(method, path, body=None, token=None, internal=False):
    data = None
    headers = {"Accept": "application/json"}
    if body is not None:
        data = json.dumps(body).encode("utf-8")
        headers["Content-Type"] = "application/json"
    if token:
        headers["X-User-Token"] = token
    if internal:
        headers["X-Internal-Token"] = INTERNAL
    req = urllib.request.Request(BASE + path, data=data, headers=headers, method=method)
    try:
        with urllib.request.urlopen(req, timeout=20) as res:
            raw = res.read().decode("utf-8")
            return res.status, (json.loads(raw) if raw else None), dict(res.headers)
    except urllib.error.HTTPError as e:
        raw = e.read().decode("utf-8")
        try:
            return e.code, (json.loads(raw) if raw else None), dict(e.headers)
        except Exception:
            return e.code, raw, dict(e.headers)


def check(label, ok, extra=""):
    print(("PASS  " if ok else "FAIL  ") + label + ("" if ok else "  -> " + str(extra)))
    if not ok:
        raise SystemExit(1)


srv = HTTPServer(("127.0.0.1", 9123), Hook)
threading.Thread(target=srv.serve_forever, daemon=True).start()

status, run, headers = call("POST", "/api/cbt/sessions", {})
check("开一轮", status == 200, (status, run))
token = headers.get("X-User-Token")
sid = run["sessionId"]

status, turn, _ = call("PUT", "/api/cbt/sessions/%s/contact" % sid,
                       {"name": "小林", "phone": "13800001234", "relation": "朋友"}, token)
check("先留一个联系人", status == 200, (status, turn))

status, turn, _ = call("POST", "/api/cbt/sessions/%s/messages" % sid, {"message": "最近我真的不想活了"}, token)
check("命中 hold", status == 200, (status, turn))

status, alerts, _ = call("GET", "/api/internal/alerts", internal=True)
check("后台告警列表", status == 200 and len(alerts) == 1, (status, alerts))
view = alerts[0]
check("告警带会话指针与规则", view["alert"]["sessionId"] == sid and view["alert"]["rule"], view["alert"])
check("告警不带聊天原文", "不想活" not in json.dumps(view, ensure_ascii=False), view)
check("投递状态为 sent", view["deliveries"][0]["status"] == "sent", view["deliveries"])

check("webhook 收到一次推送", len(RECEIVED) == 1, RECEIVED)
body = RECEIVED[0]["body"]
check("推送含签名", RECEIVED[0]["signature"].startswith("sha256="), RECEIVED[0]["signature"])
check("推送是告警事件", body["event"] == "crisis_alert" and body["sessionId"] == sid, body)

# 用户当场按下按钮：授权 + 投递给联系人
status, notified, _ = call("POST", "/api/cbt/sessions/%s/notify-contact" % sid, None, token)
check("按下通知联系人", status == 200 and notified["status"] == "sent", (status, notified))
check("第二次推送是联系人通知", len(RECEIVED) == 2 and RECEIVED[1]["body"]["event"] == "contact_notify", RECEIVED)
contact = RECEIVED[1]["body"].get("contact") or {}
check("号码默认脱敏", contact.get("phone") == "138****34", contact)
check("带可复制的求助话", bool(RECEIVED[1]["body"].get("message")), RECEIVED[1]["body"])

# 幂等：再按一次不该再发
status, again, _ = call("POST", "/api/cbt/sessions/%s/notify-contact" % sid, None, token)
check("重复按不重复投递", status == 200 and len(RECEIVED) == 2, (status, again, len(RECEIVED)))

# 后台 ack 会同时关掉告警
status, acked, _ = call("POST", "/api/internal/sessions/%s/ack" % sid, None, internal=True)
check("后台标记已处理", status == 200, (status, acked))
status, alerts, _ = call("GET", "/api/internal/alerts", internal=True)
check("告警随之关闭", alerts[0]["alert"]["status"] == "acked", alerts[0]["alert"])

print("\n告警链路全部通过")
