// Package storage 是落库实现（SQLite）。
//
// 与 Java 版的关系：Jdbc*/Pg* 那些类在这里合并成一个包，因为表结构是同一套业务契约，
// 分开写只会多出四份事务边界。差异只有一处：pgvector 换成 BLOB + Go 侧余弦相似度。
package storage

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite" // 纯 Go 驱动
)

// DB 包住一个 SQLite 连接。
type DB struct {
	sql *sql.DB
}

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

// Open 打开数据库并确保表结构存在。
func Open(path string) (*DB, error) {
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("创建数据目录失败：%w", err)
		}
	}
	dsn := path + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(0)"
	// 会话表已由 session 包建过；这里用同一个驱动打开另一条连接，读的是同一个文件。
	conn, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("打开 SQLite 失败：%w", err)
	}
	conn.SetMaxOpenConns(1)
	if _, err := conn.Exec(schema); err != nil {
		conn.Close()
		return nil, fmt.Errorf("建表失败：%w", err)
	}
	// 会话表可能由 session 包创建；这里补一次，避免两个包各自持有一半 schema。
	if _, err := conn.Exec(sessionSchema); err != nil {
		conn.Close()
		return nil, fmt.Errorf("建会话表失败：%w", err)
	}
	return &DB{sql: conn}, nil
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
func (d *DB) SQL() *sql.DB { return d.sql }

// Close 关闭连接。
func (d *DB) Close() error { return d.sql.Close() }

// addColumn 做幂等加列：SQLite 的 ALTER TABLE 不支持 IF NOT EXISTS，
// 先查 pragma 再加，老库升级时才不会报错。
func (d *DB) addColumn(table, column, ddl string) error {
	rows, err := d.sql.Query(`SELECT name FROM pragma_table_info(?)`, table)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err == nil && name == column {
			return nil
		}
	}
	_, err = d.sql.Exec(fmt.Sprintf(`ALTER TABLE %s ADD COLUMN %s %s`, table, column, ddl))
	if err != nil && !strings.Contains(err.Error(), "duplicate column") {
		return err
	}
	return nil
}
