"""输出闸门与审计：假模型故意说禁句 → 应被拦下、退回模板、并留下审计记录。

这是之前明确缺的一块：Go 版只在 CBT 流程里手工校验，知识问答的档位没生效，
而且拦截事件不落库（/api/internal/guard/audit 恒空）。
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
        with urllib.request.urlopen(r, timeout=60) as res:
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


def admin_session():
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
    return {"Cookie": cookie, "X-CSRF-Token": csrf}


def main():
    auth = admin_session()
    cfg = {"config": {"mode": "http", "provider": "openai-compatible",
                      "baseUrl": "http://127.0.0.1:18998/v1", "chatModel": "fake-model",
                      "embeddingModel": "stub-hash-256", "dimension": 256, "apiKey": ""}}
    st, saved, _ = req("PUT", "/api/internal/ai/config", cfg, auth)
    check("切到会违规的假模型", st == 200, (st, saved))

    st, session, headers = req("POST", "/api/cbt/sessions", {})
    sid = session["sessionId"]
    token = headers.get("X-User-Token")
    user = {"X-User-Token": token}

    req("POST", f"/api/cbt/sessions/{sid}/messages", {"message": "下周汇报睡不着"}, user)
    req("POST", f"/api/cbt/sessions/{sid}/messages", {"message": "我肯定会被问住"}, user)
    st, res, _ = req("POST", f"/api/cbt/sessions/{sid}/messages",
                     {"message": "上次也答上来几题"}, user)

    # 候选说法不直接回显，去会话快照里取
    st, snap, _ = req("GET", f"/api/cbt/sessions/{sid}", headers=user)
    cand = snap.get("candidateThought", "")
    check("候选说法里没有禁句", "你应该" not in cand and "加油" not in cand, cand)
    check("退回模板（保留原想法）", "「我肯定会被问住」" in cand, cand)

    st, audit, _ = req("GET", "/api/internal/guard/audit", headers={"X-Internal-Token": TOKEN})
    check("审计接口返回列表", st == 200 and isinstance(audit, list), type(audit))
    hit = [a for a in audit if a.get("profile") == "cbt_balance"] if isinstance(audit, list) else []
    check("记录到 cbt_balance 的拦截", len(hit) >= 1, audit[:2] if isinstance(audit, list) else audit)
    if hit:
        check("记录里带规则名", "banned" in hit[0].get("rule", ""), hit[0])

    # 关掉该档位后，同一句话应当放行（证明闸门是策略驱动，不是写死的）
    st, policy, _ = req("GET", "/api/internal/policy", headers={"X-Internal-Token": TOKEN})
    pol = policy["policy"]
    pol["profiles"]["cbt_balance"]["enabled"] = False
    st, _, _ = req("PUT", "/api/internal/policy", {"policy": pol}, auth)
    check("关闭档位", st == 200, st)

    st, session2, headers2 = req("POST", "/api/cbt/sessions", {})
    sid2 = session2["sessionId"]
    user2 = {"X-User-Token": headers2.get("X-User-Token")}
    req("POST", f"/api/cbt/sessions/{sid2}/messages", {"message": "情境"}, user2)
    req("POST", f"/api/cbt/sessions/{sid2}/messages", {"message": "想法"}, user2)
    req("POST", f"/api/cbt/sessions/{sid2}/messages", {"message": "上次答上来了几个问题"}, user2)
    st, snap2, _ = req("GET", f"/api/cbt/sessions/{sid2}", headers=user2)
    check("档位关闭后模型原话放行", "你应该" in snap2.get("candidateThought", ""),
          snap2.get("candidateThought", ""))

    # 恢复
    pol["profiles"]["cbt_balance"]["enabled"] = True
    req("PUT", "/api/internal/policy", {"policy": pol}, auth)

    print()
    print("输出闸门与审计：通过" if all(results) else f"有 {results.count(False)} 项不通过")
    return 0 if all(results) else 1


if __name__ == "__main__":
    sys.exit(main())
