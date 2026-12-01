"""多实例共享 + 数据量压测。

多实例：两个进程、同一个 SQLite 文件。
  - 在 A 注册的账号能在 B 登录（账号表共享）
  - 在 A 登录的后台会话能在 B 直接用（会话落库，不是签名 cookie）
  - 限流计数共享：A/B 交替发消息，总量超限就该被拦（之前是进程内计数，多实例各算各的）

压测：灌入约 1,500 个块，量检索延迟与内存。
"""
import json
import statistics
import sys
import time
import urllib.error
import urllib.request

A = "http://127.0.0.1:18100"
B = "http://127.0.0.1:18101"
TOKEN = "dev-internal-token"
results = []


def req(base, method, path, body=None, headers=None):
    data = json.dumps(body).encode() if body is not None else None
    h = {"Content-Type": "application/json"} if data else {}
    h.update(headers or {})
    r = urllib.request.Request(base + path, data=data, headers=h, method=method)
    try:
        with urllib.request.urlopen(r, timeout=120) as res:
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


def login(base):
    r = urllib.request.Request(base + "/api/operator/login",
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


def multi_instance():
    print("# 多实例（共享一个 SQLite）")
    email = f"multi{int(time.time())}@example.com"
    st, acc, _ = req(A, "POST", "/api/auth/register",
                     {"email": email, "password": "password123"})
    check("A 注册成功", st == 200, (st, acc))
    st, logged, _ = req(B, "POST", "/api/auth/login",
                        {"email": email, "password": "password123"})
    check("B 能用同一账号登录（账号表共享）", st == 200 and logged.get("account"), (st, logged))

    admin_a = login(A)
    st, ov, _ = req(B, "GET", "/api/internal/overview", headers=admin_a)
    check("B 直接复用 A 的后台会话（会话落库）", st == 200 and "sessions" in ov, (st, ov))

    # 限流共享：把每用户每分钟消息数压到 3，然后 A/B 交替发 4 条
    st, view, _ = req(A, "GET", "/api/internal/limits", headers={"X-Internal-Token": TOKEN})
    lim = view["limits"]
    lim["messagesPerMinute"] = 3
    st, _, _ = req(A, "PUT", "/api/internal/limits", lim, admin_a)
    check("把每分钟消息数压到 3", st == 200, st)

    st, sess, headers = req(A, "POST", "/api/cbt/sessions", {})
    sid = sess["sessionId"]
    user = {"X-User-Token": headers.get("X-User-Token")}
    codes = []
    for i, base in enumerate([A, B, A, B]):
        st, body, _ = req(base, "POST", f"/api/cbt/sessions/{sid}/messages",
                          {"message": f"第 {i+1} 句"}, user)
        codes.append(st)
    check("A/B 交替也共享同一份配额（第 4 条被拦）",
          codes[:3] == [200, 200, 200] and codes[3] == 429, codes)

    lim["messagesPerMinute"] = 60
    req(A, "PUT", "/api/internal/limits", lim, admin_a)


def seed_documents():
    print("\n# 数据量：灌入语料")
    started = time.time()
    total_chunks = 0
    for i in range(150):
        body = {
            "title": f"压力测试资料 {i}",
            "publish": True,
            "source": "压测",
            "content": "\n\n".join(
                [f"# 压力测试资料 {i}", f"## 第 {i} 节"]
                + [f"第 {i}-{j} 段：这一段用于验证检索在较大语料下的延迟与排序稳定性。"
                   f"主题词包括自动思维、核心信念、行为实验、认知重构。"
                   for j in range(8)]
            ),
        }
        st, res, _ = req(A, "POST", "/api/knowledge/documents", body,
                         {"X-Internal-Token": TOKEN})
        if st == 200:
            total_chunks += res.get("childChunks", 0)
    # 上传默认进 reviewing；审核通过后才进检索候选集
    admin = login(A)
    st, docs, _ = req(A, "GET", "/api/knowledge/documents", headers={"X-Internal-Token": TOKEN})
    approved = 0
    for d in docs:
        if d.get("status") == "reviewing":
            st, _, _ = req(A, "POST", f"/api/knowledge/documents/{d['id']}/review",
                           {"decision": "approved"}, admin)
            if st == 200:
                approved += 1
    elapsed = time.time() - started
    st, stats, _ = req(A, "GET", "/api/knowledge/stats", headers={"X-Internal-Token": TOKEN})
    print(f"    灌入 {stats.get('documents')} 篇 / {stats.get('chunks')} 块，"
          f"审核通过 {approved} 篇，耗时 {elapsed:.1f}s")
    check("语料规模达到预期（>500 块）", (stats.get("chunks") or 0) > 500, stats)
    check("压测语料已发布", (stats.get("byStatus") or {}).get("published", 0) >= 150, stats.get("byStatus"))
    return stats


def latency():
    print("\n# 检索延迟（20 次查询）")
    query = "自动思维和核心信念有什么区别"
    times = []
    for _ in range(20):
        t0 = time.time()
        st, res, _ = req(A, "POST", "/api/knowledge/search", {"query": query, "topK": 5})
        times.append((time.time() - t0) * 1000)
        if st != 200:
            check("检索失败", False, (st, res))
            return
    times.sort()
    p50 = statistics.median(times)
    p95 = times[int(len(times) * 0.95) - 1]
    print(f"    p50={p50:.0f}ms p95={p95:.0f}ms max={times[-1]:.0f}ms")
    check("p95 在 500ms 以内", p95 < 500, f"{p95:.0f}ms")
    st, res, _ = req(A, "POST", "/api/knowledge/chat", {"message": query})
    check("大语料下问答仍可用", st == 200 and res.get("trace"), (st, res.get("status")))
    st, search, _ = req(A, "POST", "/api/knowledge/search", {"query": "压力测试资料 42", "topK": 3})
    titles = [h.get("title", "") for h in search.get("hits", [])]
    check("能召回到压测语料", any("压力测试" in t for t in titles), titles)


if __name__ == "__main__":
    multi_instance()
    seed_documents()
    latency()
    print()
    print("多实例与规模：通过" if all(results) else f"有 {results.count(False)} 项不通过")
    sys.exit(0 if all(results) else 1)
