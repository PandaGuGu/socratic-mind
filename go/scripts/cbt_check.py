import json
import urllib.request

B = "http://127.0.0.1:18100"


def call(method, path, body=None, token=None):
    data = json.dumps(body).encode() if body is not None else None
    headers = {"Content-Type": "application/json"} if data else {}
    if token:
        headers["X-User-Token"] = token
    req = urllib.request.Request(B + path, data=data, headers=headers, method=method)
    with urllib.request.urlopen(req, timeout=30) as res:
        return json.loads(res.read() or b"null"), dict(res.headers)


r, h = call("POST", "/api/cbt/sessions", {})
sid = r["sessionId"]
token = h.get("X-User-Token")
print("start:", r["stage"], r["status"])

for msg in ["下周汇报睡不着", "我肯定会被问住", "上次也答上来几题",
            "我先把开头三页写成逐字稿", "周日八点写前三页"]:
    r, _ = call("POST", f"/api/cbt/sessions/{sid}/messages", {"message": msg}, token)
    print(f"  {msg} -> {r['stage']} awaiting={r['awaitingConfirmation']}")

r, _ = call("POST", f"/api/cbt/sessions/{sid}/messages", {"message": "我确认"}, token)
print("blocked:", r["status"])

r, _ = call("POST", f"/api/cbt/sessions/{sid}/confirm",
            {"thought": "我可能会被问住，但上次也答上来了"}, token)
print("confirmed:", r["stage"], r["status"], "| thought=", r["confirmedThought"])

r, _ = call("POST", f"/api/cbt/sessions/{sid}/messages", {"message": "我念了两遍，没那么抖"}, token)
print("final:", r["stage"], r["status"])
print("summary:", r["response"][:80].replace("\n", " "))
