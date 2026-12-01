#!/usr/bin/env bash
set -uo pipefail
B=http://127.0.0.1:18100
T="X-Internal-Token: dev-internal-token"
J="Content-Type: application/json"
f() { python -c "import sys,json;d=json.load(sys.stdin);print($1)" 2>/dev/null || echo PARSE_ERR; }

echo "=== 路由覆盖 ==="
python "$(dirname "$0")/route_diff.py" | head -4

echo "=== 注册（带恢复码） ==="
curl -s -X POST $B/api/auth/register -H "$J" -d '{"email":"u1@example.com","password":"password123"}' -o /tmp/reg.json
REC=$(f "d['recoveryCode']" < /tmp/reg.json)
TOK=$(f "d['token']" < /tmp/reg.json)
echo "recovery=$REC"

echo "=== 联系方式 ==="
curl -s -X PUT $B/api/auth/contact -H "$J" -H "X-User-Token: $TOK" -d '{"name":"小林","phone":"138 0000 1111","relation":"朋友"}' | head -c 120; echo
curl -s $B/api/auth/contact -H "X-User-Token: $TOK" | head -c 120; echo

echo "=== 改口令（旧令牌应失效） ==="
curl -s -X POST $B/api/auth/password -H "$J" -H "X-User-Token: $TOK" -d '{"currentPassword":"password123","newPassword":"password456"}' -o /tmp/pw.json
NEWTOK=$(f "d['token']" < /tmp/pw.json)
curl -s -o /dev/null -w "old_token=%{http_code} " $B/api/auth/me -H "X-User-Token: $TOK"
curl -s -o /dev/null -w "new_token=%{http_code}\n" $B/api/auth/me -H "X-User-Token: $NEWTOK"

echo "=== 退出其他设备 ==="
curl -s -X POST $B/api/auth/logout-all -H "$J" -H "X-User-Token: $NEWTOK" -o /tmp/lo.json
TOK3=$(f "d['token']" < /tmp/lo.json)
echo "issued=${TOK3:0:12}..."

echo "=== 用恢复码重置 ==="
curl -s -X POST $B/api/auth/recover -H "$J" -d "{\"email\":\"u1@example.com\",\"recoveryCode\":\"$REC\",\"newPassword\":\"password789\"}" -o /tmp/rec.json
TOK4=$(f "d['token']" < /tmp/rec.json)
echo "reset_ok=$(f "d['account']['email']" < /tmp/rec.json)"

echo "=== 重新生成恢复码 ==="
curl -s -X POST $B/api/auth/recovery-code -H "$J" -H "X-User-Token: $TOK4" | f "len(d['recoveryCode'])"

echo "=== 词库校验 ==="
curl -s -X POST $B/api/internal/lexicon/validate -H "$J" -H "$T" -d '{"entries":[{"scope":"in","action":"block","word":"加微信"},{"scope":"bad","action":"x","word":""}]}' | head -c 240; echo
echo "=== 词库恢复默认 ==="
curl -s -X POST $B/api/internal/lexicon/reset -H "$J" -H "$T" -d '{}' | head -c 120; echo

echo "=== 知识审核列表 ==="
curl -s $B/api/internal/knowledge-reviews -H "$T" | f "len(d)"

echo "=== 注销账号（会话应还给设备） ==="
curl -s -X POST $B/api/auth/delete -H "$J" -H "X-User-Token: $TOK4" -d '{"password":"password789"}' | head -c 160; echo

echo "=== 后台登录后写操作（带 CSRF） ==="
curl -s -c /tmp/ck2.txt -X POST $B/api/operator/login -H "$J" -d '{"username":"admin","password":"admin-please-change"}' >/dev/null
CSRF=$(grep sm_csrf /tmp/ck2.txt | awk '{print $7}')
curl -s -b /tmp/ck2.txt -X PUT $B/api/internal/prompts -H "$J" -H "X-CSRF-Token: $CSRF" \
  -d '{"freeChat":"你是一个愿意听人说话的人。","knowledgeAnswer":"只根据证据回答。","knowledgeTopK":4,"freeGreeting":"门开了。"}' | head -c 160; echo
curl -s -o /dev/null -w "no_csrf=%{http_code}\n" -b /tmp/ck2.txt -X PUT $B/api/internal/prompts -H "$J" -d '{"knowledgeTopK":4}'

echo "=== 流程草稿保存 + 发布（同一份定义） ==="
curl -s $B/api/internal/flow -H "$T" -o /tmp/flow.json
python - <<'PY'
import json
d = json.load(open('/tmp/flow.json'))
json.dump(d['draft'], open('/tmp/draft.json', 'w'), ensure_ascii=False)
PY
curl -s -b /tmp/ck2.txt -X PUT $B/api/internal/flow -H "$J" -H "X-CSRF-Token: $CSRF" --data-binary @/tmp/draft.json | f "d.get('ok')"
curl -s -b /tmp/ck2.txt -X PUT $B/api/internal/flow/publish -H "$J" -H "X-CSRF-Token: $CSRF" -d '{}' | f "d['version']"

echo "=== 配置历史与回滚 ==="
curl -s $B/api/internal/config/history -H "$T" | f "list(d.keys()), d['flow'][:2]"
curl -s -b /tmp/ck2.txt -X POST $B/api/internal/config/rollback -H "$J" -H "X-CSRF-Token: $CSRF" -d '{"kind":"prompts","version":1}' | head -c 80; echo

echo "=== 评测摘要 ==="
curl -s $B/api/internal/eval/summary -H "$T" | f "d['total'],d['refused'],len(d['byStatus'])"
