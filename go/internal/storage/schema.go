// Package storage 是落库实现：默认 SQLite，可切 PostgreSQL。
//
// 与 Java 版的关系：Jdbc*/Pg* 那些类在这里合并成一个包，因为表结构是同一套业务契约，
// 分开写只会多出四份事务边界。两种库共用同一套列名与语义，
// 差别收敛在三处：占位符（? → $n）、DDL 类型、向量的存取格式（见 dialect.go / knowledge.go）。
package storage

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib" // PostgreSQL 驱动
	_ "modernc.org/sqlite"             // 纯 Go 驱动，无 CGO
)

// DB 包住一个数据库连接，并记住它是哪种方言。
type DB struct {
	sql       Conn
	raw       *sql.DB
	dialect   Dialect
	hasVector bool // 仅 PostgreSQL：pgvector 扩展是否可用
}

// Dialect 返回当前方言，供上层决定少量 SQL 写法（如向量排序）。
func (d *DB) Dialect() Dialect { return d.dialect }

// HasVector 表示 PostgreSQL 上是否装了 pgvector。
// 没装也能跑：向量以文本存、在 Go 侧算余弦，功能一致，只是少了库内 ANN。
func (d *DB) HasVector() bool { return d.hasVector }

const schema = `
CREATE TABLE IF NOT EXISTS app_account (
  id             TEXT PRIMARY KEY,
  email          TEXT NOT NULL,
  password_hash  TEXT NOT NULL,
  display_name   TEXT,
  created_at     INTEGER NOT NULL,
  last_login_at  INTEGER,
  token_epoch    INTEGER NOT NULL DEFAULT 0,
  recovery_hash  TEXT,
  recovery_used_at INTEGER,
  contact_name   TEXT,
  contact_phone  TEXT,
  contact_relation TEXT
);
CREATE UNIQUE INDEX IF NOT EXISTS ux_app_account_email ON app_account(email);

CREATE TABLE IF NOT EXISTS org_tenant (
  id         TEXT PRIMARY KEY,
  name       TEXT NOT NULL,
  created_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS org_team (
  id         TEXT PRIMARY KEY,
  tenant_id  TEXT NOT NULL,
  name       TEXT NOT NULL,
  created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_org_team_tenant ON org_team(tenant_id);

CREATE TABLE IF NOT EXISTS org_member (
  id            TEXT PRIMARY KEY,
  tenant_id     TEXT NOT NULL,
  team_id       TEXT,
  name          TEXT NOT NULL,
  role          TEXT NOT NULL,
  token_hash    TEXT NOT NULL,
  created_at    INTEGER NOT NULL,
  revoked_at    INTEGER,
  username      TEXT,
  password_hash TEXT,
  session_epoch INTEGER NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX IF NOT EXISTS ux_org_member_token ON org_member(token_hash);
CREATE UNIQUE INDEX IF NOT EXISTS ux_org_member_username ON org_member(username);

CREATE TABLE IF NOT EXISTS org_session (
  sid_hash   TEXT PRIMARY KEY,
  member_id  TEXT NOT NULL,
  csrf_token TEXT NOT NULL,
  epoch      INTEGER NOT NULL,
  created_at INTEGER NOT NULL,
  expires_at INTEGER NOT NULL,
  revoked_at INTEGER
);
CREATE INDEX IF NOT EXISTS idx_org_session_member ON org_session(member_id);

CREATE TABLE IF NOT EXISTS org_login_attempt (
  id       INTEGER PRIMARY KEY AUTOINCREMENT,
  username TEXT NOT NULL,
  ok       INTEGER NOT NULL,
  reason   TEXT,
  at       INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_login_attempt_at ON org_login_attempt(at DESC);

CREATE TABLE IF NOT EXISTS share_link (
  token_hash    TEXT PRIMARY KEY,
  session_id    TEXT NOT NULL,
  owner_user_id TEXT NOT NULL,
  created_at    INTEGER NOT NULL,
  expires_at    INTEGER NOT NULL,
  used_at       INTEGER,
  revoked_at    INTEGER
);
CREATE INDEX IF NOT EXISTS idx_share_link_session ON share_link(session_id);

CREATE TABLE IF NOT EXISTS eval_query_log (
  id              INTEGER PRIMARY KEY AUTOINCREMENT,
  query_text      TEXT NOT NULL,
  status          TEXT NOT NULL,
  sufficient      INTEGER NOT NULL,
  citations_valid INTEGER NOT NULL,
  coverage        REAL NOT NULL,
  hits            INTEGER NOT NULL,
  latency_ms      INTEGER NOT NULL,
  created_at      INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_eval_query_log_at ON eval_query_log(created_at DESC);

CREATE TABLE IF NOT EXISTS eval_badcase (
  id          TEXT PRIMARY KEY,
  query_text  TEXT NOT NULL,
  answer      TEXT,
  reason      TEXT,
  source      TEXT NOT NULL,
  created_at  INTEGER NOT NULL,
  resolved    INTEGER NOT NULL DEFAULT 0,
  resolved_at INTEGER
);
CREATE INDEX IF NOT EXISTS idx_eval_badcase_open ON eval_badcase(resolved, created_at DESC);

CREATE TABLE IF NOT EXISTS kb_document (
  id           TEXT PRIMARY KEY,
  collection   TEXT,
  title        TEXT NOT NULL,
  source       TEXT,
  source_url   TEXT,
  version      TEXT,
  language     TEXT DEFAULT 'zh',
  status       TEXT NOT NULL DEFAULT 'draft',
  created_at   INTEGER NOT NULL,
  content_hash TEXT,
  external_key TEXT,
  acl_scope    TEXT,
  deleted_at   INTEGER,
  updated_at   INTEGER
);
CREATE UNIQUE INDEX IF NOT EXISTS ux_kb_document_external_key
  ON kb_document(external_key) WHERE external_key IS NOT NULL;
CREATE INDEX IF NOT EXISTS kb_document_live_idx ON kb_document(status, deleted_at);

CREATE TABLE IF NOT EXISTS kb_chunk (
  id                  TEXT PRIMARY KEY,
  document_id         TEXT NOT NULL,
  document_version_id TEXT NOT NULL,
  parent_id           TEXT,
  chunk_index         INTEGER NOT NULL,
  title_path          TEXT,
  section_path        TEXT,
  content             TEXT NOT NULL,
  embedding           BLOB,
  page_start          INTEGER,
  page_end            INTEGER,
  language            TEXT DEFAULT 'zh',
  is_parent           INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS kb_chunk_doc_idx ON kb_chunk(document_id);

CREATE TABLE IF NOT EXISTS kb_evidence (
  id                      TEXT PRIMARY KEY,
  chunk_id                TEXT NOT NULL,
  evidence_type           TEXT,
  condition_text          TEXT,
  population              TEXT,
  intervention            TEXT,
  recommendation_strength TEXT,
  evidence_quality        TEXT,
  limitations             TEXT,
  review_status           TEXT NOT NULL DEFAULT 'pending'
);
CREATE INDEX IF NOT EXISTS kb_evidence_chunk_idx ON kb_evidence(chunk_id);

CREATE TABLE IF NOT EXISTS kb_document_review (
  document_id   TEXT NOT NULL,
  version       TEXT NOT NULL,
  title         TEXT,
  decision      TEXT NOT NULL,
  operator_id   TEXT,
  operator_name TEXT,
  acl_snapshot  TEXT,
  note          TEXT,
  reviewed_at   INTEGER NOT NULL,
  PRIMARY KEY (document_id, version)
);
CREATE INDEX IF NOT EXISTS idx_kb_review_at ON kb_document_review(reviewed_at DESC);

CREATE TABLE IF NOT EXISTS guard_audit (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  kind       TEXT NOT NULL,
  rule       TEXT NOT NULL,
  detail     TEXT,
  profile    TEXT,
  session_id TEXT,
  at         INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_guard_audit_at ON guard_audit(at DESC);

CREATE TABLE IF NOT EXISTS rate_limit_counter (
  bucket     TEXT PRIMARY KEY,
  hits       INTEGER NOT NULL,
  expires_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_rate_limit_expiry ON rate_limit_counter(expires_at);
`

