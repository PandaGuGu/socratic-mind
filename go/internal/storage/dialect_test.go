package storage

import (
	"regexp"
	"sort"
	"strings"
	"testing"
)

func TestRebind(t *testing.T) {
	cases := []struct{ in, want string }{
		{"SELECT 1", "SELECT 1"},
		{"SELECT * FROM t WHERE a = ? AND b = ?", "SELECT * FROM t WHERE a = $1 AND b = $2"},
		// 中文文案里的问号是字面量，不是占位符。
		{"SELECT '真的吗？' FROM t WHERE id = ?", "SELECT '真的吗？' FROM t WHERE id = $1"},
		{"SELECT 'it''s ?' , ? FROM t", "SELECT 'it''s ?' , $1 FROM t"},
		{"UPDATE t SET a = ? WHERE id = ?", "UPDATE t SET a = $1 WHERE id = $2"},
	}
	for _, c := range cases {
		if got := rebind(c.in); got != c.want {
			t.Errorf("rebind(%q) = %q，期望 %q", c.in, got, c.want)
		}
	}
}

func TestSplitStatements(t *testing.T) {
	script := `
-- 注释不算语句
CREATE TABLE IF NOT EXISTS a (
  id TEXT
);
CREATE INDEX IF NOT EXISTS ia ON a(id);
`
	stmts := splitStatements(script)
	if len(stmts) != 2 {
		t.Fatalf("应切出 2 条语句，实际 %d：%v", len(stmts), stmts)
	}
	for _, s := range stmts {
		if !strings.HasSuffix(strings.TrimSpace(s), ";") {
			t.Errorf("语句应以分号结束：%q", s)
		}
	}
}

// TestSchemaParity 保证两种方言建的是同一批表。
//
// 这一条不是形式主义：加表时只改一边，SQLite 档测试全绿、PG 档启动就报"表不存在"，
// 而那个错误只有真的部署到 PG 才会出现。
func TestSchemaParity(t *testing.T) {
	tableRe := regexp.MustCompile(`(?i)CREATE TABLE IF NOT EXISTS\s+([a-z_]+)`)

	sqliteTables := map[string]bool{}
	for _, stmt := range splitStatements(schema + sessionSchema + assessmentSchemaSQLite + alertSchemaSQLite) {
		for _, m := range tableRe.FindAllStringSubmatch(stmt, -1) {
			sqliteTables[strings.ToLower(m[1])] = true
		}
	}
	pgTables := map[string]bool{}
	for _, stmt := range splitStatements(pgSchema(true) + pgSessionSchema + pgAssessmentSchema() + pgAlertSchema) {
		for _, m := range tableRe.FindAllStringSubmatch(stmt, -1) {
			pgTables[strings.ToLower(m[1])] = true
		}
	}

	if len(sqliteTables) == 0 || len(pgTables) == 0 {
		t.Fatalf("没解析出表名：sqlite=%d pg=%d", len(sqliteTables), len(pgTables))
	}
	var missingInPG, missingInSQLite []string
	for name := range sqliteTables {
		if !pgTables[name] {
			missingInPG = append(missingInPG, name)
		}
	}
	for name := range pgTables {
		if !sqliteTables[name] {
			missingInSQLite = append(missingInSQLite, name)
		}
	}
	sort.Strings(missingInPG)
	sort.Strings(missingInSQLite)
	if len(missingInPG) > 0 {
		t.Errorf("PostgreSQL 缺这些表：%v", missingInPG)
	}
	if len(missingInSQLite) > 0 {
		t.Errorf("SQLite 缺这些表：%v", missingInSQLite)
	}
}

// TestEmbeddingColumn 确认"有没有 pgvector"只影响列类型，不影响表结构。
func TestEmbeddingColumn(t *testing.T) {
	if got := embeddingColumn(DialectSQLite, false); got != "BLOB" {
		t.Errorf("SQLite 向量列应为 BLOB，实际 %s", got)
	}
	if got := embeddingColumn(DialectPostgres, true); got != "vector" {
		t.Errorf("PG + pgvector 应为 vector，实际 %s", got)
	}
	if got := embeddingColumn(DialectPostgres, false); got != "TEXT" {
		t.Errorf("PG 无 pgvector 应退化为 TEXT，实际 %s", got)
	}
}

func TestVectorRoundTripText(t *testing.T) {
	vec := []float32{0.5, -1.25, 3}
	raw := encodeVectorText(vec)
	if raw != "[0.5,-1.25,3]" {
		t.Fatalf("文本格式变了：%s", raw)
	}
	back := decodeVector([]byte(raw))
	if len(back) != 3 || back[0] != 0.5 || back[1] != -1.25 || back[2] != 3 {
		t.Fatalf("解码不一致：%v", back)
	}
}

func TestVectorRoundTripBinary(t *testing.T) {
	vec := []float32{0.25, 0.75}
	back := decodeVector(encodeVector(vec))
	if len(back) != 2 || back[0] != 0.25 || back[1] != 0.75 {
		t.Fatalf("二进制解码不一致：%v", back)
	}
}
