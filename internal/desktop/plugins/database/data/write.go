package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ExecResult is the outcome of a SQL editor run. Result holds the last
// result set when a statement returned rows.
type ExecResult struct {
	Result
	HasRows       bool
	RowsAffected  int64
	Statements    int
	ChangedSchema bool
}

// Execute runs a script from the human's SQL editor. Read-only profiles
// get the read-only Query path. A single statement runs on its own, so
// statements that cannot run in a transaction (VACUUM, CREATE INDEX
// CONCURRENTLY) work; several statements share one transaction and are
// rolled back together when one fails. Agents never reach this method.
func (m *Manager) Execute(ctx context.Context, name, script string, limit int) (ExecResult, error) {
	p, err := m.profile(name, false)
	if err != nil {
		return ExecResult{}, err
	}
	if p.ReadOnly {
		result, err := m.Query(ctx, name, script, limit, false)
		return ExecResult{Result: result, HasRows: true, Statements: 1}, err
	}
	statements := SplitStatements(script, p.Driver)
	if len(statements) == 0 {
		return ExecResult{}, errors.New("enter a SQL statement")
	}
	ctx, cancel := m.withTimeout(ctx)
	defer cancel()
	conn, finish, err := m.writeConnection(ctx, p)
	if err != nil {
		return ExecResult{}, err
	}
	var tx *sql.Tx
	if len(statements) > 1 {
		if tx, err = conn.BeginTx(ctx, nil); err != nil {
			return ExecResult{}, finish(err)
		}
	}
	out := ExecResult{Statements: len(statements)}
	for i, statement := range statements {
		if changesSchema(statement, p.Driver) {
			out.ChangedSchema = true
		}
		if returnsRows(statement, p.Driver) {
			var result Result
			result, err = bounded(ctx, conn, tx, statement, limit)
			if err == nil && len(result.Columns) > 0 {
				out.Result, out.HasRows = result, true
			}
		} else {
			var res sql.Result
			if tx != nil {
				res, err = tx.ExecContext(ctx, statement)
			} else {
				res, err = conn.ExecContext(ctx, statement)
			}
			if err == nil {
				if n, e := res.RowsAffected(); e == nil && n > 0 {
					out.RowsAffected += n
				}
			}
		}
		if err != nil {
			if tx != nil {
				_ = tx.Rollback()
				err = fmt.Errorf("statement %d of %d failed, nothing was saved: %w", i+1, len(statements), err)
			}
			if out.ChangedSchema {
				m.Invalidate(name)
			}
			return ExecResult{}, finish(err)
		}
	}
	if tx != nil {
		if err := tx.Commit(); err != nil {
			return ExecResult{}, finish(err)
		}
	}
	if out.ChangedSchema {
		m.Invalidate(name)
	}
	return out, finish(nil)
}

// ChangeKind is the kind of change staged in the data grid.
type ChangeKind int

const (
	ChangeUpdate ChangeKind = iota
	ChangeInsert
	ChangeDelete
)

// CellValue is a new value for one column. Text is sent as a bound
// parameter and converted by the database to the column's type.
type CellValue struct {
	Text    string
	Null    bool
	Default bool
}

// RowChange is one staged grid change. Key holds the primary key values
// that identify an existing row. Original holds the loaded values of
// edited columns; when they are safe to compare, an update also requires
// them to be unchanged, so another session's edit is not overwritten.
type RowChange struct {
	Kind     ChangeKind
	Key      map[string]any
	Original map[string]any
	Values   map[string]CellValue
}

// Statement is one generated SQL statement and its bound arguments.
type Statement struct {
	SQL  string
	Args []any
	// Single is set for UPDATE and DELETE, which must affect exactly one row.
	Single bool
}

