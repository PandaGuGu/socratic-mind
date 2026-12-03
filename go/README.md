# Socratic Mind · Go 全量版

`java/` 那份 Spring Boot 实现的完整移植：**v0.9.2 的 135 条路由逐条对齐**，跑同一份配置、同一套静态页面、
同一套接口契约。并排放着看——同样的业务约束，换成 Go 要写多少、绕多少。

存储有两种：默认 SQLite（一个文件、无外部服务），配 `PSYCH_DB_URL` 就切到 PostgreSQL——
表名、列名、索引名与 Java 版一一对应，换库只改环境变量，不改业务代码。

```
cd go && go run ./cmd/psychd        # → http://localhost:8099/room/
```

无需模型、无需数据库、无需 Docker：SQLite 是纯 Go 驱动（无 CGO），示例语料、管理员与 PHQ-9 在首次启动时播下。

---

## 全量口径

| 维度 | 数量 | 说明 |
|-|-|-|
| 路由 | **135 / 135** | `scripts/route_diff.py` 与 Java 注解逐条比对（Go 多一条 `/api/health`） |
| 数据表 | 24 | 账号/组织/会话/知识/证据/审核/分享/评测/限流/量表/告警，两种方言同名同列 |
| 状态机 | 10 节点 | 含行为实验分支、判断节点、安全暂停、门外 |
| 代码 | 77 文件 / 20,044 行（+9 个测试文件） | 不含静态页面 |
| 第三方依赖 | **2 个**（`modernc.org/sqlite`、`jackc/pgx`） | 其余全是标准库 |

### 已实现的功能面

- **房间**：情境 → 想法 → 检验 → 行动 →（行为实验）→ 确认 → 复盘 → 总结；确认点是中断点，普通消息推不动
- **门外**：无阶段自由对话，与屋里共用安全筛查；桩模式下走接话逻辑，不假装理解
- **安全**：`hold` 立即转介 + 危机卡片、`review` 进人工复核、`pass`；规则可编辑，保存前跑 7 条固定用例
- **知识库**：Markdown 解析 → 父子块切分 → 证据抽取 → 向量化 → 入库；按外部键增量同步、内容哈希跳重建
- **RAG**：分类 → 改写 → 向量+词法双路召回 → RRF → 重排（none/lexical/fixture/http）→ 证据组装 → 引用校验 → 拒答
- **账号**：注册/登录/改口令/退出其他设备/注销/恢复码重置/账号级紧急联系人/会话认领
- **后台**：会话轨迹、安全复核与确认、知识上传/替换/删除/ACL/审核/切片、流程画布 CRUD/发布/回滚、
  安全规则、话术、输出策略、限流、词库、模型配置、评测摘要与坏例、成员与登录留痕
- **量表（v0.9.2 补齐）**：PHQ-9 v1 即配置（`config/instruments/*.json`），开一轮 → 逐题作答（手工 / 对话式带依据片段）
  → 提交计分 → 档位与出处 → 一次性报告链接；第 9 题答非零即 `hold`；后台看完成率与档位分布，逐题明细单独一级权限
- **危机告警（v0.9.2 补齐）**：命中 `hold` / `review` 落一条 `crisis_alert`，值班告警走可配 webhook（HMAC-SHA256 签名）；
  联系人只在本人授权后通知；投递失败留痕（`SKIPPED` / `FAILED`），后台 `/alerts` 看得到每一次尝试
- **语音**：Chrome/Edge 走浏览器内转写；没有 Web Speech 的（Firefox）录音后发 `POST /api/asr/transcribe`，
  由本机命令转写（默认用仓库里的 `scripts/asr_transcribe.ps1`），音频只写临时文件、转完即删
