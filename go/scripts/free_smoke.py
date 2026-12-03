import json
import os
import urllib.request
import urllib.error

BASE = os.environ.get("SM_BASE", "http://127.0.0.1:8130")


def call(method, path, body=None, token=None):
    data = None
    headers = {"Accept": "application/json"}
    if body is not None:
        data = json.dumps(body).encode("utf-8")
        headers["Content-Type"] = "application/json"
    if token:
        headers["X-User-Token"] = token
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


status, first, headers = call("POST", "/api/free/start")
check("走到门外", status == 200 and first.get("sessionId"), (status, first))
token = headers.get("X-User-Token")

status, said, _ = call("POST", "/api/free/%s/messages" % first["sessionId"],
                       {"message": "今天有点累，想随便聊聊"}, token)
check("门外说一句", status == 200, (status, said))

status, second, _ = call("POST", "/api/free/new", None, token)
check("开一段新的", status == 200 and second["sessionId"] != first["sessionId"], (status, second))

status, again, _ = call("POST", "/api/free/start", None, token)
check("再点门回到上一段", status == 200 and again["sessionId"] == second["sessionId"], (status, again))

status, threads, _ = call("GET", "/api/free/sessions?limit=10", None, token)
check("门外记录列表", status == 200 and len(threads) == 2, (status, threads))
titles = [t["title"] for t in threads]
check("标题取第一句我说的话", "今天有点累，想随便聊聊" in titles, titles)
check("列表带轮次与状态", all("turns" in t and "status" in t for t in threads), threads)

print("\n门外接口通过")
