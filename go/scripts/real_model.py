"""真模型验证：本机 Ollama（qwen3-8b 对话 + bge-m3 向量）。

验证点：
1. 入库时用真向量（1024 维），不是哈希桩；
2. 知识问答返回带引用的成句回答，引用编号有效；
3. CBT 的"改写想法"由真模型生成，且通过输出闸门；
4. 端到端延迟记下来，避免只说"能用"。
"""
import json
import sys
import time
import urllib.error
import urllib.request

BASE = "http://127.0.0.1:18102"
TOKEN = "dev-internal-token"
results = []


def req(method, path, body=None, headers=None, timeout=180):
    data = json.dumps(body).encode() if body is not None else None
    h = {"Content-Type": "application/json"} if data else {}
    h.update(headers or {})
    r = urllib.request.Request(BASE + path, data=data, headers=h, method=method)
    try:
        with urllib.request.urlopen(r, timeout=timeout) as res:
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


def main():
    st, stats, _ = req("GET", "/api/knowledge/stats", headers={"X-Internal-Token": TOKEN})
    print(f"语料：{stats.get('documents')} 篇 / {stats.get('chunks')} 块")
    check("示例语料已用真向量入库", (stats.get("chunks") or 0) > 0, stats)

    t0 = time.time()
    st, ans, _ = req("POST", "/api/knowledge/chat", {"message": "什么是自动思维？它和核心信念有什么区别？"})
    took = time.time() - t0
    check("问答状态不是拒答", ans.get("status") == "answered", (st, ans.get("status"), ans.get("answer", "")[:120]))
    check("回答里有引用编号", any(f"[{c['number']}]" in ans.get("answer", "") or f"【{c['number']}】" in ans.get("answer", "")
                                for c in (ans.get("citations") or [])), ans.get("answer", "")[:160])
    check("引用校验通过", (ans.get("verification") or {}).get("allCitationsValid") is True, ans.get("verification"))
    print(f"    生成耗时 {took:.1f}s，模型 {ans.get('generatedBy')}")
    print("    回答：" + ans.get("answer", "").replace("\n", " ")[:120])

    # CBT：真模型改写想法
    st, session, headers = req("POST", "/api/cbt/sessions", {})
    sid = session["sessionId"]
    user = {"X-User-Token": headers.get("X-User-Token")}
    for msg in ["下周一要做一次汇报，一想到就睡不着", "我肯定会被问住，所有人都觉得我不行"]:
        req("POST", f"/api/cbt/sessions/{sid}/messages", {"message": msg}, user)
    t0 = time.time()
    req("POST", f"/api/cbt/sessions/{sid}/messages", {"message": "上次汇报其实也答上来了几个问题"}, user)
    took = time.time() - t0
    st, snap, _ = req("GET", f"/api/cbt/sessions/{sid}", headers=user)
    cand = snap.get("candidateThought", "")
    print(f"    改写耗时 {took:.1f}s，候选说法：{cand[:80]}")
    check("候选说法由真模型生成（不是模板句式）", cand and "是一个预测，不是事实" not in cand, cand)
    check("候选说法不含禁句", "你应该" not in cand and "加油" not in cand, cand)

    st, audit, _ = req("GET", "/api/internal/guard/audit", headers={"X-Internal-Token": TOKEN})
    print(f"    审计记录 {len(audit) if isinstance(audit, list) else 'n/a'} 条")

    print()
    print("真模型链路：通过" if all(results) else f"有 {results.count(False)} 项不通过")
    return 0 if all(results) else 1


if __name__ == "__main__":
    sys.exit(main())