- **系统提示词前言**：与 Java 版**同一份文件**（`java/psych-agent/.../prompts/cbt/counselor.md`），
  启动时读入并拼在每处模型调用最前；读不到才退回内置短版，并在日志里明说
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
| `PSYCH_SESSION_STORE` | `memory` | `memory` / `sqlite` / `postgres`（配了 `PSYCH_DB_URL` 时默认 `postgres`） |
| `PSYCH_SQLITE_PATH` | `data/sessions.db` | 库文件（账号、知识、评测、量表、告警也用它） |
| `PSYCH_DB_URL` | 空 | PostgreSQL 连接串（`postgres://…`，`jdbc:` 前缀会自动去掉）；配了就整库切 PG |
| `PSYCH_INSTRUMENTS_DIR` | `<config>/instruments` | 量表配置目录 |
| `PSYCH_ASSESSMENT_SEED_APPROVAL` | `true` | 开发档预置量表签字；生产设 `false`，每份量表都得人工签 |
| `PSYCH_ALERT_WEBHOOK_URL` | 空 | 危机告警通道；留空则投递记 `SKIPPED`，不假装成功 |
| `PSYCH_ALERT_WEBHOOK_TOKEN` | 空 | 配了就带 `X-Psych-Signature: sha256=…` |
| `PSYCH_ALERT_CONTACT_ENABLED` | `true` | 关掉后只记录告警，不向联系人发送 |
| `PSYCH_ALERT_CONTACT_PHONE_VISIBLE` | `false` | webhook 里是否带完整手机号（默认只带脱敏号） |
| `PSYCH_ASR_COMMAND` | 空 | 本机转写命令，`{file}` / `{result}` 占位；留空则自动找 `../scripts/asr_transcribe.ps1` |
| `PSYCH_ASR_TIMEOUT_SECONDS` | `30` | 单次转写超时 |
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
| `psych-app`（量表与告警） | `internal/assessment` + `internal/alert` | 1,850 | 量表目录/施测/报告/分享、告警编排与 webhook |
| `psych-app`（语音） | `internal/asr` | 190 | 本机转写命令、临时文件、超时与错误分级 |
| `psych-app`（入口） | `cmd/psychd` | 350 | 显式装配 |

依赖单向：`cmd → httpapi → agent → rag → domain`，存储只实现端口。**没有把 7 个 Maven 模块照抄成 7 个包**——
Go 的包不能循环依赖，按"依赖方向"合并成 8 个更实在。

## 性能对照（原生进程，不含模型层）

同一台机器（Windows 11，JDK 21.0.12 / Go 1.27.3），**两边都是本机原生进程，不走 Docker**；
都用桩模型（不跑真推理），只测 HTTP + 状态机 + 存储。客户端复用长连接——
之前用 urllib 每次新建 TCP，Windows 上光建连就 15ms，把两边的差距全盖住了。

口径是**桌面默认形态**：Go 侧跑 SQLite（不是 PostgreSQL）。完整方法、作废过的测法与复跑命令见
[docs/06-评估/05-性能对照](../../docs/06-评估/05-性能对照.md)。

### 启动与内存（2026-12-03 重测）

| 指标 | Java（Spring Boot 3.5 + H2，0.9.2 jar） | Go（标准库 + SQLite） |
|-|-|-|
| 冷启动（空库，含建表 + 示例语料 + 发布 PHQ-9） | 5.52 s | **0.67 s** |
| 温启动（已有数据） | 9.43 s | **0.57 s** |
| 常驻内存 RSS（跑完同一套负载后） | 571 MB | **26 MB** |
| 私有内存 | 617 MB | 59 MB |
| 线程数 | 66 | 20 |

> Java 温启动比冷启动慢（约 +3.9s）：H2 要恢复上一次累积的数千条会话。
> Go 温启动更快是因为 SQLite 打开文件即可，且示例语料只在空库时播种。
>
> 启动数字必须用 `scripts/measure_start.ps1` 量：从 shell 里 `&&` 拉起再计时，
> 会把工具调度与杀毒扫描算进去——同一份二进制能量出 0.67s 和 3.3s 两个数。

### 单请求延迟（p50 / p95，毫秒，长连接）

