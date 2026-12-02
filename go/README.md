# Socratic Mind · Go 全量版

`java/` 那份 Spring Boot 实现的完整移植：**v0.8.0 的 112 条路由全部实现**（v0.9.2 的告警链路尚未移植，见文末差异），跑同一份配置、同一套静态页面、
同一套接口契约、同一套 SQLite 表结构。并排放着看——同样的业务约束，换成 Go 要写多少、绕多少。

```
cd go && go run ./cmd/psychd        # → http://localhost:8099/room/
```

无需模型、无需数据库、无需 Docker：SQLite 是纯 Go 驱动（无 CGO），示例语料与管理员在首次启动时播下。

---

## 全量口径

| 维度 | 数量 | 说明 |
|-|-|-|
| 路由 | **112 / 112** | `scripts/route_diff.py` 与 Java 注解逐条比对 |
| 数据表 | 20 | 账号/组织/会话/知识/证据/审核/分享/评测/限流，SQLite 方言 |
| 状态机 | 10 节点 | 含行为实验分支、判断节点、安全暂停、门外 |
| 代码 | 57 文件 / 14,706 行（+5 个测试文件） | 不含静态页面 |
| 第三方依赖 | **1 个**（`modernc.org/sqlite`） | 其余全是标准库 |

### 已实现的功能面

- **房间**：情境 → 想法 → 检验 → 行动 →（行为实验）→ 确认 → 复盘 → 总结；确认点是中断点，普通消息推不动
- **门外**：无阶段自由对话，与屋里共用安全筛查；桩模式下走接话逻辑，不假装理解
- **安全**：`hold` 立即转介 + 危机卡片、`review` 进人工复核、`pass`；规则可编辑，保存前跑 7 条固定用例
- **知识库**：Markdown 解析 → 父子块切分 → 证据抽取 → 向量化 → 入库；按外部键增量同步、内容哈希跳重建
- **RAG**：分类 → 改写 → 向量+词法双路召回 → RRF → 重排（none/lexical/fixture/http）→ 证据组装 → 引用校验 → 拒答
- **账号**：注册/登录/改口令/退出其他设备/注销/恢复码重置/账号级紧急联系人/会话认领
- **后台**：会话轨迹、安全复核与确认、知识上传/替换/删除/ACL/审核/切片、流程画布 CRUD/发布/回滚、
  安全规则、话术、输出策略、限流、词库、模型配置、评测摘要与坏例、成员与登录留痕
- **其他**：一次性分享链接（24h/一次/可撤回）、导出 Markdown、游标分页、情绪趋势、内容接口

## 跑起来

```bash
cd go

# 1) 默认：SQLite + 桩模型（离线可跑）
go run ./cmd/psychd

# 2) 接真模型（OpenAI 兼容：Ollama / vLLM / DeepSeek）
PSYCH_CHAT_URL=http://localhost:11434/v1/chat/completions PSYCH_CHAT_MODEL=qwen3-8b go run ./cmd/psychd

# 3) 接真向量（维度必须与模型一致）
PSYCH_EMBED_URL=http://localhost:11434/v1/embeddings PSYCH_EMBED_MODEL=bge-m3 PSYCH_EMBED_DIM=1024 go run ./cmd/psychd

# 4) 后台
PSYCH_INTERNAL_TOKEN=dev-internal-token go run ./cmd/psychd
#   /internal 登录：admin / admin-please-change（首次启动播种，务必改）
```

### 环境变量