// sqliteVectorColumn / pgVectorColumn 决定向量列怎么存。
//
// pgvector 在就存 vector，可直接用 <=> 排序；不在就退回 TEXT（同样的文本格式），
// 由应用层算余弦。两条路对上层是同一个端口，所以不需要两套检索代码。
func embeddingColumn(d Dialect, hasVector bool) string {
	if d == DialectPostgres && hasVector {
		return "vector"
	}
	if d == DialectPostgres {
		return "TEXT"
	}
	return "BLOB"
}

// Open 打开 SQLite 并确保表结构存在。
func Open(path string) (*DB, error) {
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("创建数据目录失败：%w", err)
		}
	}
	dsn := path + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(0)"
	raw, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("打开 SQLite 失败：%w", err)
	}
	// 单写者：SQLite 的并发写靠排队，放开连接数只会让 "database is locked" 变多。
	raw.SetMaxOpenConns(1)
	db := &DB{sql: sqliteConn{db: raw}, raw: raw, dialect: DialectSQLite}
	if err := db.migrate(schema + sessionSchema + assessmentSchemaSQLite + alertSchemaSQLite); err != nil {
		raw.Close()
		return nil, err
	}
	return db, nil
}

// OpenPostgres 打开 PostgreSQL 并确保表结构存在。
//
// 传进来的 dsn 就是 Java 版 spring.datasource.url 那一串（jdbc: 前缀会被去掉）：
// 两个实现连同一个库，是这个选项存在的全部理由。
func OpenPostgres(dsn string) (*DB, error) {
	dsn = normalizePGDSN(dsn)
	raw, err := sql.Open("pgx", dsn)
	if err != nil {
		return nil, fmt.Errorf("打开 PostgreSQL 失败：%w", err)
	}
	raw.SetMaxOpenConns(20)
	raw.SetMaxIdleConns(5)
	raw.SetConnMaxLifetime(time.Hour)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := raw.PingContext(ctx); err != nil {
		raw.Close()
		return nil, fmt.Errorf("连不上 PostgreSQL（%s）：%w", maskDSN(dsn), err)
	}

	db := &DB{sql: pgConn{db: raw}, raw: raw, dialect: DialectPostgres}
	// 有 pgvector 就用库内距离排序；没有就不装、不报错，只是退回应用层余弦。
	if _, err := raw.ExecContext(ctx, `CREATE EXTENSION IF NOT EXISTS vector`); err != nil {
		slog.Warn("pgvector 不可用，向量改为文本存储 + 应用层余弦（功能一致，少了库内 ANN）",
			"err", err)
	} else {
		db.hasVector = true
	}
	if err := db.migrate(pgSchema(db.hasVector) + pgSessionSchema + pgAssessmentSchema() + pgAlertSchema); err != nil {
		raw.Close()
		return nil, err
	}
	return db, nil
}

