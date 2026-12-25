package database

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	mysql "github.com/go-sql-driver/mysql"
)

func count(t *testing.T, path, query string) int {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var n int
	if err := db.QueryRow(query).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestExecuteWritesSQLite(t *testing.T) {
	m, path := fixture(t)
	ctx := context.Background()
	got, err := m.Execute(ctx, "local", "INSERT INTO notes(body) VALUES ('third')", 10)
	if err != nil || got.RowsAffected != 1 || got.HasRows {
		t.Fatalf("insert: %+v %v", got, err)
	}
	got, err = m.Execute(ctx, "local", "UPDATE notes SET body = upper(body) RETURNING id, body", 10)
	if err != nil || !got.HasRows || len(got.Rows) != 3 {
		t.Fatalf("update returning: %+v %v", got, err)
	}
	got, err = m.Execute(ctx, "local", "SELECT body FROM notes ORDER BY id", 10)
	if err != nil || got.Rows[0][0] != "HELLO" {
		t.Fatalf("select: %+v %v", got, err)
	}
	// One failing statement rolls back the whole script.
	if _, err := m.Execute(ctx, "local", "DELETE FROM notes; INSERT INTO missing VALUES (1)", 10); err == nil || !strings.Contains(err.Error(), "statement 2 of 2") {
		t.Fatalf("script error: %v", err)
	}
	if n := count(t, path, "SELECT count(*) FROM notes"); n != 3 {
		t.Fatalf("rollback left %d rows", n)
	}
	if _, err := m.Schema(ctx, "local", false); err != nil {
		t.Fatal(err)
	}
	got, err = m.Execute(ctx, "local", "CREATE TABLE tags(id INTEGER PRIMARY KEY, name TEXT NOT NULL DEFAULT 'x'); INSERT INTO tags(name) VALUES ('a')", 10)
	if err != nil || !got.ChangedSchema || got.Statements != 2 {
		t.Fatalf("create: %+v %v", got, err)
	}
	if _, err := m.Rows(ctx, "local", "main", "tags", 0, 10, false); err != nil {
		t.Fatalf("new table after DDL: %v", err)
	}
	for _, q := range []string{
		"ATTACH DATABASE '" + filepath.Join(t.TempDir(), "other.db") + "' AS other",
		"SELECT load_extension('x')",
	} {
		if _, err := m.Execute(ctx, "local", q, 10); err == nil {
			t.Errorf("Execute(%q) allowed", q)
		}
	}
	// Agents stay read only.
	if _, err := m.Query(ctx, "local", "DELETE FROM notes", 10, true); err == nil {
		t.Fatal("agent query wrote")
	}
}

func TestExecuteRespectsReadOnlyProfile(t *testing.T) {
	_, path := fixture(t)
	m, err := New(map[string]ConnectionConfig{"local": {Driver: "sqlite", Path: path, ReadOnly: true}}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := m.Execute(ctx, "local", "DELETE FROM notes", 10); err == nil {
		t.Fatal("read-only profile deleted rows")
	}
	got, err := m.Execute(ctx, "local", "SELECT count(*) FROM notes", 10)
	if err != nil || !got.HasRows || got.Rows[0][0] != int64(2) {
		t.Fatalf("read-only select: %+v %v", got, err)
	}
	if _, err := m.ApplyChanges(ctx, "local", "main", "notes", []RowChange{{Kind: ChangeDelete, Key: map[string]any{"id": int64(1)}}}); err == nil {
		t.Fatal("read-only profile applied changes")
	}
}

func TestApplyChanges(t *testing.T) {
	m, path := fixture(t)
	ctx := context.Background()
	n, err := m.ApplyChanges(ctx, "local", "main", "notes", []RowChange{
		{Kind: ChangeUpdate, Key: map[string]any{"id": int64(1)}, Original: map[string]any{"body": "hello"}, Values: map[string]CellValue{"body": {Text: "hi"}}},
		{Kind: ChangeInsert, Values: map[string]CellValue{"body": {Text: "new"}, "id": {Default: true}}},
		{Kind: ChangeDelete, Key: map[string]any{"id": int64(2)}},
	})
	if err != nil || n != 3 {
		t.Fatalf("apply: %d %v", n, err)
	}
	if got := count(t, path, "SELECT count(*) FROM notes WHERE body IN ('hi','new')"); got != 2 {
		t.Fatalf("after apply: %d matching rows", got)
	}
	// A stale original value means someone else changed the row: nothing is saved.
	_, err = m.ApplyChanges(ctx, "local", "main", "notes", []RowChange{
		{Kind: ChangeInsert, Values: map[string]CellValue{"body": {Text: "lost"}}},
		{Kind: ChangeUpdate, Key: map[string]any{"id": int64(1)}, Original: map[string]any{"body": "hello"}, Values: map[string]CellValue{"body": {Null: true}}},
	})
	if err == nil || !strings.Contains(err.Error(), "no matching row") {
		t.Fatalf("conflict: %v", err)
	}
	if got := count(t, path, "SELECT count(*) FROM notes WHERE body = 'lost' OR body IS NULL"); got != 0 {
		t.Fatal("conflicting batch was partly saved")
	}
	if _, err := m.ApplyChanges(ctx, "local", "main", "notes", []RowChange{{Kind: ChangeUpdate, Key: map[string]any{"id": int64(1)}, Values: map[string]CellValue{"nope": {Text: "x"}}}}); err == nil {
		t.Fatal("unknown column accepted")
	}
	if _, err := m.ApplyChanges(ctx, "local", "main", "notes", []RowChange{{Kind: ChangeDelete, Key: map[string]any{}}}); err == nil {
		t.Fatal("delete without key accepted")
	}
}

func TestChangeStatementsPerDialect(t *testing.T) {
	table := Table{Schema: "app", Name: "order]items", Type: "BASE TABLE", Columns: []Column{
		{Name: "id", Type: "int", PrimaryKey: true}, {Name: "body", Type: "varchar(20)"}, {Name: "meta", Type: "json"},
	}}
	changes := []RowChange{{Kind: ChangeUpdate, Key: map[string]any{"id": int64(7)},
		Original: map[string]any{"body": "it's", "meta": "{}"},
		Values:   map[string]CellValue{"body": {Text: "new"}, "meta": {Null: true}}}}
	for driver, want := range map[string]string{
		"postgres":  `UPDATE "app"."order]items" SET "body" = $1, "meta" = NULL WHERE "id" = $2 AND "body" = $3`,
		"mysql":     "UPDATE `app`.`order]items` SET `body` = ?, `meta` = NULL WHERE `id` = ? AND `body` = ?",
		"sqlserver": `UPDATE [app].[order]]items] SET [body] = @p1, [meta] = NULL WHERE [id] = @p2 AND [body] = @p3`,
	} {
		got, err := ChangeStatements(driver, table, changes)
		if err != nil || len(got) != 1 || got[0].SQL != want || len(got[0].Args) != 3 {
			t.Errorf("%s: %+v %v", driver, got, err)
			continue
		}
		if p := Preview(driver, got[0]); !strings.Contains(p, "= 'new'") || !strings.Contains(p, "= 'it''s'") || !strings.Contains(p, "= 7") {
			t.Errorf("%s preview: %s", driver, p)
		}
	}
	got, _ := ChangeStatements("mysql", table, []RowChange{{Kind: ChangeInsert}})
	if got[0].SQL != "INSERT INTO `app`.`order]items` () VALUES ()" {
		t.Errorf("MySQL default insert: %s", got[0].SQL)
	}
	view := table
	view.Type = "VIEW"
	if _, err := ChangeStatements("postgres", view, changes); err == nil {
		t.Error("view rows accepted for change")
	}
}

func TestRowsUseCachedSchema(t *testing.T) {
	r := &dialectRecorder{}
	driverName := registerTestDriver("larik-test-schema-cache", dialectDriver{r})
	t.Setenv("LARIK_TEST_CACHE_URL", "postgres://reader:secret@localhost:5432/app")
	m, err := New(map[string]ConnectionConfig{"pg": {Driver: "postgres", URLEnv: "LARIK_TEST_CACHE_URL"}}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m.openPostgres = func(dsn string) (*sql.DB, error) { return sql.Open(driverName, dsn) }
	if _, err := m.Schema(context.Background(), "pg", false); err != nil {
		t.Fatal(err)
	}
	before := len(r.calls)
	for offset := range 3 {
		if _, err := m.Rows(context.Background(), "pg", "app", "order]items", offset, 1, false); err != nil {
			t.Fatal(err)
		}
	}
	if got := len(r.calls) - before; got != 3 {
		t.Fatalf("three pages ran %d queries; schema was read again", got)
	}
	// A column the cache does not know triggers one fresh read.
	if _, err := m.RowsWithOptions(context.Background(), "pg", "app", "order]items", 0, 1, false, RowOptions{SortColumn: "missing"}); err == nil {
		t.Fatal("unknown sort column accepted")
	}
}

func TestMySQLWriteConnectionCountsMatchedRows(t *testing.T) {
	r := &dialectRecorder{}
	driverName := registerTestDriver("larik-test-mysql-found-rows", dialectDriver{r})
	m, err := New(map[string]ConnectionConfig{"my": {Driver: "mysql", Host: "localhost", Port: 3306, Database: "app", User: "u", Password: "p"}}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m.openMySQL = func(dsn string) (*sql.DB, error) { return sql.Open(driverName, dsn) }
	conn, finish, err := m.writeConnection(context.Background(), m.profiles["my"])
	if err != nil {
		t.Fatal(err)
	}
	conn.Close()
	finish(nil)
	cfg, err := mysql.ParseDSN(r.dsn)
	if err != nil || !cfg.ClientFoundRows {
		t.Fatalf("write DSN %q lacks clientFoundRows: %v", r.dsn, err)
	}
}