// ChangeStatements builds parameterized statements for staged changes.
// Column names must belong to the table and the key must be its full
// primary key.
func ChangeStatements(driver string, table Table, changes []RowChange) ([]Statement, error) {
	if !IsEditable(table.Type) {
		return nil, errors.New("only table rows can be changed")
	}
	columns := map[string]Column{}
	var primary []string
	for _, c := range table.Columns {
		columns[c.Name] = c
		if c.PrimaryKey {
			primary = append(primary, c.Name)
		}
	}
	target := quoteFor(driver, table.Schema) + "." + quoteFor(driver, table.Name)
	var out []Statement
	for _, change := range changes {
		var args []any
		param := func(v any) string {
			args = append(args, v)
			switch driver {
			case "postgres":
				return "$" + strconv.Itoa(len(args))
			case "sqlserver":
				return "@p" + strconv.Itoa(len(args))
			}
			return "?"
		}
		for name := range change.Values {
			if _, ok := columns[name]; !ok {
				return nil, fmt.Errorf("column %q not found", name)
			}
		}
		where := func() (string, error) {
			if len(primary) == 0 {
				return "", errors.New("table has no primary key; rows cannot be identified")
			}
			var parts []string
			for _, name := range primary {
				v, ok := change.Key[name]
				if !ok {
					return "", fmt.Errorf("primary key column %q is missing", name)
				}
				if v == nil {
					parts = append(parts, quoteFor(driver, name)+" IS NULL")
				} else {
					parts = append(parts, quoteFor(driver, name)+" = "+param(v))
				}
			}
			for _, name := range sortedKeys(change.Original) {
				column, ok := columns[name]
				if !ok || column.PrimaryKey || !comparable(driver, column.Type) {
					continue
				}
				if v := change.Original[name]; v == nil {
					parts = append(parts, quoteFor(driver, name)+" IS NULL")
				} else {
					parts = append(parts, quoteFor(driver, name)+" = "+param(v))
				}
			}
			return strings.Join(parts, " AND "), nil
		}
		switch change.Kind {
		case ChangeUpdate:
			if len(change.Values) == 0 {
				continue
			}
			var sets []string
			for _, name := range sortedKeys(change.Values) {
				sets = append(sets, quoteFor(driver, name)+" = "+valueSQL(change.Values[name], param))
			}
			w, err := where()
			if err != nil {
				return nil, err
			}
			out = append(out, Statement{SQL: "UPDATE " + target + " SET " + strings.Join(sets, ", ") + " WHERE " + w, Args: args, Single: true})
		case ChangeInsert:
			var names, values []string
			for _, name := range sortedKeys(change.Values) {
				v := change.Values[name]
				if v.Default {
					continue
				}
				names = append(names, quoteFor(driver, name))
				values = append(values, valueSQL(v, param))
			}
			statement := "INSERT INTO " + target
			switch {
			case len(names) > 0:
				statement += " (" + strings.Join(names, ", ") + ") VALUES (" + strings.Join(values, ", ") + ")"
			case driver == "mysql":
				statement += " () VALUES ()"
			default:
				statement += " DEFAULT VALUES"
			}
			out = append(out, Statement{SQL: statement, Args: args})
		case ChangeDelete:
			w, err := where()
			if err != nil {
				return nil, err
			}
			out = append(out, Statement{SQL: "DELETE FROM " + target + " WHERE " + w, Args: args, Single: true})
		default:
			return nil, errors.New("unknown change")
		}
	}
	return out, nil
}