// migrate 逐条执行 DDL，但整体放在一个事务里。
//
// 两条约束同时要满足：pgx 的扩展协议不接受一次多条语句，所以要拆开逐条发；
// 但每条语句各自提交会让 SQLite 每条都 fsync 一次，空库冷启动从 0.6 秒变成 3 秒多
// （Windows 上尤其明显）。包进一个事务，既有"出错能指出是哪一句"，又只有一次刷盘。
func (d *DB) migrate(script string) error {
	tx, err := d.sql.Begin()
	if err != nil {
		return fmt.Errorf("建表事务开启失败：%w", err)
	}
	for _, stmt := range splitStatements(script) {
		if _, err := tx.Exec(stmt); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("建表失败：%s：%w", firstLine(stmt), err)
		}
	}
	if err := tx.Commit(); err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("建表事务提交失败：%w", err)
	}
	return nil
}

// splitStatements 按行切分，语句以行尾分号结束。
// 本项目的 DDL 全部是这种写法，不需要完整的 SQL 词法分析。
func splitStatements(script string) []string {
	var out []string
	var cur strings.Builder
	for _, line := range strings.Split(script, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "--") {
			continue
		}
		cur.WriteString(line)
		cur.WriteString("\n")
		if strings.HasSuffix(trimmed, ";") {
			out = append(out, strings.TrimSpace(cur.String()))
			cur.Reset()
		}
	}
	if rest := strings.TrimSpace(cur.String()); rest != "" {
		out = append(out, rest)
	}
	return out
}

