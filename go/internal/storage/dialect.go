package storage

import (
	"database/sql"
	"fmt"
	"strings"
)

// Dialect 是 SQL 方言。只有两种：SQLite（零依赖默认档）与 PostgreSQL（与 Java 版同一种库）。
type Dialect string

const (
	// DialectSQLite 是默认档：一个文件、无 CGO、不需要外部服务。
	DialectSQLite Dialect = "sqlite"
	// DialectPostgres 用于"和 Java 版共用一个库"或需要并发写的部署。
	DialectPostgres Dialect = "postgres"
)

// tx 是事务的最小接口。SQLite 直接用 *sql.Tx；PostgreSQL 外面再包一层做占位符重绑。
type tx interface {
	Exec(query string, args ...any) (sql.Result, error)
	Query(query string, args ...any) (*sql.Rows, error)
	QueryRow(query string, args ...any) *sql.Row
	Commit() error
	Rollback() error
}

// Conn 是连接的最小接口（会话存储复用同一个连接池）。
//
// 之所以不直接用 *sql.DB：PostgreSQL 的占位符是 $1/$2，而现有 70 多处 SQL 都写的是 ?。
// 在这里做一次替换，比改七十条语句、并让两套写法在代码里并存要可靠得多——
// 也让"换库"真的只改一个环境变量，而不是改一遍业务代码。
type Conn interface {
	Exec(query string, args ...any) (sql.Result, error)
	Query(query string, args ...any) (*sql.Rows, error)
	QueryRow(query string, args ...any) *sql.Row
	Begin() (tx, error)
	Close() error
}

// sqliteConn 原样透传。
type sqliteConn struct{ db *sql.DB }

func (c sqliteConn) Exec(q string, args ...any) (sql.Result, error) { return c.db.Exec(q, args...) }
func (c sqliteConn) Query(q string, args ...any) (*sql.Rows, error) { return c.db.Query(q, args...) }
func (c sqliteConn) QueryRow(q string, args ...any) *sql.Row        { return c.db.QueryRow(q, args...) }
func (c sqliteConn) Close() error                                   { return c.db.Close() }

func (c sqliteConn) Begin() (tx, error) {
	t, err := c.db.Begin()
	if err != nil {
		return nil, err
	}
	return t, nil
}

// pgConn 在每个入口把 ? 换成 $n。
type pgConn struct{ db *sql.DB }

func (c pgConn) Exec(q string, args ...any) (sql.Result, error) {
	return c.db.Exec(rebind(q), args...)
}
func (c pgConn) Query(q string, args ...any) (*sql.Rows, error) {
	return c.db.Query(rebind(q), args...)
}
func (c pgConn) QueryRow(q string, args ...any) *sql.Row {
	return c.db.QueryRow(rebind(q), args...)
}
func (c pgConn) Close() error { return c.db.Close() }

func (c pgConn) Begin() (tx, error) {
	t, err := c.db.Begin()
	if err != nil {
		return nil, err
	}
	return pgTx{Tx: t}, nil
}

// pgTx 让事务里的语句也走同一套重绑。
type pgTx struct{ *sql.Tx }

func (t pgTx) Exec(q string, args ...any) (sql.Result, error) { return t.Tx.Exec(rebind(q), args...) }
func (t pgTx) Query(q string, args ...any) (*sql.Rows, error) { return t.Tx.Query(rebind(q), args...) }
func (t pgTx) QueryRow(q string, args ...any) *sql.Row        { return t.Tx.QueryRow(rebind(q), args...) }

// rebind 把 ? 顺序换成 $1、$2……
//
// 单引号字符串里的 ? 不换（'真的吗？' 这类中文文案里会出现问号，
// 而它属于字面量，不是占位符）；PostgreSQL 的 $$ 引用在本项目里没用到，不处理。
func rebind(query string) string {
	if !strings.ContainsRune(query, '?') {
		return query
	}
	var b strings.Builder
	b.Grow(len(query) + 8)
	n := 0
	inQuote := false
	for i := 0; i < len(query); i++ {
		c := query[i]
		switch {
		case c == '\'':
			// '' 是转义的单引号，成对出现时不算开合。
			if inQuote && i+1 < len(query) && query[i+1] == '\'' {
				b.WriteString("''")
				i++
				continue
			}
			inQuote = !inQuote
			b.WriteByte(c)
		case c == '?' && !inQuote:
			n++
			b.WriteString(fmt.Sprintf("$%d", n))
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}
