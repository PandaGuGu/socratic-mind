#!/usr/bin/env bash
set -uo pipefail
B=http://127.0.0.1:18100
T="X-Internal-Token: dev-internal-token"
echo "GET 探针（后台页面会用到的只读接口）"
for p in \
  /api/internal/overview /api/internal/sessions /api/internal/safety/review \
  /api/internal/ai /api/internal/ai/config /api/internal/reviews \
  /api/internal/reviews/sessions /api/internal/reviews/history \
  /api/internal/accounts /api/internal/limits /api/internal/prompts \
  /api/internal/policy /api/internal/guard/audit /api/internal/safety/rules \
  /api/internal/safety/cases /api/internal/lexicon /api/internal/flow \
  /api/internal/config/history /api/internal/knowledge-reviews \
  /api/internal/eval/summary /api/internal/eval/badcases /api/internal/eval/sample \
  /api/internal/members /api/internal/operator/login-attempts \
  /api/knowledge/documents /api/knowledge/stats /api/internal-hint /api/asr/status \
  /api/health ; do
  code=$(curl -s -o /tmp/probe.out -w "%{http_code}" "$B$p" -H "$T")
  size=$(wc -c < /tmp/probe.out | tr -d ' ')
  printf "%-42s %s %sB\n" "$p" "$code" "$size"
done