func firstLine(stmt string) string {
	if i := strings.IndexByte(stmt, '\n'); i > 0 {
		return stmt[:i]
	}
	return stmt
}

// normalizePGDSN 接受 Java 风格的 jdbc:postgresql://… 与带参数的 URL。
func normalizePGDSN(dsn string) string {
	dsn = strings.TrimSpace(dsn)
	dsn = strings.TrimPrefix(dsn, "jdbc:")
	// postgresql:// 与 postgres:// 都能被 pgx 识别，这里只把 Java 常见的
	// ?user=&password= 保留原样——pgx 同样支持。
	return dsn
}

// maskDSN 只留主机与库名，避免把口令写进日志。
func maskDSN(dsn string) string {
	if i := strings.Index(dsn, "://"); i >= 0 {
		rest := dsn[i+3:]
		if at := strings.LastIndex(rest, "@"); at >= 0 {
			return dsn[:i+3] + "***@" + rest[at+1:]
		}
	}
	return "已配置"
}

// sessionSchema 与 session/sqlite.go 保持一致（两边都要能单独建表）。
const sessionSchema = `
CREATE TABLE IF NOT EXISTS cbt_sessions (
  id          TEXT PRIMARY KEY,
  user_id     TEXT NOT NULL,
  account_id  TEXT NOT NULL DEFAULT '',
  stage       TEXT NOT NULL,
  status      TEXT NOT NULL,
  created_ns  INTEGER NOT NULL,
  updated_ns  INTEGER NOT NULL,
  payload     TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_sessions_user    ON cbt_sessions(user_id, created_ns DESC);
CREATE INDEX IF NOT EXISTS idx_sessions_account ON cbt_sessions(account_id, created_ns DESC);
`

// SQL 暴露底层连接给会话存储共用（同一个文件、同一把锁）。
func (d *DB) SQL() *sql.DB { return d.raw }

// Conn 把连接交给同进程的其它存储共用（会话表与会话存储读同一个库）。
func (d *DB) Conn() Conn { return d.sql }

// Close 关闭连接。
func (d *DB) Close() error { return d.sql.Close() }

// addColumn 做幂等加列：SQLite 的 ALTER TABLE 不支持 IF NOT EXISTS，
// 先查元数据再加，老库升级时才不会报错。
func (d *DB) addColumn(table, column, ddl string) error {
	var exists int
	var err error
	if d.dialect == DialectPostgres {
		err = d.sql.QueryRow(`SELECT count(*) FROM information_schema.columns
WHERE table_name = ? AND column_name = ?`, table, column).Scan(&exists)
	} else {
		err = d.sql.QueryRow(`SELECT count(*) FROM pragma_table_info(?) WHERE name = ?`,
			table, column).Scan(&exists)
	}
	if err != nil {
		return err
	}
	if exists > 0 {
		return nil
	}
	// PostgreSQL 原生支持 IF NOT EXISTS，SQLite 不支持。
	stmt := fmt.Sprintf(`ALTER TABLE %s ADD COLUMN %s %s`, table, column, ddl)
	if d.dialect == DialectPostgres {
		stmt = fmt.Sprintf(`ALTER TABLE %s ADD COLUMN IF NOT EXISTS %s %s`, table, column, ddl)
	}
	_, err = d.sql.Exec(stmt)
	if err != nil && !strings.Contains(err.Error(), "duplicate column") {
		return err
	}
	return nil
}
