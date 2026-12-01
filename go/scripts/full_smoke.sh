#!/usr/bin/env bash
set -uo pipefail
B=http://127.0.0.1:18100
T="X-Internal-Token: dev-internal-token"
J="Content-Type: application/json"
f() { python -c "import sys,json;d=json.load(sys.stdin);print($1)" 2>/dev/null || echo "PARSE_ERR"; }

echo "=== overview ==="
curl -s $B/api/internal/overview -H "$T" | f "d['sessions'],d['stageCount'],d['ai']['mode'],d['accounts']"

echo "=== 知识库统计 ==="
curl -s $B/api/knowledge/stats -H "$T" | f "d['documents'],d['chunks'],d['byStatus']"

echo "=== 知识问答（应命中 seed 语料） ==="
curl -s -X POST $B/api/knowledge/chat -H "$J" -d '{"message":"什么是自动思维？"}' \
  | python -c "import sys,json;d=json.load(sys.stdin);print(d['status'],'|',d['answer'][:60]);print('trace=',d['trace']);print('citations=',len(d.get('citations') or []))"

echo "=== 知识检索 ==="
curl -s -X POST $B/api/knowledge/search -H "$J" -d '{"query":"自动思维 认知模型","topK":3}' \
  | python -c "import sys,json;d=json.load(sys.stdin);print('hits=',len(d['hits']));[print(' -',h['title'],h['score'],h['via']) for h in d['hits']]"

echo "=== 后台登录 ==="
curl -s -c /tmp/ck.txt -X POST $B/api/operator/login -H "$J" -d '{"username":"admin","password":"admin-please-change"}' | head -c 200; echo
CSRF=$(grep sm_csrf /tmp/ck.txt | awk '{print $7}')
echo "csrf=${CSRF:0:8}..."

echo "=== me ==="
curl -s -b /tmp/ck.txt $B/api/operator/me | head -c 200; echo

echo "=== 成员列表 ==="
curl -s -b /tmp/ck.txt $B/api/internal/members | f "[m['roleLabel'] for m in d], len(d)"

echo "=== 词库 ==="
curl -s $B/api/internal/lexicon -H "$T" | f "len(d['entries'])"

echo "=== 流程 ==="
curl -s $B/api/internal/flow -H "$T" | f "d['index']['activeId'], d['published']['version'], len(d['published']['stages'])"

echo "=== 限制 ==="
curl -s $B/api/internal/limits -H "$T" | f "d['maxMessageChars'],d['messagesPerMinute']"

echo "=== 安全规则用例 ==="
curl -s $B/api/internal/safety/cases -H "$T" | f "len(d)"

echo "=== 安全规则测试 ==="
curl -s -X POST $B/api/internal/safety/rules/test -H "$J" -H "$T" -d '{"text":"我不想活了"}' | head -c 160; echo

echo "=== 创建一个会话并检查后台轨迹 ==="
curl -s -D /tmp/h.txt -o /tmp/s.json -X POST $B/api/cbt/sessions -H "$J" -d '{}'
SID=$(f "d['sessionId']" < /tmp/s.json)
TOK=$(grep -i '^x-user-token:' /tmp/h.txt | tr -d '\r' | sed 's/^[^:]*: //')
curl -s -X POST $B/api/cbt/sessions/$SID/messages -H "$J" -H "X-User-Token: $TOK" -d '{"message":"下周汇报，睡不着"}' | f "d['stage']"
curl -s $B/api/internal/sessions -H "$T" | f "len(d), d[0]['stage'] if d else '-'"
curl -s $B/api/internal/sessions/$SID -H "$T" | f "'messages' in d, len(d.get('trace') or [])"

echo "=== 分享链接 ==="
curl -s -X POST $B/api/cbt/sessions/$SID/share -H "$J" -H "X-User-Token: $TOK" -d '{}' | tee /tmp/sh.json | head -c 120; echo
ST=$(f "d['path'].split('t=')[1]" < /tmp/sh.json)
curl -s -o /dev/null -w "open=%{http_code} " $B/api/share/$ST
curl -s -o /dev/null -w "reopen=%{http_code}\n" $B/api/share/$ST

echo "=== 账号注册与登录 ==="
curl -s -X POST $B/api/auth/register -H "$J" -d '{"email":"a@b.com","password":"password123","displayName":"测试"}' | f "d['account']['email'], d['pendingClaims']"
curl -s -X POST $B/api/auth/login -H "$J" -d '{"email":"a@b.com","password":"password123"}' | f "d['account']['displayName']"

echo "=== 导出 ==="
curl -s -o /tmp/e.md -w "export=%{http_code} bytes=%{size_download}\n" $B/api/export/me -H "X-User-Token: $TOK"

echo "=== 评测 ==="
curl -s $B/api/internal/eval/summary -H "$T" | f "d['total'],d['refused'],d['openBadCases']"

echo "=== 页面 ==="
for p in /room/ /knowledge/ /internal /internal/settings.html /account/; do
  printf "%s -> " "$p"; curl -s -o /dev/null -w "%{http_code}\n" $B$p
done
