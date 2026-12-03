package session

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/socraticmind/psychd/internal/domain"

	_ "modernc.org/sqlite" // 纯 Go 驱动：不需要 CGO，交叉编译与"双击就跑"都省事
)

// SQLite 是落库实现，对位 Java 的 JdbcCbtSessionStore。
//
// 取舍：会话是一个聚合，整轮读写都是"取整条、改、写回"，
// 所以这里只存一张表 + 一份 JSON payload，而不是把 messages/trace 拆成子表。
// 拆表的收益在报表查询，这个产品暂时没有那种需求；等有，再加投影表。
type SQLite struct {
	db Querier
}

// Querier 是会话存储需要的最小连接能力。
//
// 抽成接口而不是直接收 *sql.DB：PostgreSQL 档要复用 storage 已经开好的连接池，
// 那边已经把 ? 换成 $n 了，这里就不必再写第二套 SQL。
type Querier interface {
	Exec(query string, args ...any) (sql.Result, error)
	Query(query string, args ...any) (*sql.Rows, error)
	QueryRow(query string, args ...any) *sql.Row
	Close() error
}

// NewFromConn 用外部连接建会话存储（PostgreSQL 档或"会话与账号同一个文件"时用）。
// 表结构由 storage 那边统一建，这里不再重复执行 DDL。
func NewFromConn(q Querier) *SQLite { return &SQLite{db: q} }

const schema = `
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

// OpenSQLite 打开（必要时创建）数据库文件，并确保表结构存在。
func OpenSQLite(path string) (*SQLite, error) {
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("创建数据目录失败：%w", err)
		}
	}
	// busy_timeout 让并发写排队而不是立刻报 SQLITE_BUSY；WAL 让读不阻塞写。
	dsn := path + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("打开 SQLite 失败：%w", err)
	}
	db.SetMaxOpenConns(1) // 单写者：会话写是短事务，串行比锁竞争更省心
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("建表失败：%w", err)
	}
	return &SQLite{db: db}, nil
}

func (s *SQLite) Find(id string) (*domain.Session, error) {
	var payload string
	err := s.db.QueryRow(`SELECT payload FROM cbt_sessions WHERE id = ?`, id).Scan(&payload)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, domain.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return decode(payload)
}

func (s *SQLite) Save(sess *domain.Session) error {
	if sess == nil || sess.ID == "" {
		return domain.ErrNotFound
	}
	payload, err := json.Marshal(sess)
	if err != nil {
		return fmt.Errorf("序列化会话失败：%w", err)
	}
	_, err = s.db.Exec(`
