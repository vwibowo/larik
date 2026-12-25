package database

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestValidSQLIgnoresSemicolonsInLiteralsAndComments(t *testing.T) {
	for _, q := range []string{
		"SELECT * FROM notes WHERE body = 'a;b'",
		"SELECT 1 -- trailing; comment",
		"/* note; */ SELECT 1;",
		"SELECT \"odd;name\" FROM notes",
	} {
		if err := validSQL(q, "sqlite"); err != nil {
			t.Errorf("validSQL(%q) = %v", q, err)
		}
	}
	if err := validSQL("SELECT $$a;b$$", "postgres"); err != nil {
		t.Errorf("dollar quote: %v", err)
	}
	if err := validSQL(`SELECT 'it\'s;' FROM t`, "mysql"); err != nil {
		t.Errorf("MySQL backslash escape: %v", err)
	}
	for _, q := range []string{"SELECT 1; DROP TABLE notes", "DELETE FROM notes", "SELECT 1; SELECT 2"} {
		if err := validSQL(q, "sqlite"); err == nil {
			t.Errorf("validSQL(%q) accepted", q)
		}
	}
	if err := validSQL("PRAGMA table_info(notes)", "sqlite"); err != nil {
		t.Errorf("SQLite pragma: %v", err)
	}
	if err := validSQL("PRAGMA table_info(notes)", "postgres"); err == nil {
		t.Error("PRAGMA accepted outside SQLite")
	}
}

func TestSQLServerGuardDoesNotTreatTempTablesAsComments(t *testing.T) {
	for _, q := range []string{
		"SELECT * FROM #t KILL 52",
		"SELECT 1 SHUTDOWN",
		"SELECT 1 WAITFOR DELAY '00:01'",
		"SELECT 1 DBCC CHECKDB",
		"SELECT 1 BACKUP DATABASE app TO DISK = 'x'",
		"SELECT 1 SET IMPLICIT_TRANSACTIONS OFF",
		"SELECT 1 DECLARE @x int",
	} {
		if err := validRemoteSQL(q, "sqlserver"); err == nil {
			t.Errorf("SQL Server accepted %q", q)
		}
	}
	if err := validRemoteSQL("SELECT * FROM #t", "sqlserver"); err != nil {
		t.Errorf("temp table rejected: %v", err)
	}
	if err := validRemoteSQL("SELECT 1 # comment INSERT", "mysql"); err != nil {
		t.Errorf("MySQL # comment: %v", err)
	}
}

func TestSplitStatements(t *testing.T) {
	tests := []struct {
		driver, script string
		want           []string
	}{
		{"sqlite", "INSERT INTO t VALUES ('a;b'); -- c;\nDELETE FROM t;;", []string{"INSERT INTO t VALUES ('a;b')", "-- c;\nDELETE FROM t"}},
		{"sqlite", "CREATE TRIGGER tr AFTER INSERT ON t BEGIN UPDATE t SET n = CASE WHEN 1 THEN 2 END; DELETE FROM u; END; SELECT 1",
			[]string{"CREATE TRIGGER tr AFTER INSERT ON t BEGIN UPDATE t SET n = CASE WHEN 1 THEN 2 END; DELETE FROM u; END", "SELECT 1"}},
		{"mysql", "CREATE PROCEDURE p() BEGIN IF 1 THEN SELECT 1; END IF; SELECT 2; END; CALL p()",
			[]string{"CREATE PROCEDURE p() BEGIN IF 1 THEN SELECT 1; END IF; SELECT 2; END", "CALL p()"}},
		{"postgres", "CREATE FUNCTION f() RETURNS int AS $body$ BEGIN RETURN 1; END $body$ LANGUAGE plpgsql; SELECT $1",
			[]string{"CREATE FUNCTION f() RETURNS int AS $body$ BEGIN RETURN 1; END $body$ LANGUAGE plpgsql", "SELECT $1"}},
		{"sqlserver", "CREATE TABLE t (a int); INSERT t VALUES (1)\nGO\nCREATE PROCEDURE p AS SELECT 1\n go \n",
			[]string{"CREATE TABLE t (a int); INSERT t VALUES (1)", "CREATE PROCEDURE p AS SELECT 1"}},
		{"sqlite", "BEGIN; INSERT INTO t VALUES (1); COMMIT;", []string{"BEGIN", "INSERT INTO t VALUES (1)", "COMMIT"}},
		{"sqlite", " -- only a comment\n", nil},
	}
	for _, tt := range tests {
		if got := SplitStatements(tt.script, tt.driver); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("SplitStatements(%s, %q)\n got %q\nwant %q", tt.driver, tt.script, got, tt.want)
		}
	}
}

func TestDestructive(t *testing.T) {
	for script, want := range map[string]bool{
		"DROP TABLE t":                          true,
		"TRUNCATE t":                            true,
		"ALTER TABLE t ADD c int":               true,
		"DELETE FROM t":                         true,
		"UPDATE t SET a = 1":                    true,
		"DELETE FROM t WHERE id = 1":            false,
		"UPDATE t SET a = 'where' WHERE id = 1": false,
		"UPDATE t SET a = 'WHERE'":              true,
		"INSERT INTO t VALUES (1)":              false,
		"SELECT 1; DROP VIEW v":                 true,
	} {
		if got := Destructive(script, "sqlite") != ""; got != want {
			t.Errorf("Destructive(%q) = %v, want %v", script, got, want)
		}
	}
}

func TestShortenKeepsCharactersWhole(t *testing.T) {
	s := strings.Repeat("a", maxTextValue-1) + "é" + "tail"
	got, cut := shorten(s)
	if !cut || !utf8.ValidString(got) || !strings.HasSuffix(got, "a…") {
		t.Fatalf("shorten() = …%q, %v", got[len(got)-8:], cut)
	}
}

func TestBoundedShowsByteTypesAsText(t *testing.T) {
	r := &dialectRecorder{result: &dialectRows{
		cols:  []string{"at", "amount", "id", "photo", "body"},
		kinds: []string{"DATETIME", "DECIMAL", "UNIQUEIDENTIFIER", "VARBINARY", "TEXT"},
		values: [][]driver.Value{{
			[]byte("2024-01-02 03:04:05"), []byte("12.50"),
			[]byte{0x33, 0x22, 0x11, 0x00, 0x55, 0x44, 0x77, 0x66, 0x88, 0x99, 0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0xff},
			[]byte{1, 2}, []byte(strings.Repeat("x", maxTextValue+10)),
		}},
	}}
	driverName := registerTestDriver("larik-test-byte-types", dialectDriver{r})
	db, err := sql.Open(driverName, "")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	conn, err := db.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	result, err := bounded(context.Background(), conn, nil, "SELECT", 10)
	if err != nil {
		t.Fatal(err)
	}
	row := result.Rows[0]
	if row[0] != "2024-01-02 03:04:05" || row[1] != "12.50" || row[2] != "00112233-4455-6677-8899-AABBCCDDEEFF" || row[3] != "0x0102" {
		t.Fatalf("values: %q", row)
	}
	if result.IsClipped(0, 0) || result.IsClipped(0, 2) || !result.IsClipped(0, 3) || !result.IsClipped(0, 4) {
		t.Fatalf("clipped cells: %v", result.Clipped)
	}
}
