import json
import urllib.request
import urllib.error

import os
BASE = os.environ.get("SM_BASE", "http://127.0.0.1:8123")
COOKIE = {}


def call(method, path, body=None, token=None, csrf=None):
    data = None
    headers = {"Accept": "application/json"}
    if body is not None:
        data = json.dumps(body).encode("utf-8")
        headers["Content-Type"] = "application/json"
    if token:
        headers["X-User-Token"] = token
    if csrf:
        headers["X-CSRF-Token"] = csrf
    if COOKIE:
        headers["Cookie"] = "; ".join("%s=%s" % kv for kv in COOKIE.items())
    req = urllib.request.Request(BASE + path, data=data, headers=headers, method=method)
    try:
        with urllib.request.urlopen(req, timeout=20) as res:
            raw = res.read().decode("utf-8")
            for c in res.headers.get_all("Set-Cookie") or []:
                k, _, v = c.split(";")[0].partition("=")
                COOKIE[k] = v
            try:
                return res.status, json.loads(raw) if raw else None
            except Exception:
                return res.status, raw[:120]
    except urllib.error.HTTPError as e:
        raw = e.read().decode("utf-8")
        try:
            return e.code, json.loads(raw) if raw else None
        except Exception:
            return e.code, raw[:120]


def check(label, ok, extra=""):
    print(("PASS  " if ok else "FAIL  ") + label + ("" if ok else "  -> " + str(extra)))
    if not ok:
        raise SystemExit(1)


status, page = call("GET", "/assessment/")
check("GET /assessment/ 200", status == 200, status)
status, html = call("GET", "/report/?t=x")
check("GET /report/ 200", status == 200, status)
status, redirect = call("GET", "/assessment")
check("/assessment 重定向到目录", status == 200, status)

status, me = call("POST", "/api/operator/login", {"username": "admin", "password": "admin-please-change"})
check("后台登录", status == 200, (status, me))
status, session = call("GET", "/api/operator/me")
csrf = (session or {}).get("csrfToken")
print("    csrf:", bool(csrf))
status, overview = call("GET", "/api/internal/assessments")
check("后台量表概览", status == 200, (status, overview))
if status == 200:
    check("概览含施测行", overview["total"] >= 1 and overview["rows"], overview)
    check("概览含待签与已发布", len(overview["instruments"]) >= 1 and overview["candidates"], overview)
    run_id = overview["rows"][0]["runId"]
    status, detail = call("GET", "/api/internal/assessments/" + run_id)
    check("后台逐题明细", status == 200 and len(detail["answers"]) == 9, (status, detail))
    status, draft = call("GET", "/api/internal/assessments/instruments/phq9/draft")
    check("读当前定义", status == 200 and "phq9" in draft["json"], (status, draft))

    next_version = str(max(int(c["version"]) for c in overview["candidates"]) + 1)
    status, saved = call("POST", "/api/internal/assessments/instruments/draft",
                         {"json": draft["json"]}, csrf=csrf)
    check("保存为新版本（待签字）", status == 200 and saved["version"] == next_version, (status, saved))
    # 开发档预置签字（PSYCH_ASSESSMENT_SEED_APPROVAL 默认 true）会让新版本直接过签，
    # 这是与 Java 版一致的行为；生产该开关关闭，新版本会停在"待签字"。
    check("新版本由开发档预置签字", saved["reviewer"] == "system/seed", saved)

    status, reviewed = call("POST", "/api/internal/assessments/instruments/phq9/%s/review" % next_version,
                            {"decision": "approve", "note": "核对过题干与阈值"}, csrf=csrf)
    check("签字后立即发布", status == 200 and reviewed["published"] is True, (status, reviewed))

print("\n后台全部通过")