INSERT INTO cbt_sessions (id, user_id, account_id, stage, status, created_ns, updated_ns, payload)
VALUES (?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET
  account_id = excluded.account_id,
  stage      = excluded.stage,
  status     = excluded.status,
  updated_ns = excluded.updated_ns,
  payload    = excluded.payload`,
		sess.ID, sess.UserID, sess.AccountID, string(sess.Stage), sess.SafetyStatus,
		sess.CreatedAt.UnixNano(), sess.UpdatedAt.UnixNano(), string(payload))
	return err
}

func (s *SQLite) List(userID, accountID string) ([]*domain.Session, error) {
	return s.query(userID, accountID, time.Time{}, "", 0)
}

func (s *SQLite) ListPage(userID, accountID string, before time.Time, beforeID string, limit int) ([]*domain.Session, error) {
	return s.query(userID, accountID, before, beforeID, limit)
}

// query 用一条 SQL 打完"归属过滤 + 游标 + 排序"。
// 游标条件用 (created_ns, id) 的字典序比较，与内存实现保持同一语义。
func (s *SQLite) query(userID, accountID string, before time.Time, beforeID string, limit int) ([]*domain.Session, error) {
	sqlText := `SELECT payload FROM cbt_sessions
WHERE stage <> 'FREE' AND `
	args := []any{}
	if accountID != "" {
		sqlText += `account_id = ?`
		args = append(args, accountID)
	} else {
		sqlText += `user_id = ?`
		args = append(args, userID)
	}
	if !before.IsZero() {
		sqlText += ` AND (created_ns < ? OR (created_ns = ? AND id < ?))`
		args = append(args, before.UnixNano(), before.UnixNano(), beforeID)
	}
	sqlText += ` ORDER BY created_ns DESC, id DESC`
	if limit > 0 {
		sqlText += ` LIMIT ?`
		args = append(args, limit)
	}

	rows, err := s.db.Query(sqlText, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]*domain.Session, 0, 32)
	for rows.Next() {
		var payload string
		if err := rows.Scan(&payload); err != nil {
			return nil, err
		}
		sess, err := decode(payload)
		if err != nil {
			return nil, err
		}
		out = append(out, sess)
	}
	return out, rows.Err()
}

// ListFree 走 updated_ns 排序：门外没有阶段，更新时间才是这段对话的位置。
func (s *SQLite) ListFree(userID, accountID string, limit int) ([]*domain.Session, error) {
	sqlText := `SELECT payload FROM cbt_sessions WHERE stage = 'FREE' AND `
	args := []any{}
	if accountID != "" {
		sqlText += `account_id = ?`
		args = append(args, accountID)
	} else {
		sqlText += `user_id = ?`
		args = append(args, userID)
	}
	sqlText += ` ORDER BY updated_ns DESC, id DESC`
	if limit > 0 {
		sqlText += ` LIMIT ?`
		args = append(args, limit)
	}

	rows, err := s.db.Query(sqlText, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]*domain.Session, 0, 8)
	for rows.Next() {
		var payload string
		if err := rows.Scan(&payload); err != nil {
			return nil, err
		}
		sess, err := decode(payload)
		if err != nil {
			return nil, err
		}
		out = append(out, sess)
	}
	return out, rows.Err()
}

func (s *SQLite) FindOpenFree(userID, accountID string) (*domain.Session, error) {
	sqlText := `SELECT payload FROM cbt_sessions WHERE stage = 'FREE' AND `
	args := []any{}
	if accountID != "" {
		sqlText += `account_id = ?`
		args = append(args, accountID)
	} else {
		sqlText += `user_id = ?`
		args = append(args, userID)
	}
	sqlText += ` ORDER BY created_ns DESC, id DESC LIMIT 1`

	var payload string
	err := s.db.QueryRow(sqlText, args...).Scan(&payload)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, domain.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return decode(payload)
}

// ListAll 跨用户列出全部会话，按创建时间倒序。
func (s *SQLite) ListAll(limit int) ([]*domain.Session, error) {
	if limit <= 0 {
		limit = 200
	}
	rows, err := s.db.Query(`SELECT payload FROM cbt_sessions ORDER BY created_ns DESC, id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]*domain.Session, 0, 32)
	for rows.Next() {
		var payload string
		if err := rows.Scan(&payload); err != nil {
			return nil, err
		}
		sess, err := decode(payload)
		if err != nil {
			return nil, err
		}
		out = append(out, sess)
	}
	return out, rows.Err()
}

func (s *SQLite) Close() error { return s.db.Close() }

func (s *SQLite) CountClaimable(userID string) (int, error) {
	var n int
	err := s.db.QueryRow(
		`SELECT COUNT(*) FROM cbt_sessions WHERE user_id = ? AND account_id = ''`, userID).Scan(&n)
	return n, err
}

// Claim 只认"还没被认领"的会话：已经属于别的账号的不动。
func (s *SQLite) Claim(userID, accountID string) (int, error) {
	res, err := s.db.Exec(
		`UPDATE cbt_sessions SET account_id = ? WHERE user_id = ? AND account_id = ''`,
		accountID, userID)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	if n > 0 {
		// payload 里也存着 accountId，行更新后要同步，否则读出来是旧值。
		rows, err := s.db.Query(`SELECT id, payload FROM cbt_sessions WHERE account_id = ?`, accountID)
		if err != nil {
			return int(n), nil
		}
		defer rows.Close()
		type row struct{ id, payload string }
		var todo []row
		for rows.Next() {
			var r row
			if err := rows.Scan(&r.id, &r.payload); err == nil {
				todo = append(todo, r)
			}
		}
		for _, r := range todo {
			sess, err := decode(r.payload)
			if err != nil {
				continue
			}
			sess.AccountID = accountID
			_ = s.Save(sess)
		}
	}
	return int(n), nil
}

func (s *SQLite) ReleaseAccount(accountID string) (int, error) {
	rows, err := s.db.Query(`SELECT payload FROM cbt_sessions WHERE account_id = ?`, accountID)
	if err != nil {
		return 0, err
	}
	var sessions []*domain.Session
	for rows.Next() {
		var payload string
		if err := rows.Scan(&payload); err == nil {
			if sess, err := decode(payload); err == nil {
				sessions = append(sessions, sess)
			}
		}
	}
	rows.Close()

	for _, sess := range sessions {
		sess.AccountID = ""
		if err := s.Save(sess); err != nil {
			return 0, err
		}
	}
	if _, err := s.db.Exec(`UPDATE cbt_sessions SET account_id = '' WHERE account_id = ?`, accountID); err != nil {
		return 0, err
	}
	return len(sessions), nil
}

func decode(payload string) (*domain.Session, error) {
	var sess domain.Session
	if err := json.Unmarshal([]byte(payload), &sess); err != nil {
		return nil, fmt.Errorf("会话数据损坏：%w", err)
	}
	return &sess, nil
}
