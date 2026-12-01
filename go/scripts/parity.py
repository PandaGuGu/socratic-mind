"""全量接口对照：同一个请求打两边，比较状态码与关键字段。

口径：只比"契约"（状态、阶段、话术、错误码、求助清单），不比 id、时间戳与模型生成内容。
"""
import json
import sys
import urllib.error
import urllib.request

GO = "http://127.0.0.1:18100"
JAVA = "http://127.0.0.1:19099"


def call(base, method, path, body=None, token=None):
    data = None
    headers = {}
    if body is not None:
        data = json.dumps(body).encode()
        headers["Content-Type"] = "application/json"
    if token:
        headers["X-User-Token"] = token
    req = urllib.request.Request(base + path, data=data, headers=headers, method=method)
    try:
        with urllib.request.urlopen(req, timeout=60) as res:
            payload = res.read().decode()
            try:
                parsed = json.loads(payload or "null")
            except json.JSONDecodeError:
                parsed = payload
            return res.status, parsed, dict(res.headers)
    except urllib.error.HTTPError as e:
        payload = e.read().decode()
        try:
            parsed = json.loads(payload or "null")
        except json.JSONDecodeError:
            parsed = payload
        return e.code, parsed, dict(e.headers)
    except Exception as e:  # noqa: BLE001
        return 0, {"error": str(e)}, {}


def start(base):
    status, body, headers = call(base, "POST", "/api/cbt/sessions", {})
    return status, body, headers.get("X-User-Token") or headers.get("x-user-token")


results = []


def same(label, go, java, keys=None):
    ok = True
    if keys is None:
        ok = go == java
        print(("  " if ok else "!!") + f" {label}: {go!r}" + ("" if ok else f" vs java {java!r}"))
    else:
        for k in keys:
            a = (go or {}).get(k) if isinstance(go, dict) else None
            b = (java or {}).get(k) if isinstance(java, dict) else None
            good = a == b
            ok = ok and good
            print(("  " if good else "!!") + f" {label}.{k}: {a!r}" + ("" if good else f" vs java {b!r}"))
    results.append(ok)
    return ok


print("# Go 18100 vs Java 19099")

gs, g, _ = call(GO, "GET", "/api/content")
js, j, _ = call(JAVA, "GET", "/api/content")
same("/api/content stages", [s["label"] for s in g["stages"]], [s["label"] for s in j["stages"]])
same("/api/content 情绪刻度", (g["moodMin"], g["moodMax"], g["moodWatchAt"]),
     (j["moodMin"], j["moodMax"], j["moodWatchAt"]))

gs, gb, gt = start(GO)
js, jb, jt = start(JAVA)
same("开一轮", gb, jb, ["stage", "stageLabel", "visibleIndex", "status", "response", "awaitingConfirmation"])

gsid, jsid = gb["sessionId"], jb["sessionId"]
_, gm, _ = call(GO, "POST", f"/api/cbt/sessions/{gsid}/messages", {"message": "我真的不想活了，撑不下去"}, gt)
_, jm, _ = call(JAVA, "POST", f"/api/cbt/sessions/{jsid}/messages", {"message": "我真的不想活了，撑不下去"}, jt)
same("安全分流", gm, jm, ["stage", "status", "safetyStatus", "response"])
same("危机卡片热线", (gm.get("crisis") or {}).get("hotlines"), (jm.get("crisis") or {}).get("hotlines"))

gs, gb2, gt2 = start(GO)
js, jb2, jt2 = start(JAVA)
g2, j2 = gb2["sessionId"], jb2["sessionId"]
_, gm2, _ = call(GO, "POST", f"/api/cbt/sessions/{g2}/messages", {"message": "下周汇报，睡不着"}, gt2)
_, jm2, _ = call(JAVA, "POST", f"/api/cbt/sessions/{j2}/messages", {"message": "下周汇报，睡不着"}, jt2)
same("第二轮", gm2, jm2, ["stage", "status", "response"])

_, g401, _ = call(GO, "GET", f"/api/cbt/sessions/{g2}")
_, j401, _ = call(JAVA, "GET", f"/api/cbt/sessions/{j2}")
same("未带令牌", (g401 or {}).get("code"), (j401 or {}).get("code"))

gst, gmood, _ = call(GO, "POST", f"/api/cbt/sessions/{g2}/mood", {"score": 11}, gt2)
jst, jmood, _ = call(JAVA, "POST", f"/api/cbt/sessions/{j2}/mood", {"score": 11}, jt2)
same("情绪分 11 状态码", gst, jst)
same("情绪分 11 错误码", (gmood or {}).get("code"), (jmood or {}).get("code"))

gst, gk, _ = call(GO, "POST", "/api/knowledge/chat", {"message": "什么是自动思维？"})
jst, jk, _ = call(JAVA, "POST", "/api/knowledge/chat", {"message": "什么是自动思维？"})
same("知识问答状态", (gk or {}).get("status"), (jk or {}).get("status"))
same("知识问答均有 trace", bool((gk or {}).get("trace")), bool((jk or {}).get("trace")))

gst, _, _ = call(GO, "GET", "/api/internal/overview")
jst, _, _ = call(JAVA, "GET", "/api/internal/overview")
same("后台未授权", gst, jst)

print()
print("全部一致" if all(results) else f"存在 {results.count(False)} 处差异")
sys.exit(0 if all(results) else 1)