| 变量 | 默认 | 作用 |
|-|-|-|
| `PSYCH_ADDR` | `:8099` | 监听地址 |
| `PSYCH_CONFIG_DIR` | `../java/config` | 流程 / 规则 / 话术 / 限流 |
| `PSYCH_STATIC_DIR` | `../java/.../static` | 页面（直接复用，不复制） |
| `PSYCH_SESSION_STORE` | `memory` | `memory` / `sqlite` |
| `PSYCH_SQLITE_PATH` | `data/sessions.db` | 库文件（账号、知识、评测也用它） |
| `PSYCH_USER_SECRET` | 开发默认值 | 令牌签名密钥，≥16 字节 |
| `PSYCH_INTERNAL_TOKEN` | 空 | 后台"破窗钥匙"；留空则只能登录 |
| `PSYCH_INTERNAL_DEV_HINT` | false | 把令牌下发到页面（只许本机） |
| `PSYCH_OPERATOR_USER` / `_PASSWORD` | `admin` / `admin-please-change` | 首次启动播种的管理员 |
| `PSYCH_HOTLINES` | 空 | 求助清单；留空用结构性写法 |
| `PSYCH_CHAT_URL` / `_KEY` / `_MODEL` | 空 | 对话模型；空 = 桩 |
| `PSYCH_EMBED_URL` / `_MODEL` / `_DIM` | 空 / bge-m3 / 1024 | 向量模型；空 = 哈希桩 |
| `PSYCH_RERANK_PROVIDER` | `lexical` | `none` / `lexical` / `fixture` / `http` |

## 目录：Java 模块 → Go 包

| Java | Go | 行数 | 只负责 |
|-|-|-|-|
| `psych-common` | `internal/domain` + `internal/text` | 1,271 | 模型、端口、权限矩阵、文本工具 |
| `psych-session` | `internal/session` | 453 | 会话存储（内存 / SQLite） |
| `psych-knowledge` | `internal/knowledge` | 465 | 解析、切分、证据抽取、入库/同步 |
| `psych-rag` | `internal/rag` | 841 | 召回、RRF、重排四档、组装、校验 |
| `psych-agent` | `internal/agent` | 1,836 | CBT 状态机、安全筛查、知识编排、评测、门外 |
| `psych-infrastructure` | `internal/storage` + `ai` + `guard` | 2,635 | 20 张表、模型适配、输出闸门、词库 |
| `psych-app` | `internal/httpapi` + `runtime` + `config` | 5,627 | 路由、鉴权、权限、页面、配置读写 |
| `psych-app`（入口） | `cmd/psychd` | 314 | 显式装配 |

依赖单向：`cmd → httpapi → agent → rag → domain`，存储只实现端口。**没有把 7 个 Maven 模块照抄成 7 个包**——
Go 的包不能循环依赖，按"依赖方向"合并成 8 个更实在。

## 性能对照（原生进程，不含模型层）

同一台机器（Windows 11，JDK 21.0.12 / Go 1.27.3），**两边都是本机原生进程，不走 Docker**；
都用桩模型（不跑真推理），只测 HTTP + 状态机 + 存储。客户端复用长连接——
之前用 urllib 每次新建 TCP，Windows 上光建连就 15ms，把两边的差距全盖住了。

### 启动与内存

| 指标 | Java（Spring Boot + H2） | Go（标准库 + SQLite） |
|-|-|-|
| 冷启动（空库，含示例语料入index） | 4.99–5.02 s | 0.59–0.61 s |
| 温启动（已有数据） | 8.65–8.84 s | 63–66 ms |
| 常驻内存 RSS（跑完同一套负载后） | 519 MB | **24 MB** |
| 私有内存 | 571 MB | 56 MB |
| 线程数 | 65 | 20 |

> Java 温启动比冷启动慢（约 +3.7s）：H2 要恢复上一次累积的数千条会话。
> Go 温启动更快是因为 SQLite 打开文件即可，且示例语料只在空库时播种。

### 单请求延迟（p50 / p95，毫秒，长连接）

| 接口 | Java | Go | Go 快 |
|-|-|-|-|
| `GET /api/content` | 1.21 / 2.14 | **0.14 / 0.31** | 8.6× |
| `GET /cbt/sessions/{id}` | 1.75 / 3.01 | **0.14 / 0.32** | 12.5× |
| `GET /cbt/sessions/page` | 1.34 / 2.49 | **0.18 / 0.35** | 7.4× |
| `GET /internal/overview` | 1.48 / 2.58 | **0.18 / 0.38** | 8.2× |
| `POST /cbt/sessions` | 3.81 / 6.01 | **0.38 / 0.85** | 10.0× |
| `POST /messages`（含一次状态推进 + 落库） | 4.56 / 7.95 | **0.61 / 1.45** | 7.5× |
| `POST /knowledge/search`（混合召回 + RRF） | 2.23 / 4.16 | **0.86 / 1.84** | 2.6× |

