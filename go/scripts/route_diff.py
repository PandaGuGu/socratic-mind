import io
import json
import os
import re
import subprocess

ROOT = 'C:/Users/PGG/Desktop/socratic-mind'

# 1) Java 路由清单
java = []
for dirpath, _, files in os.walk(os.path.join(ROOT, 'java/psych-app/src/main/java')):
    for name in files:
        if not name.endswith('.java'):
            continue
        src = io.open(os.path.join(dirpath, name), encoding='utf-8').read()
        if '@RestController' not in src and '@Controller' not in src:
            continue
        m = re.search(r'@RequestMapping\("([^"]+)"\)', src)
        base = m.group(1) if m else ''
        for mm in re.finditer(r'@(?:[A-Za-z0-9_.]+\.)?(Get|Post|Put|Delete|Patch)Mapping(?:\((?:value\s*=\s*)?([^)]*)\))?', src):
            verb = mm.group(1).upper()
            arg = mm.group(2) or ''
            p = re.search(r'"([^"]*)"', arg)
            path = p.group(1) if p else ''
            full = (base + path) or '/'
            java.append((verb, full))

# 2) Go 路由清单
go = []
src = io.open(os.path.join(ROOT, 'go/internal/httpapi/server.go'), encoding='utf-8').read()
for mm in re.finditer(r'HandleFunc\("(GET|POST|PUT|DELETE|PATCH) ([^"]+)"', src):
    go.append((mm.group(1), mm.group(2)))
for mm in re.finditer(r'Handle\("(GET|POST|PUT|DELETE|PATCH) ([^"]+)"', src):
    go.append((mm.group(1), mm.group(2)))

def norm(path):
    # Go 的根路由写成 /{$}（标准库的"只匹配根"写法），Java 写成 /：同一个东西。
    if path == '/{$}':
        path = '/'
    path = re.sub(r'\{[^}]+\}', '{x}', path)
    return path.rstrip('/')

go_set = set((v, norm(p)) for v, p in go)
java_set = set((v, norm(p)) for v, p in java)

missing = sorted(java_set - go_set)
extra = sorted(go_set - java_set)

print('java routes:', len(java_set), 'go routes:', len(go_set))
print('\n缺少（Java 有、Go 没有）：')
for v, p in missing:
    print(' ', v, p)
print('\n多出（Go 有、Java 没有）：')
for v, p in extra:
    print(' ', v, p)