| 接口 | Java | Go | Go 快 |
|-|-|-|-|
| `GET /api/content` | 1.17 / 2.19 | **0.19 / 0.38** | 6.2× |
| `GET /cbt/sessions/{id}` | 2.08 / 3.60 | **0.24 / 0.50** | 8.7× |
| `GET /cbt/sessions/page` | 2.11 / 3.46 | **0.27 / 0.52** | 7.8× |
| `GET /internal/overview` | 1.68 / 3.09 | **0.27 / 0.58** | 6.2× |
| `POST /cbt/sessions` | 4.46 / 6.39 | **0.55 / 1.23** | 8.1× |
| `POST /messages`（含一次状态推进 + 落库） | 5.75 / 9.87 | **0.98 / 1.85** | 5.9× |
| `POST /knowledge/search`（混合召回 + RRF） | 2.18 / 3.76 | **1.00 / 2.28** | 2.2× |

### 并发吞吐

| 场景 | Java | Go |
|-|-|-|
| `GET /api/content`，16 线程 | 5,877 rps | **8,378 rps**（+43%） |
| "开一轮 + 3 次推进"，8 线程 | 422.6 rps | 411.8 rps（−2.6%） |

### 怎么读这组数

1. **单请求 Go 快 6–9 倍**：读路径没有 ORM、没有事务代理、没有拦截器链；
   写路径是一次 SQLite upsert，Java 侧是 H2 的 delete+insert 事务 + 连接池借还。
   知识检索只快 2.2 倍：这条路径的时间花在算相似度与重排上，两种语言做的是同一件事。
2. **读吞吐 Go 高 43%**：状态机在内存里推进，只有落库那一下碰磁盘。
3. **写吞吐基本持平（差 2.6%，落入噪声）**：上一版记录里 Java 高 44%，那时 Go 侧还是
   `synchronous=FULL`（86 rps）；改成 WAL + NORMAL 后就到了 400 上下，这次两边都在 410–420。
   说明这条路径**完全被 fsync 与单写者支配**：SQLite 一次只允许一个写事务落盘，H2 会合并提交。
   想再往上只能换库或改批量提交，换语言没有用。
4. **内存差 22 倍**：JVM 堆在负载下扩到 571 MB；Go 常驻 26 MB。
   这不是"调参调出来的"，是运行时模型不同。

### 口径与限制

- 绝对数字只在这台机器上有意义；两边都没调 JVM 参数、没调 GOGC。
- **只测了 SQLite 档**：Go 接 PostgreSQL 的路径不在这一页；H2 与 SQLite 不是同一类引擎，
  写路径的对比要带上这个前提。
- 限流在测前临时提到合法上限（1000/分钟、10000/小时），测后已恢复为 60/30。
- 客户端是 Python 长连接，单请求本身有约 0.1ms 开销，已计入两边。
- 模型层不参与：两边都是桩，RAG 生成与 CBT 改写不走真推理。
- 原始数据：`scripts/perf-go-sqlite-2026-12-03.json`、`scripts/perf-java-2026-12-03.json`
  （上一版对照：`scripts/perf-go.json`、`scripts/perf-java.json`）；
  复跑：`python scripts/perf2.py --base <url> --label <name> --out <file>`。

## 验证

**只对齐路由是不够的**：接口 200、页面显示 undefined，功能仍然是坏的。验证分五层：

```bash
go test ./...                      # 56 项：状态机、安全、幂等、词库、引用、校验、量表、告警、语音、方言
python scripts/route_diff.py       # 路由：原有 112 条逐条比对（v0.9.2 新增项会显示为 Java 独有）
python scripts/parity.py           # 契约：Go:18100 vs Java:19099 逐字段
python scripts/page_contract.py    # 页面：按页面真实提交/读取的字段跑一遍
python scripts/admin_flow.py       # 权限：成员登录→越权被拒→审核→可检索→留痕
python scripts/guard_audit.py      # 闸门：故意说禁句→被拦→退回模板→审计有记录
python scripts/model_check.py      # 模型热切换：桩→HTTP 适配器→桩，不重启
python scripts/real_model.py       # 真模型：qwen3-8b + bge-m3（本机 Ollama）
python scripts/scale_multi.py      # 多实例共享 + 600 块语料延迟
python scripts/cbt_check.py        # 闭环：确认点挡住普通消息，确认后推进到总结
python scripts/assessment_smoke.py # 量表：开一轮→9 题→提交→分享→二次打开 410
python scripts/assessment_admin_smoke.py  # 量表后台：概览/逐题/草稿/签字
python scripts/alert_smoke.py      # 告警：命中 hold→落库→webhook 签名→授权后通知联系人
python scripts/free_smoke.py       # 门外：start 续上、new 必新开、列表标题取第一句话
bash scripts/probe.sh              # 后台 29 条只读接口
```