### 并发吞吐

| 场景 | Java | Go |
|-|-|-|
| `GET /api/content`，16 线程 | 5,995 rps | **7,845 rps** |
| "开一轮 + 3 次推进"，8 线程 | **585 rps** | 405 rps |

### 怎么读这组数

1. **单请求 Go 快 7–12 倍**：读路径没有 ORM、没有事务代理、没有拦截器链；
   写路径是一次 SQLite upsert，Java 侧是 H2 的 delete+insert 事务 + 连接池借还。
2. **读吞吐 Go 高 31%**：状态机在内存里推进，只有落库那一下碰磁盘。
3. **写吞吐 Java 反而高 44%**：这是**引擎差异，不是语言差异**。SQLite 是单写者，
   每次提交都要落盘；H2（MVStore）会合并提交、用连接池并发出队。
   把 Go 的 `synchronous` 从默认 FULL 调到 NORMAL（WAL 下仍安全）后，
   写吞吐从 **86 rps 提升到 405 rps（4.7×）**——说明这条路径完全被 fsync 支配。
   换 PostgreSQL 后 Go 的并发写会回到与 Java 同级。
4. **内存差 21 倍**：JVM 堆在负载下扩到 519MB；Go 常驻 24MB。
   这不是"调参调出来的"，是运行时模型不同。

### 口径与限制

- 绝对数字只在这台机器上有意义；两边都没调 JVM 参数、没调 GOGC。
- H2 文件库与 SQLite 文件库不是同一类引擎，写路径对比要带上这个前提。
- 限流在测前临时提到合法上限（1000/分钟、10000/小时），测后已恢复为 60/30。
- 客户端是 Python 长连接，单请求本身有约 0.1ms 开销，已计入两边。
- 模型层不参与：两边都是桩，RAG 生成与 CBT 改写不走真推理。
- 原始数据：`scripts/perf-go.json`、`scripts/perf-java.json`；
  复跑：`python scripts/perf2.py --base <url> --label <name> --out <file>`。

## 验证

**只对齐路由是不够的**：接口 200、页面显示 undefined，功能仍然是坏的。验证分五层：

```bash
go test ./...                      # 18 项：状态机、安全、幂等、词库、引用、校验
python scripts/route_diff.py       # 路由：原有 112 条逐条比对（v0.9.2 新增项会显示为 Java 独有）
python scripts/parity.py           # 契约：Go:18100 vs Java:19099 逐字段
python scripts/page_contract.py    # 页面：按页面真实提交/读取的字段跑一遍
python scripts/admin_flow.py       # 权限：成员登录→越权被拒→审核→可检索→留痕
python scripts/guard_audit.py      # 闸门：故意说禁句→被拦→退回模板→审计有记录
python scripts/model_check.py      # 模型热切换：桩→HTTP 适配器→桩，不重启
python scripts/real_model.py       # 真模型：qwen3-8b + bge-m3（本机 Ollama）
python scripts/scale_multi.py      # 多实例共享 + 600 块语料延迟
python scripts/cbt_check.py        # 闭环：确认点挡住普通消息，确认后推进到总结
bash scripts/probe.sh              # 后台 29 条只读接口
```

当前结果：

```
路由       112/112（多一个 /api/health）
契约对照    全部一致
页面契约    全部通过（11 个页面的读写字段）
后台流程    通过（reviewer 不能上传；viewer 只读；审核前不进检索）
输出闸门    通过（禁句被拦、退回模板、审计落库；档位关闭后原话放行）
真模型      qwen3-8b + bge-m3：带引用的回答、校验通过、CBT 改写由模型生成
多实例      A 注册 B 登录、后台会话跨实例、限流配额共享（第 4 条被 429）
规模        153 篇 / 620 块，检索 p50 34ms、p95 39ms
CBT 闭环    通过
```

### 两轮审计修掉的真实缺陷

**第一轮（页面字段）**

