import json
import urllib.request
import urllib.error

import os
BASE = os.environ.get("SM_BASE", "http://127.0.0.1:8123")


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
            parsed = json.loads(raw) if raw else None
        except Exception:
            parsed = raw
        return e.code, parsed, dict(e.headers)


def check(label, ok, extra=""):
    print(("PASS  " if ok else "FAIL  ") + label + ("" if ok else "  -> " + str(extra)))
    if not ok:
        raise SystemExit(1)


status, instruments, _ = call("GET", "/api/assessments/instruments")
check("GET /api/assessments/instruments 200", status == 200, (status, instruments))
check("内置 PHQ-9 已发布", isinstance(instruments, list) and len(instruments) >= 1, instruments)
inst = instruments[0]
print("    量表：", inst["code"], "v" + inst["version"], inst["itemCount"], "题，满分", inst["maxTotal"])
check("题目带选项", inst["items"] and inst["items"][0]["options"], inst["items"][:1])

status, run, headers = call("POST", "/api/assessments/runs",
                            {"instrument": inst["code"], "purpose": "standalone"})
check("POST /api/assessments/runs 200", status == 200, (status, run))
token = headers.get("X-User-Token")
check("首次开一轮下发设备令牌", bool(token), headers)
run_id = run["runId"]
check("run 视图字段齐全",
      all(k in run for k in ("runId", "instrumentTitle", "maxTotal", "answers", "editable")), run.keys())

# 逐题作答：第 9 题故意答 1，验证安全通道
for item in inst["items"]:
    ordinal = 1 if item["linkId"] == "q9" else 0
    status, view, _ = call("POST", "/api/assessments/runs/%s/answers" % run_id,
                           {"linkId": item["linkId"], "ordinal": ordinal, "source": "manual"}, token)
    check("作答 %s" % item["linkId"], status == 200, (status, view))

status, bad, _ = call("POST", "/api/assessments/runs/%s/answers" % run_id,
                      {"linkId": "q1", "ordinal": 9}, token)
check("越界选项回 422", status == 422, (status, bad))

status, view, _ = call("POST", "/api/assessments/runs/%s/interpret" % run_id,
                       {"linkId": "q1", "text": "差不多每天都没什么劲"}, token)
check("自由描述映射到最高档", status == 200 and view.get("ordinal") == 3, (status, view))

status, submitted, _ = call("POST", "/api/assessments/runs/%s/submit" % run_id, None, token)
check("提交成功", status == 200 and submitted["status"] == "submitted", (status, submitted))
check("总分与档位已定", submitted["total"] == 1 and submitted["bandCode"] == "minimal", submitted)
check("第 9 题触发安全状态", submitted["safetyStatus"] == "hold", submitted)
check("提交后不可改", submitted["editable"] is False, submitted)

status, again, _ = call("POST", "/api/assessments/runs/%s/submit" % run_id, None, token)
check("重复提交回 409", status == 409, (status, again))

status, shared, _ = call("POST", "/api/assessments/runs/%s/share" % run_id, {"ttlHours": 24}, token)
check("生成一次性报告链接", status == 200 and shared.get("token"), (status, shared))

status, report, _ = call("GET", "/api/share/assessment/" + shared["token"])
check("凭链接读报告", status == 200 and report["runId"] == run_id, (status, report))
check("报告含逐题与轨迹", len(report["answers"]) == 9 and "mood" in report and "scores" in report, report.keys())

status, gone, _ = call("GET", "/api/share/assessment/" + shared["token"])
check("第二次打开回 410", status == 410, (status, gone))

status, trend, _ = call("GET", "/api/assessments/trend?days=30", None, token)
check("趋势接口", status == 200 and len(trend["points"]) == 1, (status, trend))

status, mood, _ = call("POST", "/api/assessments/mood", {"score": 4}, token)
check("独立情绪自评", status == 200 and mood["score"] == 4, (status, mood))

status, mood_bad, _ = call("POST", "/api/assessments/mood", {"score": 99}, token)
check("越界情绪分回 422", status == 422, (status, mood_bad))

status, runs, _ = call("GET", "/api/assessments/runs?limit=10", None, token)
check("我的记录", status == 200 and len(runs) == 1, (status, runs))

# 未登录访问别人的施测：换一个令牌应当 404
status, _, other_headers = call("POST", "/api/assessments/runs", {"instrument": inst["code"]})
other = other_headers.get("X-User-Token")
status, leaked, _ = call("GET", "/api/assessments/runs/" + run_id, None, other)
check("别人的施测表现为不存在", status == 404, (status, leaked))

# 后台：没有内部令牌应当 401
status, denied, _ = call("GET", "/api/internal/assessments")
check("后台量表未授权回 401", status == 401, (status, denied))

print("\n全部通过")
