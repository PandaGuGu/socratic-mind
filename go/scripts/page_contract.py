"""页面契约检查：按每个后台页面真实发送的请求体与读取的字段跑一遍。

为什么不是"路由 200 就算过"：页面读的是 view.limits / view.definition / history[].version，
返回裸对象照样 200，但页面显示 undefined——那才是真的坏。
"""
import json
import sys
import urllib.error
import urllib.request

BASE = "http://127.0.0.1:18100"
TOKEN = "dev-internal-token"
results = []


def req(method, path, body=None, headers=None):
    data = json.dumps(body).encode() if body is not None else None
    h = {"Content-Type": "application/json"} if data else {}
    h.update(headers or {})
    r = urllib.request.Request(BASE + path, data=data, headers=h, method=method)
    try:
        with urllib.request.urlopen(r, timeout=40) as res:
            return res.status, json.loads(res.read() or b"null"), res.headers
    except urllib.error.HTTPError as e:
        raw = e.read()
        try:
            return e.code, json.loads(raw or b"null"), e.headers
        except json.JSONDecodeError:
            return e.code, raw.decode(errors="replace"), e.headers


def check(label, ok, detail=""):
    results.append(bool(ok))
    print(("  " if ok else "!!") + f" {label}" + ("" if ok else f" -> {detail}"))


def login():
    r = urllib.request.Request(BASE + "/api/operator/login",
                               data=json.dumps({"username": "admin",
                                                "password": "admin-please-change"}).encode(),
                               headers={"Content-Type": "application/json"}, method="POST")
    with urllib.request.urlopen(r) as res:
        cookies = res.headers.get_all("Set-Cookie") or []
    cookie = "; ".join(c.split(";")[0] for c in cookies)
    csrf = ""
    for c in cookies:
        if c.startswith("sm_csrf="):
            csrf = c.split(";")[0].split("=", 1)[1]
    return cookie, csrf


