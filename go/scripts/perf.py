"""单边性能采集：对指定服务压固定几类请求，输出 JSON。

口径：
- 不走 Docker，两边都是本机原生进程；
- 两边都用桩（不跑真模型），只测 HTTP + 状态机 + 存储；
- 延迟用顺序请求测（p50/p95），吞吐用固定线程数测（RPS）；
- 会真实写入（开一轮、推进一轮），不是纯回环。

用法：
  python perf.py --base http://127.0.0.1:18099 --label go --out perf-go.json
"""
import argparse
import json
import statistics
import threading
import time
import urllib.error
import urllib.request

INTERNAL_TOKEN = "dev-internal-token"


def http(base, method, path, body=None, headers=None, timeout=60):
    data = json.dumps(body).encode() if body is not None else None
    h = {"Content-Type": "application/json"} if data else {}
    h.update(headers or {})
    req = urllib.request.Request(base + path, data=data, headers=h, method=method)
    try:
        with urllib.request.urlopen(req, timeout=timeout) as res:
            return res.status, res.read(), dict(res.headers)
    except urllib.error.HTTPError as e:
        return e.code, e.read(), dict(e.headers)
    except Exception as e:  # noqa: BLE001
        return 0, str(e).encode(), {}


def new_session(base):
    st, body, hdrs = http(base, "POST", "/api/cbt/sessions", {})
    if st // 100 != 2:
        return None, None, st
    return json.loads(body)["sessionId"], hdrs.get("X-User-Token") or hdrs.get("x-user-token"), st


def timed(fn, n):
    times, errors, last = [], 0, None
    for _ in range(n):
        t0 = time.perf_counter()
        status, _, _ = fn()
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
    return {
        "n": n, "errors": errors,
        "p50": round(statistics.median(times), 2),
        "p95": round(times[min(len(times) - 1, int(len(times) * 0.95))], 2),
        "mean": round(statistics.fmean(times), 2),
        "max": round(times[-1], 2),
    }


def throughput(fn, threads, seconds):
    ops, errs = [0] * threads, [0] * threads
    stop = time.perf_counter() + seconds

    def worker(idx):
        while time.perf_counter() < stop:
            status, _, _ = fn()
            if status // 100 == 2:
                ops[idx] += 1
            else:
                errs[idx] += 1
                time.sleep(0.01)  # 失败时让出 CPU，避免把配额打爆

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

    result = {"label": args.label, "base": base, "latency": {}, "throughput": {}}

    warm_sid, warm_token, _ = new_session(base)
    if warm_sid is None:
        raise SystemExit("开一轮就失败了，先确认服务可用")
    for _ in range(30):
        http(base, "GET", "/api/content")
        http(base, "GET", f"/api/cbt/sessions/{warm_sid}", headers={"X-User-Token": warm_token})

    result["latency"]["GET /api/content"] = timed(
        lambda: http(base, "GET", "/api/content"), 200)

    result["latency"]["GET /sessions/{id}"] = timed(
        lambda: http(base, "GET", f"/api/cbt/sessions/{warm_sid}",
                     headers={"X-User-Token": warm_token}), 200)

    result["latency"]["GET /sessions/page"] = timed(
        lambda: http(base, "GET", "/api/cbt/sessions/page?limit=20",
                     headers={"X-User-Token": warm_token}), 100)

    result["latency"]["GET /internal/overview"] = timed(
        lambda: http(base, "GET", "/api/internal/overview",
                     headers={"X-Internal-Token": INTERNAL_TOKEN}), 100)

    result["latency"]["POST /cbt/sessions"] = timed(
        lambda: http(base, "POST", "/api/cbt/sessions", {}), 80)

    # 推进一轮：每 4 条换一个新会话（4 条正好走到行动前，不会撞到总结只读态）
    pool = []

    def one_turn():
        if not pool or pool[-1]["used"] >= 4:
            sid, token, st = new_session(base)
            if sid is None:
                return st, b"", {}
            pool.append({"sid": sid, "token": token, "used": 0})
        cur = pool[-1]
        cur["used"] += 1
        return http(base, "POST", f"/api/cbt/sessions/{cur['sid']}/messages",
                    {"message": "下周要做一次汇报，一想到就睡不着"},
                    {"X-User-Token": cur["token"]})

    result["latency"]["POST /messages"] = timed(one_turn, 160)

    result["latency"]["POST /knowledge/search"] = timed(
        lambda: http(base, "POST", "/api/knowledge/search",
                     {"query": "自动思维和核心信念", "topK": 5},
                     {"X-Internal-Token": INTERNAL_TOKEN}), 100)

    result["throughput"]["GET /api/content"] = throughput(
        lambda: http(base, "GET", "/api/content"), 16, 6)

    def flow_iteration():
        sid, token, st = new_session(base)
        if sid is None:
            return st, b"", {}
        for msg in ["下周汇报睡不着", "我肯定会被问住", "上次也答上来几题"]:
            st, body, hdrs = http(base, "POST", f"/api/cbt/sessions/{sid}/messages",
                                  {"message": msg}, {"X-User-Token": token})
            if st // 100 != 2:
                return st, body, hdrs
        return 200, b"", {}

    result["throughput"]["一轮三步（开+3轮）"] = throughput(flow_iteration, 8, 8)

    with open(args.out, "w", encoding="utf-8") as f:
        json.dump(result, f, ensure_ascii=False, indent=2)

    print(f"[{args.label}]")
    for k, v in result["latency"].items():
        print(f"  {k:28} p50={v['p50']}ms p95={v['p95']}ms err={v['errors']}/{v['n']}")
    for k, v in result["throughput"].items():
        print(f"  {k:28} rps={v['rps']} req={v['requests']} err={v['errors']}")


if __name__ == "__main__":
    main()