func valueSQL(v CellValue, param func(any) string) string {
	switch {
	case v.Default:
		return "DEFAULT"
	case v.Null:
		return "NULL"
	}
	return param(v.Text)
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// comparable reports whether a loaded value of this column type can be
// compared with = to detect a concurrent change. JSON, XML, floating point,
// and spatial types either lack equality or do not round-trip as text.
func comparable(driver, kind string) bool {
	kind = strings.ToUpper(strings.TrimSpace(kind))
	if driver == "sqlserver" && (kind == "TEXT" || kind == "NTEXT") {
		return false // legacy LOB types have no = operator
	}
	for _, no := range []string{"POINT", "INTERVAL", "JSON", "XML", "GEOMETRY", "GEOGRAPHY", "FLOAT", "REAL", "DOUBLE", "ARRAY", "[]"} {
		if strings.Contains(kind, no) {
			return false
		}
	}
	for _, ok := range []string{"CHAR", "TEXT", "INT", "UUID", "UNIQUEIDENTIFIER", "BOOL", "BIT"} {
		if strings.Contains(kind, ok) {
			return true
		}
	}
	return false
}

// Preview renders a statement with its arguments inlined, for review. It
// is for reading only; execution always binds the arguments.
func Preview(driver string, s Statement) string {
	literal := func(v any) string {
		switch x := v.(type) {
		case nil:
			return "NULL"
		case string:
			return "'" + strings.ReplaceAll(x, "'", "''") + "'"
		case bool:
			if x {
				return "TRUE"
			}
			return "FALSE"
		case time.Time:
			return "'" + x.Format(time.RFC3339Nano) + "'"
		default:
			return fmt.Sprint(x)
		}
	}
	code := sqlCodeOnly(s.SQL, driver)
	var b strings.Builder
	next := 0
	for i := 0; i < len(s.SQL); i++ {
		c := code[i]
		switch {
		case driver == "postgres" && c == '$' && i+1 < len(code) && code[i+1] >= '0' && code[i+1] <= '9':
			j := i + 1
			for j < len(code) && code[j] >= '0' && code[j] <= '9' {
				j++
			}
			n, _ := strconv.Atoi(code[i+1 : j])
			if n >= 1 && n <= len(s.Args) {
				b.WriteString(literal(s.Args[n-1]))
				i = j - 1
				continue
			}
		case driver == "sqlserver" && strings.HasPrefix(code[i:], "@p") && i+2 < len(code) && code[i+2] >= '0' && code[i+2] <= '9':
			j := i + 2
			for j < len(code) && code[j] >= '0' && code[j] <= '9' {
				j++
			}
			n, _ := strconv.Atoi(code[i+2 : j])
			if n >= 1 && n <= len(s.Args) {
				b.WriteString(literal(s.Args[n-1]))
				i = j - 1
				continue
			}
		case driver != "postgres" && driver != "sqlserver" && c == '?' && next < len(s.Args):
			b.WriteString(literal(s.Args[next]))
			next++
			continue
		}
		b.WriteByte(s.SQL[i])
	}
	return b.String() + ";"
}

// ApplyChanges writes staged grid changes in one transaction. Every UPDATE
// and DELETE must affect exactly one row; otherwise the whole set is rolled
// back and the error names the change, so nothing is half saved.
func (m *Manager) ApplyChanges(ctx context.Context, name, schema, tableName string, changes []RowChange) (int64, error) {
	p, err := m.profile(name, false)
	if err != nil {
		return 0, err
	}
	if p.ReadOnly {
		return 0, errors.New("this connection is read only; turn off Read-only connection in its settings to make changes")
	}
	ctx, cancel := m.withTimeout(ctx)
	defer cancel()
	tables, err := m.objects(ctx, name, false, func(tables []Table) bool {
		_, ok := findTable(tables, schema, tableName)
		return ok
	})
	if err != nil {
		return 0, err
	}
	table, ok := findTable(tables, schema, tableName)
	if !ok {
		return 0, errors.New("table not found")
	}
	statements, err := ChangeStatements(p.Driver, table, changes)
	if err != nil {
		return 0, err
	}
	if len(statements) == 0 {
		return 0, nil
	}
	conn, finish, err := m.writeConnection(ctx, p)
	if err != nil {
		return 0, err
	}
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return 0, finish(err)
	}
	var total int64
	for i, s := range statements {
		res, err := tx.ExecContext(ctx, s.SQL, s.Args...)
		if err != nil {
			_ = tx.Rollback()
			return 0, finish(fmt.Errorf("change %d of %d failed, nothing was saved: %w", i+1, len(statements), err))
		}
		n, err := res.RowsAffected()
		if err == nil && s.Single && n != 1 {
			_ = tx.Rollback()
			if n == 0 {
				return 0, finish(fmt.Errorf("change %d of %d found no matching row; it was changed or deleted elsewhere. Nothing was saved; reload the rows and try again", i+1, len(statements)))
			}
			return 0, finish(fmt.Errorf("change %d of %d matched %d rows; nothing was saved", i+1, len(statements), n))
		}
		total += n
	}
	if err := tx.Commit(); err != nil {
		return 0, finish(err)
	}
	return total, finish(nil)
}