当前结果：

```
路由       135/135（多一个 /api/health）
契约对照    全部一致
页面契约    全部通过（11 个页面的读写字段）
后台流程    通过（reviewer 不能上传；viewer 只读；审核前不进检索）
输出闸门    通过（禁句被拦、退回模板、审计落库；档位关闭后原话放行）
真模型      qwen3-8b + bge-m3：带引用的回答、校验通过、CBT 改写由模型生成
多实例      A 注册 B 登录、后台会话跨实例、限流配额共享（第 4 条被 429）
规模        153 篇 / 620 块，检索 p50 34ms、p95 39ms
CBT 闭环    通过
量表        通过（两份脚本，SQLite 与 PostgreSQL 各跑一遍）
告警        通过（真 webhook 收包、签名校验、幂等、ack 关单）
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

## 存储：SQLite 与 PostgreSQL

同一套 SQL 写在两种库上，差别收敛在存储层三处，业务代码一行都不用改：

| 差异 | SQLite | PostgreSQL |
|-|-|-|
| 占位符 | `?` | `?` 在 `storage/dialect.go` 里重绑成 `$1…`（含事务内语句） |
| 类型 | INTEGER / REAL / BLOB | BIGINT / DOUBLE PRECISION / BYTEA，时间仍是整数纳秒 |
| 向量 | BLOB + 应用层余弦 | `vector` 列 + `<=>` 取候选；没装 pgvector 自动退化为 TEXT + 应用层余弦 |

```bash
# 与 Java 版同一个库（jdbc: 前缀会被去掉）
PSYCH_DB_URL="postgres://postgres:postgres@localhost:5432/socratic" go run ./cmd/psychd
```

`scripts/route_diff.py` 之外，`go test ./internal/storage` 里有一条 **schema parity** 测试：
两种方言必须建出同一批表，少一张就红。这条测试是真抓过问题的——加表只改一边时，
SQLite 档全绿、PG 档启动才报"表不存在"。

**实跑验证**：本机 PostgreSQL 17（无 pgvector）上跑完了量表全流程、量表后台、告警全链路与知识检索；
有 pgvector 时的 `vector` 列与 `<=>` 路径没有可用实例实跑，只有单测覆盖。

## 与 Java 版的已知差异

1. **会话表合并**：Java 把 session/message/turn 拆三张表；这里会话是一个聚合，存一行 + JSON payload。
   报表需求出现时再加投影表。这也是"Go 24 张表、Java 25 张"的全部原因。
2. **时间与布尔用整数落库**：Java 用 `TIMESTAMPTZ` / `BOOLEAN`，Go 从头到尾是 `UnixNano` 与 0/1。
   要用 psql 直接看，建视图即可，不需要改表；共用同一个库时两边的行互不干扰（列名一致）。
3. **`/api/internal/guard/audit` 返回空数组**：输出闸门的拦截留痕还没落库（Java 有内存环形缓冲）。
4. **词库只在保存/恢复默认时落文件**：初次启动若 `config/lexicon.txt` 不存在，直接用仓库基线。
5. **示例语料直接以 published 入库**：省掉"上传→审核"两步，方便首次启动就能试检索；
   真实资料仍必须走审核（`POST /api/knowledge/documents/{id}/review`）。
6. **画布编辑的 `rules` 是保守集合**：`allowedNext` 按现有 `next` 推导，不像 Java 那样穷举所有合法连线；
   画出更复杂的图需要先放宽这里。
7. **闸门审计只记"哪条规则拦了什么"，不含模型原文**：留原文会把被拦下的不当内容也存进库，
   这里刻意只存规则名与摘要。

## 一句话

Java 那版把复杂度花在**分层与可运营**上；Go 这版把同样的边界压进**一个进程、八个包、一条依赖**。
两者守的是同一套原则：流程由代码推进，证据来自知识库，状态存在数据库，模型只负责理解与改写。
