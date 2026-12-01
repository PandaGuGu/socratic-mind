"""模型链路验证：桩 → 后台改配置 → 下一个请求走真适配器（假模型服务）。

验证点：
1. 没有配模型时，知识问答走桩（从证据摘句）。
2. 后台保存 baseUrl/模型后，不重启进程，下一个请求就走 HTTP 适配器。
3. 假模型返回的句子带 [1]，引用校验应通过，状态为 answered。
4. 把配置改回桩，下一个请求又回到桩。
"""
import json
import sys
import urllib.error
import urllib.request

BASE = "http://127.0.0.1:18100"
TOKEN = "dev-internal-token"


def call(method, path, body=None, headers=None):
    data = json.dumps(body).encode() if body is not None else None
    h = {"Content-Type": "application/json"} if data else {}
    h.update(headers or {})
    req = urllib.request.Request(BASE + path, data=data, headers=h, method=method)
    try:
        with urllib.request.urlopen(req, timeout=90) as res:
            return res.status, json.loads(res.read() or b"null"), dict(res.headers)
    except urllib.error.HTTPError as e:
        return e.code, json.loads(e.read() or b"null"), dict(e.headers)


def login():
    status, body, headers = call("POST", "/api/operator/login",
                                 {"username": "admin", "password": "admin-please-change"})
    assert status == 200, (status, body)
    cookie = headers.get("Set-Cookie", "").split(";")[0]
    # CSRF 在第二个 Set-Cookie 里，单独取
    cookies = headers.get("Set-Cookie")
    return cookie


def main():
    status, me, _ = call("GET", "/api/internal/operator/login-attempts", headers={"X-Internal-Token": TOKEN})
    print("internal token ok:", status)

    # 桩模式下的回答
    status, stub, _ = call("POST", "/api/knowledge/chat", {"message": "什么是自动思维？"})
    print("桩回答:", status, stub["generatedBy"], "|", stub["answer"][:36].replace("\n", " "))
    assert stub["generatedBy"].startswith("stub"), "默认应为桩"

    # 登录拿 cookie 与 csrf
    req = urllib.request.Request(BASE + "/api/operator/login",
                                 data=json.dumps({"username": "admin", "password": "admin-please-change"}).encode(),
                                 headers={"Content-Type": "application/json"}, method="POST")
    with urllib.request.urlopen(req) as res:
        raw_cookies = res.headers.get_all("Set-Cookie") or []
    cookie_header = "; ".join(c.split(";")[0] for c in raw_cookies)
    csrf = ""
    for c in raw_cookies:
        if c.startswith("sm_csrf="):
            csrf = c.split(";")[0].split("=", 1)[1]
    print("login cookies:", bool(cookie_header), "csrf:", bool(csrf))

    # 保存模型配置（指向假模型服务）
    cfg = {"config": {"mode": "http", "provider": "openai-compatible",
                      "baseUrl": "http://127.0.0.1:18999/v1", "chatModel": "fake-model",
                      "embeddingModel": "stub-hash-256", "dimension": 256, "apiKey": ""}}
    req = urllib.request.Request(BASE + "/api/internal/ai/config",
                                 data=json.dumps(cfg).encode(),
                                 headers={"Content-Type": "application/json",
                                          "Cookie": cookie_header, "X-CSRF-Token": csrf},
                                 method="PUT")
    with urllib.request.urlopen(req) as res:
        saved = json.loads(res.read())
    print("保存配置:", res.status, saved.get("baseUrl"), saved.get("modelId"))

    # 不重启，直接再问一次
    status, real, _ = call("POST", "/api/knowledge/chat", {"message": "什么是自动思维？"})
    print("改配置后:", status, real["generatedBy"], "|", real["answer"][:40])
    print("verification:", real.get("verification"))
    assert real["generatedBy"] == "fake-model", "配置改完应立即生效"
    assert real["status"] == "answered", "假模型给了带引用的句子，应判为 answered"

    # 改回桩
    cfg["config"].update({"mode": "stub", "baseUrl": ""})
    req = urllib.request.Request(BASE + "/api/internal/ai/config",
                                 data=json.dumps(cfg).encode(),
                                 headers={"Content-Type": "application/json",
                                          "Cookie": cookie_header, "X-CSRF-Token": csrf},
                                 method="PUT")
    urllib.request.urlopen(req).read()
    status, back, _ = call("POST", "/api/knowledge/chat", {"message": "什么是自动思维？"})
    print("改回桩:", status, back["generatedBy"])
    assert back["generatedBy"].startswith("stub"), "改回桩后应回到桩"

    print("\n模型链路：通过（桩 → 真适配器 → 桩，全程未重启）")


if __name__ == "__main__":
    sys.exit(main())
