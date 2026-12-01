"""单边性能采集（连接复用版）。

之前的版本每次请求都新建 TCP 连接，Windows 上光建连就 15ms，把两边真实差距盖住了。
这里改成：每个线程一条 keep-alive 连接，顺序测延迟、并发测吞吐。

口径：
- 不走 Docker，两边都是本机原生进程；
- 两边都用桩（不跑真模型），只测 HTTP + 状态机 + 存储；
- 延迟为服务端处理时间（含一次完整的业务写入），不含建连。
"""
import argparse
import http.client
import json
import statistics
import threading
import time

INTERNAL_TOKEN = "dev-internal-token"


class Client:
    """一条长连接。urllib 每次新建连接，在 Windows 上会多出十几毫秒。"""

    def __init__(self, base):
        self.base = base.rstrip("/")
        without_scheme = self.base.split("://", 1)[1]
        host_port, _, _ = without_scheme.partition("/")
        self.host, _, self.port = host_port.partition(":")
        self.port = int(self.port or 80)
        self.conn = None

    def close(self):
        if self.conn:
            try:
                self.conn.close()
            except Exception:  # noqa: BLE001
                pass
            self.conn = None

    def request(self, method, path, body=None, headers=None, timeout=60):
        data = json.dumps(body).encode() if body is not None else None
        h = {"Content-Type": "application/json"} if data is not None else {}
        h["Connection"] = "keep-alive"
        h.update(headers or {})
        for attempt in (1, 2):
            try:
                if self.conn is None:
                    self.conn = http.client.HTTPConnection(self.host, self.port, timeout=timeout)
                self.conn.request(method, path, body=data, headers=h)
                resp = self.conn.getresponse()
                payload = resp.read()
                return resp.status, payload, dict(resp.getheaders())
            except Exception:  # noqa: BLE001
                self.close()
                if attempt == 2:
                    return 0, b"", {}
        return 0, b"", {}


def new_session(c):
    st, body, hdrs = c.request("POST", "/api/cbt/sessions", {})
    if st // 100 != 2:
        return None, None, st
    return json.loads(body)["sessionId"], hdrs.get("X-User-Token") or hdrs.get("x-user-token"), st


def timed(c, fn, n):
    times, errors, last = [], 0, None
    for _ in range(n):
        t0 = time.perf_counter()
        status, _, _ = fn(c)
        ms = (time.perf_counter() - t0) * 1000
        if status // 100 != 2:
            errors += 1
            last = status
            continue
        times.append(ms)
    times.sort()
    if not times:
        return {"n": n, "errors": errors, "lastStatus": last,
                "p50": None, "p95": None, "mean": None, "max": None}
    return {"n": n, "errors": errors,
            "p50": round(statistics.median(times), 2),
            "p95": round(times[min(len(times) - 1, int(len(times) * 0.95))], 2),
            "mean": round(statistics.fmean(times), 2),
            "max": round(times[-1], 2)}


def throughput(base, fn, threads, seconds):
    ops, errs = [0] * threads, [0] * threads
    stop = time.perf_counter() + seconds

    def worker(idx):
        c = Client(base)
        try:
            while time.perf_counter() < stop:
                status, _, _ = fn(c)
                if status // 100 == 2:
                    ops[idx] += 1
                else:
                    errs[idx] += 1
                    time.sleep(0.01)
        finally:
            c.close()

    pool = [threading.Thread(target=worker, args=(i,)) for i in range(threads)]
    for t in pool:
        t.start()
    for t in pool:
        t.join()
    total = sum(ops)
    return {"threads": threads, "seconds": seconds, "requests": total,
            "errors": sum(errs), "rps": round(total / seconds, 1)}


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--base", required=True)
    ap.add_argument("--label", required=True)
    ap.add_argument("--out", required=True)
    args = ap.parse_args()
    base = args.base.rstrip("/")

    c = Client(base)
    warm_sid, warm_token, _ = new_session(c)
    if warm_sid is None:
        raise SystemExit("开一轮就失败了，先确认服务可用")
    for _ in range(40):
        c.request("GET", "/api/content")
        c.request("GET", f"/api/cbt/sessions/{warm_sid}", headers={"X-User-Token": warm_token})

    result = {"label": args.label, "base": base, "latency": {}, "throughput": {}}
    lat = result["latency"]

    lat["GET /api/content"] = timed(c, lambda cc: cc.request("GET", "/api/content"), 300)
    lat["GET /sessions/{id}"] = timed(
        c, lambda cc: cc.request("GET", f"/api/cbt/sessions/{warm_sid}",
                                 headers={"X-User-Token": warm_token}), 300)
    lat["GET /sessions/page"] = timed(
        c, lambda cc: cc.request("GET", "/api/cbt/sessions/page?limit=20",
                                 headers={"X-User-Token": warm_token}), 200)
    lat["GET /internal/overview"] = timed(
        c, lambda cc: cc.request("GET", "/api/internal/overview",
                                 headers={"X-Internal-Token": INTERNAL_TOKEN}), 200)
    lat["POST /cbt/sessions"] = timed(c, lambda cc: cc.request("POST", "/api/cbt/sessions", {}), 100)

    pool = []

    def one_turn(cc):
        if not pool or pool[-1]["used"] >= 4:
            sid, token, st = new_session(cc)
            if sid is None:
                return st, b"", {}
            pool.append({"sid": sid, "token": token, "used": 0})
        cur = pool[-1]
        cur["used"] += 1
        return cc.request("POST", f"/api/cbt/sessions/{cur['sid']}/messages",
                          {"message": "下周要做一次汇报，一想到就睡不着"},
                          {"X-User-Token": cur["token"]})

    lat["POST /messages"] = timed(c, one_turn, 200)
    lat["POST /knowledge/search"] = timed(
        c, lambda cc: cc.request("POST", "/api/knowledge/search",
                                 {"query": "自动思维和核心信念", "topK": 5},
                                 {"X-Internal-Token": INTERNAL_TOKEN}), 200)
    c.close()

    def content_call(cc):
        return cc.request("GET", "/api/content")

    def flow_iteration(cc):
        sid, token, st = new_session(cc)
        if sid is None:
            return st, b"", {}
        for msg in ["下周汇报睡不着", "我肯定会被问住", "上次也答上来几题"]:
            st, body, hdrs = cc.request("POST", f"/api/cbt/sessions/{sid}/messages",
                                        {"message": msg}, {"X-User-Token": token})
            if st // 100 != 2:
                return st, body, hdrs
        return 200, b"", {}

    result["throughput"]["GET /api/content"] = throughput(base, content_call, 16, 6)
    result["throughput"]["一轮三步（开+3轮）"] = throughput(base, flow_iteration, 8, 8)

    with open(args.out, "w", encoding="utf-8") as f:
        json.dump(result, f, ensure_ascii=False, indent=2)

    print(f"[{args.label}]")
    for k, v in result["latency"].items():
        print(f"  {k:28} p50={v['p50']}ms p95={v['p95']}ms mean={v['mean']}ms err={v['errors']}/{v['n']}")
    for k, v in result["throughput"].items():
        print(f"  {k:28} rps={v['rps']} req={v['requests']} err={v['errors']}")


if __name__ == "__main__":
    main()
