package database

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

func browseFixture(t *testing.T) *Manager {
	t.Helper()
	path := filepath.Join(t.TempDir(), "browse.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`CREATE TABLE items(id INTEGER PRIMARY KEY, name TEXT, qty INTEGER);
		INSERT INTO items(name, qty) VALUES ('apple', 5), ('Apricot', 12), ('50% off', 1), ('banana', NULL), ('a_b', 7)`)
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	m, err := New(map[string]ConnectionConfig{"local": {Driver: "sqlite", Path: path}}, "/")
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestFiltersOnSQLite(t *testing.T) {
	m := browseFixture(t)
	ctx := context.Background()
	for _, tt := range []struct {
		filters []Filter
		want    int64
	}{
		{[]Filter{{Column: "name", Op: OpContains, Value: "ap"}}, 2},
		{[]Filter{{Column: "name", Op: OpContains, Value: "%"}}, 1},
		{[]Filter{{Column: "name", Op: OpStartsWith, Value: "a_"}}, 1},
		{[]Filter{{Column: "qty", Op: OpGreater, Value: "5"}}, 2},
		{[]Filter{{Column: "qty", Op: OpIn, Value: "1, 5,7"}}, 3},
		{[]Filter{{Column: "qty", Op: OpNull}}, 1},
		{[]Filter{{Column: "qty", Op: OpNotNull}, {Column: "name", Op: OpNotEquals, Value: "apple"}}, 3},
		{nil, 5},
	} {
		opts := RowOptions{Filters: tt.filters}
		n, exact, err := m.RowCount(ctx, "local", "main", "items", false, opts)
		if err != nil || !exact || n != tt.want {
			t.Errorf("RowCount(%v) = %d, %v, %v; want %d", tt.filters, n, exact, err, tt.want)
		}
		rows, err := m.RowsWithOptions(ctx, "local", "main", "items", 0, 10, false, opts)
		if err != nil || int64(len(rows.Rows)) != tt.want {
			t.Errorf("Rows(%v) = %d rows, %v", tt.filters, len(rows.Rows), err)
		}
	}
	if _, _, err := m.RowCount(ctx, "local", "main", "items", false, RowOptions{Filters: []Filter{{Column: "nope", Op: OpEquals}}}); err == nil {
		t.Error("unknown filter column accepted")
	}
	if _, _, err := m.RowCount(ctx, "local", "main", "items", false, RowOptions{Filters: []Filter{{Column: "qty", Op: OpIn, Value: " , "}}}); err == nil {
		t.Error("empty list accepted")
	}
}

func TestWhereClausePerDialect(t *testing.T) {
	known := func(string) bool { return true }
	opts := RowOptions{Filters: []Filter{{Column: "name", Op: OpContains, Value: "x"}, {Column: "id", Op: OpIn, Value: "1,2"}}}
	for driver, want := range map[string]string{
		"postgres":  ` WHERE CAST("name" AS text) ILIKE $1 ESCAPE '\' AND "id" IN ($2, $3)`,
		"sqlserver": ` WHERE CAST([name] AS nvarchar(max)) LIKE @p1 ESCAPE '\' AND [id] IN (@p2, @p3)`,
		"mysql":     " WHERE `name` LIKE ? ESCAPE '\\' AND `id` IN (?, ?)",
	} {
		got, args, err := whereClause(driver, opts, known)
		if err != nil || got != want || len(args) != 3 || args[0] != "%x%" {
			t.Errorf("%s: %q %v %v", driver, got, args, err)
		}
	}
}

func TestCopyStatements(t *testing.T) {
	table := Table{Schema: "app", Name: "items", Columns: []Column{{Name: "id", PrimaryKey: true}, {Name: "name"}, {Name: "ok"}}}
	r := Result{Columns: []string{"id", "name", "ok"}, Rows: [][]any{{int64(1), `it's \ fine`, true}, {int64(2), nil, false}}}
	got, err := CopyStatements("mysql", table, r, []int{0, 1}, false)
	want := "INSERT INTO `app`.`items` (`id`, `name`, `ok`) VALUES (1, 'it''s \\\\ fine', TRUE);\nINSERT INTO `app`.`items` (`id`, `name`, `ok`) VALUES (2, NULL, FALSE);"
	if err != nil || got != want {
		t.Errorf("insert:\n got %s\nwant %s (%v)", got, want, err)
	}
	got, err = CopyStatements("sqlserver", table, r, []int{0}, true)
	if err != nil || got != `UPDATE [app].[items] SET [name] = N'it''s \ fine', [ok] = 1 WHERE [id] = 1;` {
		t.Errorf("update: %s %v", got, err)
	}
	r.Clipped = map[Cell]bool{{Row: 0, Col: 1}: true}
	if _, err := CopyStatements("postgres", table, r, []int{0}, false); err == nil || !strings.Contains(err.Error(), "shortened") {
		t.Errorf("clipped row copied: %v", err)
	}
}