// IsReadQuery reports whether a statement passes the read-only checks, so
// running it again cannot change data.
func IsReadQuery(statement, driver string) bool {
	if validSQL(statement, driver) != nil {
		return false
	}
	if driver == "mysql" || driver == "sqlserver" {
		return validRemoteSQL(statement, driver) == nil
	}
	return true
}

// Literal writes a value as a SQL literal for the driver, for text the
// user copies. Execution never uses it; it always binds parameters.
func Literal(driver string, v any) string {
	switch x := v.(type) {
	case nil:
		return "NULL"
	case bool:
		if driver == "sqlserver" {
			return map[bool]string{true: "1", false: "0"}[x]
		}
		return map[bool]string{true: "TRUE", false: "FALSE"}[x]
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return fmt.Sprint(x)
	case float64:
		return strconv.FormatFloat(x, 'g', -1, 64)
	case float32:
		return strconv.FormatFloat(float64(x), 'g', -1, 32)
	case time.Time:
		return "'" + x.Format(time.RFC3339Nano) + "'"
	}
	s := fmt.Sprint(v)
	s = strings.ReplaceAll(s, "'", "''")
	if driver == "mysql" {
		s = strings.ReplaceAll(s, `\`, `\\`)
	}
	if driver == "sqlserver" {
		return "N'" + s + "'"
	}
	return "'" + s + "'"
}

// CopyStatements writes rows of a table page as INSERT statements, or as
// UPDATE statements keyed by the primary key. Shortened or binary values
// would copy the wrong data, so rows holding one are refused.
func CopyStatements(driver string, table Table, r Result, rows []int, update bool) (string, error) {
	target := quoteFor(driver, table.Schema) + "." + quoteFor(driver, table.Name)
	keys := map[string]bool{}
	for _, c := range table.Columns {
		if c.PrimaryKey {
			keys[c.Name] = true
		}
	}
	if update && len(keys) == 0 {
		return "", errors.New("table has no primary key to identify rows")
	}
	names := make([]string, len(r.Columns))
	for i, c := range r.Columns {
		names[i] = quoteFor(driver, c)
	}
	var out []string
	for _, row := range rows {
		if row < 0 || row >= len(r.Rows) {
			continue
		}
		values := make([]string, len(r.Columns))
		for i := range r.Columns {
			if r.IsClipped(row, i) {
				return "", fmt.Errorf("row %d holds a shortened or binary value (%s) that can't be copied as SQL", row+1, r.Columns[i])
			}
			var v any
			if i < len(r.Rows[row]) {
				v = r.Rows[row][i]
			}
			values[i] = Literal(driver, v)
		}
		if !update {
			out = append(out, "INSERT INTO "+target+" ("+strings.Join(names, ", ")+") VALUES ("+strings.Join(values, ", ")+");")
			continue
		}
		var sets, where []string
		for i, c := range r.Columns {
			if keys[c] {
				where = append(where, names[i]+" = "+values[i])
			} else {
				sets = append(sets, names[i]+" = "+values[i])
			}
		}
		if len(where) != len(keys) {
			return "", errors.New("the primary key is not in the result")
		}
		if len(sets) == 0 {
			continue
		}
		out = append(out, "UPDATE "+target+" SET "+strings.Join(sets, ", ")+" WHERE "+strings.Join(where, " AND ")+";")
	}
	return strings.Join(out, "\n"), nil
}