| 缺陷 | 现象 |
|-|-|
| 导出恒返回 Markdown | 账号页"导出预览"解析失败 |
| `GET /limits` 返回裸对象 | 设置页读 `view.limits` 为 undefined，保存变 NaN |
| `GET /flow` 结构不对 | 画布页读不到 definition/canvases/rules |
| `PUT /flow` 不接受 `{definition}` | 画布保存报"没有 stages" |
| `PUT /flow/messages` 忽略 canvasId | 改话术改到了别的画布 |
| `GET /config/history` 只回版本号 | 回滚列表显示 `vundefined` |
| `GET /accounts` 返回裸数组 | 账号页没有 total/rows，行里缺会话数 |
| 审核记录未接线 | 审核列表恒空、`needsReview` 不出现 |
| 403 后连接被重置 | 未读完 body 就返回，客户端复用连接被 RST |

**第二轮（模型与运行形态）**

| 缺陷 | 现象 |
|-|-|
| 模型配置保存后不生效 | 后台改完仍走桩，必须重启 → `SwitchableChat` |
| 闸门只装在 CBT 流程里 | 知识问答的 `rag_answer` 档位没生效 → 闸门下沉到模型端口 |
| 拦截不落库 | `/guard/audit` 恒空 → `guard_audit` 表 + 审计写入 |
| 流程层二次复核用启动快照 | 后台刚关掉的档位要等热加载 → 去掉重复校验 |
| 限流是进程内计数 | 多实例各算各的 → SQLite `rate_limit_counter` |
| 限流值读启动快照 | 保存后不立即生效 → 读运行时文件 |
| qwen3 思考模式回空 content | 接口 200、正文为空 → `PSYCH_CHAT_SUFFIX=" /no_think"` |

### 还没验证到的

- **浏览器逐按钮点击**：公共页用 Edge 无头确认过 JS 启动；后台页是按真实请求体回放验证的，
  没有做完整的鼠标点击回归。
- **模型延迟**：本机 qwen3-8b 是 CPU 推理，一次 RAG 回答 70–150s、CBT 改写约 68s。
  这是硬件限制，不是链路问题；换成 GPU 或更小的模型即可。
- **并发写**：SQLite 是单写者，没做多进程高并发写的压测。

## 与 Java 版的已知差异

1. **pgvector → Go 侧余弦**：块向量以 BLOB 存在 SQLite，检索时取候选算余弦。几千块是毫秒级；
   到十万块再换 sqlite-vec 或回 PG，端口不变。
2. **会话表合并**：Java 把 session/message/turn 拆三张表；这里会话是一个聚合，存一行 + JSON payload。
   报表需求出现时再加投影表。
3. **ASR 不代启进程**：`/api/asr/status` 恒为 `enabled:false`，页面退回浏览器内转写或打字。
   Go 版不去拉起本机语音服务——那属于部署动作，不该藏在静态页面的按钮后面。
4. **`/api/internal/guard/audit` 返回空数组**：输出闸门的拦截留痕还没落库（Java 有内存环形缓冲）。
5. **词库只在保存/恢复默认时落文件**：初次启动若 `config/lexicon.txt` 不存在，直接用仓库基线。
6. **示例语料直接以 published 入库**：省掉"上传→审核"两步，方便首次启动就能试检索；
   真实资料仍必须走审核（`POST /api/knowledge/documents/{id}/review`）。
7. **画布编辑的 `rules` 是保守集合**：`allowedNext` 按现有 `next` 推导，不像 Java 那样穷举所有合法连线；
   画出更复杂的图需要先放宽这里。
8. **闸门审计只记"哪条规则拦了什么"，不含模型原文**：留原文会把被拦下的不当内容也存进库，
   这里刻意只存规则名与摘要。
9. **危机告警与联系人授权通知只有 Java 版**：`POST /api/cbt/sessions/{id}/notify-contact`、
   后台 `GET /api/internal/alerts` 与 `crisis_alert*` 两张表尚未在 Go 侧实现；
   Go 版的危机卡片仍停在"回显联系人 + 可复制文案"。这是一条完整的能力缺口，不是字段差异。

## 一句话

Java 那版把复杂度花在**分层与可运营**上；Go 这版把同样的边界压进**一个进程、八个包、一条依赖**。
两者守的是同一套原则：流程由代码推进，证据来自知识库，状态存在数据库，模型只负责理解与改写。
