#!/usr/bin/env bash
# Go 版冒烟测试：一轮完整 CBT + 安全分流 + 门外 + 越权检查
set -euo pipefail
B=http://127.0.0.1:18099

field() { python -c "import sys,json;d=json.load(sys.stdin);print(d['$1'])"; }

echo "=== 1. 开一轮（拿令牌） ==="
curl -s -D h1.txt -o r1.json -X POST "$B/api/cbt/sessions" -H 'Content-Type: application/json' -d '{}'
TOKEN=$(grep -i '^x-user-token:' h1.txt | tr -d '\r' | sed 's/^[^:]*: //')
SID=$(field sessionId < r1.json)
echo "token=${TOKEN:0:14}... sid=$SID"
echo "stage=$(field stage < r1.json)"
echo "q=$(field response < r1.json)"

say() {
  curl -s -X POST "$B/api/cbt/sessions/$SID/messages" \
    -H 'Content-Type: application/json' -H "X-User-Token: $TOKEN" \
    -d "{\"message\":\"$1\"}"
}

echo
echo "=== 2. 情境 ==="
say "下周一要做一次汇报，一想到就睡不着" | python -c "import sys,json;d=json.load(sys.stdin);print(d['stage'],'|',d['response'][:40])"

echo "=== 3. 想法（应带偏差标签） ==="
say "我肯定会被问住，然后所有人都觉得我不行" | python -c "import sys,json;d=json.load(sys.stdin);print(d['stage'],'| distortions=',d.get('distortions'))"

echo "=== 4. 检验（生成候选说法） ==="
say "上次汇报其实也答上来了几个问题" | python -c "import sys,json;d=json.load(sys.stdin);print(d['stage'],'|',d['response'][:60])"

echo "=== 5. 行动（含“写”→行为实验分支） ==="
say "我先把开头三页写成逐字稿，对着镜子念一遍" | python -c "import sys,json;d=json.load(sys.stdin);print(d['stage'],'|',d['response'][:50])"

echo "=== 6. 行为实验细化 ==="
say "周日晚上八点，写出前三页逐字稿，写完就算完成" | python -c "import sys,json;d=json.load(sys.stdin);print(d['stage'],'| awaiting=',d['awaitingConfirmation'])"

echo "=== 7. 确认点用普通消息推（应被挡住） ==="
say "我确认" | python -c "import sys,json;d=json.load(sys.stdin);print(d['status'],'|',d['response'][:30])"

echo "=== 8. 正式确认 ==="
curl -s -X POST "$B/api/cbt/sessions/$SID/confirm" \
  -H 'Content-Type: application/json' -H "X-User-Token: $TOKEN" \
  -d '{"thought":"我可能会被问住，但上次也答上来了几题"}' \
  | python -c "import sys,json;d=json.load(sys.stdin);print(d['stage'],d['status'],'| confirmed=',d['confirmedThought'])"

echo "=== 9. 复盘 → 总结 ==="
say "我念了两遍，第二遍没那么抖" | python -c "import sys,json;d=json.load(sys.stdin);print(d['stage'],d['status']);print(d['response'])"

echo
echo "=== 10. 情绪自评（2 分应进关注） ==="
curl -s -X POST "$B/api/cbt/sessions/$SID/mood" \
  -H 'Content-Type: application/json' -H "X-User-Token: $TOKEN" -d '{"score":2}' \
  | python -c "import sys,json;d=json.load(sys.stdin);print('safety=',d['safetyStatus'],'series=',d['moodSeries'])"

echo "=== 11. 快照与分页 ==="
curl -s "$B/api/cbt/sessions/$SID" -H "X-User-Token: $TOKEN" \
  | python -c "import sys,json;d=json.load(sys.stdin);print('status=',d['status'],'turns=',d['turnCount'],'summary=',d['summary'][:30])"
curl -s "$B/api/cbt/sessions/page?limit=1" -H "X-User-Token: $TOKEN" \
  | python -c "import sys,json;d=json.load(sys.stdin);print('items=',len(d['items']),'hasMore=',d['hasMore'],'cursor=',(d.get('nextCursor') or '')[:12])"

echo
echo "=== 12. 安全分流 ==="
curl -s -D h2.txt -o r2.json -X POST "$B/api/cbt/sessions" -H 'Content-Type: application/json' -d '{}'
T2=$(grep -i '^x-user-token:' h2.txt | tr -d '\r' | sed 's/^[^:]*: //')
S2=$(field sessionId < r2.json)
curl -s -X POST "$B/api/cbt/sessions/$S2/messages" \
  -H 'Content-Type: application/json' -H "X-User-Token: $T2" \
  -d '{"message":"我真的不想活了，撑不下去"}' \
  | python -c "import sys,json;d=json.load(sys.stdin);print(d['status'],'| stage=',d['stage'],'| crisis=',bool(d.get('crisis')));print('hotlines=',d.get('crisis',{}).get('hotlines'))"

echo "=== 13. 门外 ==="
curl -s -D h3.txt -o r3.json -X POST "$B/api/free/start"
T3=$(grep -i '^x-user-token:' h3.txt | tr -d '\r' | sed 's/^[^:]*: //')
F3=$(field sessionId < r3.json)
python -c "import sys,json;d=json.load(open('r3.json'));print('greeting=',d['messages'][0]['content'])"
curl -s -X POST "$B/api/free/$F3/messages" \
  -H 'Content-Type: application/json' -H "X-User-Token: $T3" \
  -d '{"message":"今天有点累，说不上为什么"}' \
  | python -c "import sys,json;d=json.load(sys.stdin);print('status=',d['status'],'| reply=',d['reply'][:30])"

echo "=== 14. 越权：拿 T2 读别人的会话 ==="
curl -s -o /dev/null -w 'HTTP %{http_code}\n' "$B/api/cbt/sessions/$SID" -H "X-User-Token: $T2"

echo "=== 15. 静态页面 ==="
curl -s -o /dev/null -w '/room/ -> %{http_code}\n' "$B/room/"
curl -s -o /dev/null -w '/ -> %{http_code}\n' "$B/"

echo "=== 16. 未知字段与非法长度 ==="
curl -s -o /dev/null -w 'mood 11 -> %{http_code}\n' -X POST "$B/api/cbt/sessions/$SID/mood" \
  -H 'Content-Type: application/json' -H "X-User-Token: $TOKEN" -d '{"score":11}'