def main():
    cookie, csrf = login()
    auth = {"Cookie": cookie, "X-CSRF-Token": csrf}

    print("\n# settings.html")
    st, body, _ = req("GET", "/api/internal/limits", headers={"X-Internal-Token": TOKEN})
    check("limits 返回 view.limits", isinstance(body, dict) and isinstance(body.get("limits"), dict), body)
    check("limits 带 version", (body.get("limits") or {}).get("version", 0) >= 1, body.get("limits"))
    payload = dict(body["limits"])
    payload.update({"maxMessageChars": 2000, "updatedBy": "页面契约"})
    st, saved, _ = req("PUT", "/api/internal/limits", payload, auth)
    check("保存限流返回 saved.version", st == 200 and isinstance(saved.get("version"), int),
          (st, saved))

    st, body, _ = req("GET", "/api/internal/prompts", headers={"X-Internal-Token": TOKEN})
    check("prompts 带 persisted / knowledgeTopK",
          "persisted" in body and isinstance(body.get("knowledgeTopK"), int), body)
    st, saved, _ = req("PUT", "/api/internal/prompts",
                       {"freeChat": body["freeChat"], "knowledgeAnswer": body["knowledgeAnswer"],
                        "knowledgeTopK": body["knowledgeTopK"], "freeGreeting": body["freeGreeting"],
                        "updatedBy": "页面契约"}, auth)
    check("保存话术返回 saved.version", st == 200 and isinstance(saved.get("version"), int), (st, saved))

    st, body, _ = req("GET", "/api/internal/safety/rules", headers={"X-Internal-Token": TOKEN})
    check("safety 返回 definition.rules", isinstance((body.get("definition") or {}).get("rules"), list), body)
    check("safety 返回 cases 数", isinstance(body.get("cases"), int), body)
    rules = body["definition"]
    st, saved, _ = req("PUT", "/api/internal/safety/rules",
                       {"version": rules["version"], "updatedBy": "页面契约",
                        "rules": rules["rules"]}, auth)
    check("保存规则返回 version 与 cases",
          st == 200 and isinstance(saved.get("version"), int) and isinstance(saved.get("cases"), list),
          (st, saved if st != 200 else "cases missing"))

    st, hist, _ = req("GET", "/api/internal/config/history", headers={"X-Internal-Token": TOKEN})
    entry = (hist.get("limits") or [{}])[0]
    check("history 是对象数组（version/updatedAt/updatedBy）",
          isinstance(entry, dict) and "version" in entry and "updatedBy" in entry, entry)

    print("\n# flow.html")
    st, view, _ = req("GET", "/api/internal/flow", headers={"X-Internal-Token": TOKEN})
    check("flow.definition.stages", isinstance((view.get("definition") or {}).get("stages"), dict), view.keys())
    check("flow.canvasId / canvases", bool(view.get("canvasId")) and isinstance(view.get("canvases"), list),
          (view.get("canvasId"), type(view.get("canvases"))))
    check("flow.rules.allowedNext", isinstance((view.get("rules") or {}).get("allowedNext"), dict), view.get("rules"))
    check("flow.draftUnpublished / publishedVersion",
          "draftUnpublished" in view and isinstance(view.get("publishedVersion"), int), view.keys())
    defn = view["definition"]
    st, saved, _ = req("PUT", "/api/internal/flow",
                       {"canvasId": view["canvasId"], "definition": defn, "updatedBy": "页面契约"}, auth)
    check("保存草稿（包一层 definition）", st == 200 and saved.get("definition", {}).get("version") == defn["version"],
          (st, saved))
    st, saved, _ = req("PUT", "/api/internal/flow/publish",
                       {"canvasId": view["canvasId"], "updatedBy": "页面契约"}, auth)
    check("发布返回新版本", st == 200 and saved.get("publishedVersion", 0) > view["publishedVersion"], (st, saved))
    st, saved, _ = req("PUT", "/api/internal/flow/messages",
                       {"canvasId": view["canvasId"], "updatedBy": "页面契约",
                        "messages": {"stage_ended": "这一轮已经结束了。如果想继续，开一轮新的。"}}, auth)
    check("保存话术后 definition.version 递增",
          st == 200 and saved.get("definition", {}).get("version", 0) > defn["version"], (st, saved))

    print("\n# policy（settings 页下半部分）")
    st, view, _ = req("GET", "/api/internal/policy", headers={"X-Internal-Token": TOKEN})
    check("policy 返回 view.policy / hints",
          isinstance(view.get("policy"), dict) and isinstance(view.get("hints"), list), view.keys())
    st, res, _ = req("POST", "/api/internal/policy/test",
                     {"profile": "cbt_balance", "text": "你应该加油", "source": ""},
                     {"X-Internal-Token": TOKEN})
    check("策略测试返回 ok/guarded/novelty/violations",
          all(k in res for k in ("ok", "guarded", "novelty", "violations")), res)
    check("禁句被拦下", res.get("ok") is False and len(res.get("violations") or []) >= 1, res)

    print("\n# eval.js / members.js / lexicon.js")
    st, summary, _ = req("GET", "/api/internal/eval/summary", headers={"X-Internal-Token": TOKEN})
    check("评测摘要字段", all(k in summary for k in ("total", "answeredRate", "p50LatencyMs", "byStatus")),
          summary)
    st, members, _ = req("GET", "/api/internal/members", headers=auth)
    check("成员列表 200 且数组", st == 200 and isinstance(members, list), (st, members))
    st, lex, _ = req("GET", "/api/internal/lexicon", headers={"X-Internal-Token": TOKEN})
    check("词库返回 entries", isinstance(lex.get("entries"), list) and len(lex["entries"]) > 0, type(lex))
    st, res, _ = req("POST", "/api/internal/lexicon/validate",
                     {"entries": [{"scope": "in", "category": "x", "action": "block", "word": "加微信"}]},
                     {"X-Internal-Token": TOKEN})
    check("词库校验返回 ok/errors", "ok" in res and "errors" in res, res)

    print("\n# accounts.js / knowledge.js / review.js / record.js / ai.js")
    st, acc, _ = req("GET", "/api/internal/accounts", headers=auth)
    check("账号视图 {total,active,withoutSessions,rows}",
          all(k in acc for k in ("total", "active", "withoutSessions", "rows")), acc)
    if acc.get("rows"):
        row = acc["rows"][0]
        check("账号行带 sessions / attention", "sessions" in row and "attention" in row, row)

    st, docs, _ = req("GET", "/api/knowledge/documents", headers={"X-Internal-Token": TOKEN})
    check("知识文档列表含 needsReview",
          st == 200 and isinstance(docs, list) and (not docs or "needsReview" in docs[0]),
          docs[:1] if isinstance(docs, list) else docs)

    st, rev, _ = req("GET", "/api/internal/reviews", headers=auth)
    check("审核视图 {rows,pending,pendingSessions}",
          all(k in rev for k in ("rows", "pending", "pendingSessions")), rev)

    st, sess, _ = req("GET", "/api/internal/sessions", headers={"X-Internal-Token": TOKEN})
    check("会话列表是数组且带 stageLabel",
          isinstance(sess, list) and (not sess or "stageLabel" in sess[0]),
          sess[:1] if isinstance(sess, list) else sess)
    if sess:
        st, detail, _ = req("GET", "/api/internal/sessions/" + sess[0]["sessionId"],
                            headers={"X-Internal-Token": TOKEN})
        check("会话详情含 trace / branches",
              isinstance(detail.get("trace"), list) and isinstance(detail.get("branches"), list), detail.keys())

    st, ai, _ = req("GET", "/api/internal/ai", headers={"X-Internal-Token": TOKEN})
    check("模型视图 provider/chatModel/dimension",
          all(k in ai for k in ("provider", "chatModel", "dimension")), ai)

    print()
    print("页面契约全部通过" if all(results) else f"有 {results.count(False)} 项不通过")
    return 0 if all(results) else 1


if __name__ == "__main__":
    sys.exit(main())
