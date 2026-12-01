"""后台工作流 + 权限矩阵：创建成员 → 用成员登录 → 越权被拒 → 审核通过 → 可检索。

这一条能同时验证三件容易"接口在但功能坏"的事：
1. 成员创建后真的能登录（口令摘要与 session_epoch 对得上）；
2. 四类职责不是摆设（reviewer 不能上传资料，viewer 不能写）；
3. 审核通过后文档才进检索候选集。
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


def login(username, password):
    r = urllib.request.Request(BASE + "/api/operator/login",
                               data=json.dumps({"username": username, "password": password}).encode(),
                               headers={"Content-Type": "application/json"}, method="POST")
    try:
        with urllib.request.urlopen(r) as res:
            cookies = res.headers.get_all("Set-Cookie") or []
    except urllib.error.HTTPError as e:
        return None, None, e.code
    cookie = "; ".join(c.split(";")[0] for c in cookies)
    csrf = ""
    for c in cookies:
        if c.startswith("sm_csrf="):
            csrf = c.split(";")[0].split("=", 1)[1]
    return cookie, csrf, 200


def check(label, ok, detail=""):
    results.append(bool(ok))
    print(("  " if ok else "!!") + f" {label}" + ("" if ok else f" -> {detail}"))


def main():
    admin_cookie, admin_csrf, _ = login("admin", "admin-please-change")
    admin = {"Cookie": admin_cookie, "X-CSRF-Token": admin_csrf}
    check("管理员登录", bool(admin_cookie and admin_csrf))

    # 建一个审核者与一个只读
    suffix = str(abs(hash("x")) % 10000)
    reviewer_name = "rev" + suffix
    viewer_name = "view" + suffix
    st, created, _ = req("POST", "/api/internal/members",
                         {"name": "审核者", "role": "reviewer", "username": reviewer_name,
                          "password": "Password123"}, admin)
    check("创建审核者", st == 200 and created.get("member", {}).get("role") == "reviewer", (st, created))
    req("POST", "/api/internal/members",
        {"name": "只读", "role": "viewer", "username": viewer_name, "password": "Password123"}, admin)

    r_cookie, r_csrf, code = login(reviewer_name, "Password123")
    check("审核者能登录（口令摘要与 epoch 对得上）", code == 200 and bool(r_cookie), code)
    reviewer = {"Cookie": r_cookie, "X-CSRF-Token": r_csrf}

    st, _, _ = req("GET", "/api/internal/members", headers=reviewer)
    check("审核者看不到成员管理（403）", st == 403, st)

    st, _, _ = req("POST", "/api/knowledge/documents",
                   {"title": "越权测试", "content": "# 越权\n不该被写进去。", "publish": True}, reviewer)
    check("审核者不能上传资料（403）", st == 403, st)

    st, body, _ = req("POST", "/api/internal/limits",
                      {"maxMessageChars": 2000}, reviewer)
    check("审核者也不能改限流（405/403）", st in (403, 405), st)

    # 管理员上传一篇，进入 reviewing
    st, doc, _ = req("POST", "/api/knowledge/documents",
                     {"title": "审核流程验证", "content": "# 审核流程验证\n\n## 适用范围\n\n本段只用于验证审核链路可以走通。\n\n## 要点\n\n审核通过的资料才能进入检索候选集。",
                      "publish": True, "source": "测试"}, admin)
    check("上传成功且状态为 reviewing", st == 200 and doc.get("status") == "reviewing", (st, doc))
    doc_id = doc.get("documentId")

    # 未审核前检索不到（状态不是 published）
    st, hits, _ = req("POST", "/api/knowledge/search", {"query": "审核链路", "topK": 5},
                      {"X-Internal-Token": TOKEN})
    ids = [h["documentId"] for h in hits.get("hits", [])]
    check("未审核的资料不进检索", doc_id not in ids, ids)

    # 审核者通过
    st, res, _ = req("POST", f"/api/knowledge/documents/{doc_id}/review",
                     {"decision": "approved", "note": "验证用"}, reviewer)
    check("审核者可以通过审核", st == 200 and res.get("status") == "published", (st, res))

    st, hits, _ = req("POST", "/api/knowledge/search", {"query": "审核链路", "topK": 5},
                      {"X-Internal-Token": TOKEN})
    ids = [h["documentId"] for h in hits.get("hits", [])]
    check("审核通过后可以检索到", doc_id in ids, ids)

    st, history, _ = req("GET", "/api/internal/knowledge-reviews", headers=admin)
    check("审核记录留痕（含版本与署名）",
          st == 200 and any(r.get("documentId") == doc_id and r.get("operatorName") for r in history),
          history[:2] if isinstance(history, list) else history)

    # 只读成员：能看不能写
    v_cookie, v_csrf, code = login(viewer_name, "Password123")
    viewer = {"Cookie": v_cookie, "X-CSRF-Token": v_csrf}
    st, _, _ = req("GET", "/api/internal/limits", headers=viewer)
    check("只读成员可以读", st == 200, st)
    st, _, _ = req("PUT", "/api/internal/prompts",
                   {"freeChat": "x", "knowledgeAnswer": "y", "knowledgeTopK": 4, "freeGreeting": "z"}, viewer)
    check("只读成员不能写（403）", st == 403, st)

    print()
    print("后台工作流与权限：通过" if all(results) else f"有 {results.count(False)} 项不通过")
    return 0 if all(results) else 1


if __name__ == "__main__":
    sys.exit(main())
