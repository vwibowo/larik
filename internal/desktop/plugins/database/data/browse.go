package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Filter operators for table browsing.
const (
	OpEquals     = "="
	OpNotEquals  = "!="
	OpLess       = "<"
	OpLessEq     = "<="
	OpGreater    = ">"
	OpGreaterEq  = ">="
	OpContains   = "contains"
	OpStartsWith = "starts"
	OpIn         = "in"
	OpNull       = "null"
	OpNotNull    = "notnull"
)

// FilterOps lists the operators in the order the pane offers them, with
// their labels.
var FilterOps = []struct{ Op, Label string }{
	{OpEquals, "="}, {OpNotEquals, "≠"}, {OpLess, "<"}, {OpLessEq, "≤"}, {OpGreater, ">"}, {OpGreaterEq, "≥"},
	{OpContains, "contains"}, {OpStartsWith, "starts with"}, {OpIn, "in list"}, {OpNull, "is null"}, {OpNotNull, "is not null"},
}

// Filter is one condition on a column. Value is bound as a parameter; for
// OpIn it is a comma-separated list.
type Filter struct {
	Column string `json:"column"`
	Op     string `json:"op"`
	Value  string `json:"value,omitempty"`
}

// NeedsValue reports whether an operator takes a value.
func NeedsValue(op string) bool { return op != OpNull && op != OpNotNull }

const maxInValues = 100

// filters returns every condition in opts, the legacy single filter first.
func (opts RowOptions) filters() []Filter {
	var out []Filter
	if opts.FilterColumn != "" {
		op := OpEquals
		if opts.FilterNull {
			op = OpNull
		}
		out = append(out, Filter{Column: opts.FilterColumn, Op: op, Value: opts.FilterValue})
	}
	return append(out, opts.Filters...)
}

// whereClause builds " WHERE …" for opts. Column names must be known;
// values are bound parameters numbered from 1.
func whereClause(driver string, opts RowOptions, known func(string) bool) (string, []any, error) {
	if opts.FilterNull && opts.FilterColumn == "" {
		return "", nil, errors.New("filter column not found")
	}
	var parts []string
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
	asText := func(column string) string {
		switch driver {
		case "postgres":
			return "CAST(" + column + " AS text)"
		case "sqlserver":
			return "CAST(" + column + " AS nvarchar(max))"
		}
		return column
	}
	like := " LIKE "
	if driver == "postgres" {
		like = " ILIKE "
	}
	escape := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	for _, f := range opts.filters() {
		if !known(f.Column) {
			return "", nil, errors.New("filter column not found")
		}
		column := quoteFor(driver, f.Column)
		switch f.Op {
		case OpEquals, OpNotEquals, OpLess, OpLessEq, OpGreater, OpGreaterEq:
			op := f.Op
			if op == OpNotEquals {
				op = "<>"
			}
			parts = append(parts, column+" "+op+" "+param(f.Value))
		case OpContains:
			parts = append(parts, asText(column)+like+param("%"+escape.Replace(f.Value)+"%")+` ESCAPE '\'`)
		case OpStartsWith:
			parts = append(parts, asText(column)+like+param(escape.Replace(f.Value)+"%")+` ESCAPE '\'`)
		case OpIn:
			var values []string
			for _, v := range strings.Split(f.Value, ",") {
				if v = strings.TrimSpace(v); v != "" {
					values = append(values, param(v))
				}
			}
			if len(values) == 0 {
				return "", nil, errors.New("enter values separated by commas")
			}
			if len(values) > maxInValues {
				return "", nil, fmt.Errorf("a list filter takes at most %d values", maxInValues)
			}
			parts = append(parts, column+" IN ("+strings.Join(values, ", ")+")")
		case OpNull:
			parts = append(parts, column+" IS NULL")
		case OpNotNull:
			parts = append(parts, column+" IS NOT NULL")
		default:
			return "", nil, errors.New("unknown filter operator")
		}
	}
	if len(parts) == 0 {
		return "", nil, nil
	}
	return " WHERE " + strings.Join(parts, " AND "), args, nil
}

// browseTable finds a browsable object and checks the columns opts names.
func (m *Manager) browseTable(ctx context.Context, name, schema, table string, agent bool, opts RowOptions) (Table, error) {
	hasColumn := func(t Table, name string) bool {
		for _, column := range t.Columns {
			if column.Name == name {
				return true
			}
		}
		return false
	}
	knows := func(t Table) bool {
		if opts.SortColumn != "" && !hasColumn(t, opts.SortColumn) {
			return false
		}
		for _, f := range opts.filters() {
			if !hasColumn(t, f.Column) {
				return false
			}
		}
		return true
	}
	tables, err := m.objects(ctx, name, agent, func(tables []Table) bool {
		t, ok := findTable(tables, schema, table)
		return ok && knows(t)
	})
	if err != nil {
		return Table{}, err
	}
	found, ok := findTable(tables, schema, table)
	if !ok {
		return Table{}, errors.New("table not found")
	}
	if IsFunction(found.Type) {
		return Table{}, errors.New("functions cannot be browsed as table rows")
	}
	if opts.SortColumn != "" && !hasColumn(found, opts.SortColumn) {
		return Table{}, errors.New("sort column not found")
	}
	return found, nil
}

func (m *Manager) RowsWithOptions(ctx context.Context, name, schema, table string, offset, limit int, agent bool, opts RowOptions) (Result, error) {
	ctx, cancel := m.withTimeout(ctx)
	defer cancel()
	p, err := m.profile(name, agent)
	if err != nil {
		return Result{}, err
	}
	if offset < 0 || offset > MaxOffset {
		return Result{}, errors.New("invalid row offset")
	}
	object, err := m.browseTable(ctx, name, schema, table, agent, opts)
	if err != nil {
		return Result{}, err
	}
	where, args, err := whereClause(p.Driver, opts, object.HasColumn)
	if err != nil {
		return Result{}, err
	}
	if limit <= 0 {
		limit = DefaultRows
	}
	if limit > MaxRows {
		limit = MaxRows
	}
	_, conn, tx, finish, err := m.connection(ctx, p)
	if err != nil {
		return Result{}, err
	}
	base := `SELECT * FROM ` + quoteFor(p.Driver, schema) + `.` + quoteFor(p.Driver, table) + where
	var order []string
	if opts.SortColumn != "" {
		column := quoteFor(p.Driver, opts.SortColumn)
		if opts.Descending {
			column += " DESC"
		}
		order = append(order, column)
	}
	for _, column := range object.Columns {
		if column.PrimaryKey && column.Name != opts.SortColumn {
			order = append(order, quoteFor(p.Driver, column.Name))
		}
	}
	if len(order) > 0 {
		base += ` ORDER BY ` + strings.Join(order, ", ")
	}
	statement := base + ` LIMIT ` + fmt.Sprint(limit+1) + ` OFFSET ` + fmt.Sprint(offset)
	switch p.Driver {
	case "mysql":
		statement = base + ` LIMIT ? OFFSET ?`
		args = append(args, limit+1, offset)
	case "sqlserver":
		if len(order) == 0 {
			base += ` ORDER BY (SELECT NULL)`
		}
		statement = base + fmt.Sprintf(` OFFSET @p%d ROWS FETCH NEXT @p%d ROWS ONLY`, len(args)+1, len(args)+2)
		args = append(args, offset, limit+1)
	}
	result, err := bounded(ctx, conn, tx, statement, limit, args...)
	if result.Truncated {
		result.NextOffset = offset + len(result.Rows)
	}
	return result, finish(err)
}

// MaxOffset is the furthest row a table page may start at.
const MaxOffset = 1000000

// HasColumn reports whether the object has a column of that name.
func (t Table) HasColumn(name string) bool {
	for _, column := range t.Columns {
		if column.Name == name {
			return true
		}
	}
	return false
}

// estimateFloor is the row estimate above which an unfiltered table is not
// counted exactly, since COUNT(*) reads the whole table.
const estimateFloor = 100000

// RowCount counts a table's rows under opts. An unfiltered table the
// catalog estimates at more than estimateFloor rows returns the estimate,
// with exact false.
func (m *Manager) RowCount(ctx context.Context, name, schema, table string, agent bool, opts RowOptions) (int64, bool, error) {
	ctx, cancel := m.withTimeout(ctx)
	defer cancel()
	p, err := m.profile(name, agent)
	if err != nil {
		return 0, false, err
	}
	object, err := m.browseTable(ctx, name, schema, table, agent, opts)
	if err != nil {
		return 0, false, err
	}
	where, args, err := whereClause(p.Driver, opts, object.HasColumn)
	if err != nil {
		return 0, false, err
	}
	_, conn, tx, finish, err := m.connection(ctx, p)
	if err != nil {
		return 0, false, err
	}
	if where == "" {
		if n, ok := estimateRows(ctx, conn, tx, p.Driver, object); ok && n > estimateFloor {
			return n, false, finish(nil)
		}
	}
	var n int64
	err = rowFrom(ctx, conn, tx, `SELECT COUNT(*) FROM `+quoteFor(p.Driver, schema)+`.`+quoteFor(p.Driver, table)+where, args...).Scan(&n)
	return n, err == nil, finish(err)
}

func rowFrom(ctx context.Context, conn *sql.Conn, tx *sql.Tx, statement string, args ...any) *sql.Row {
	if tx != nil {
		return tx.QueryRowContext(ctx, statement, args...)
	}
	return conn.QueryRowContext(ctx, statement, args...)
}

// estimateRows reads the catalog's row estimate for a table.
func estimateRows(ctx context.Context, conn *sql.Conn, tx *sql.Tx, driver string, t Table) (int64, bool) {
	var statement string
	var args []any
	switch driver {
	case "postgres":
		statement = `SELECT CAST(c.reltuples AS bigint) FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname=$1 AND c.relname=$2`
		args = []any{t.Schema, t.Name}
	case "mysql":
		statement = `SELECT COALESCE(table_rows,0) FROM information_schema.tables WHERE table_schema=? AND table_name=?`
		args = []any{t.Schema, t.Name}
	case "sqlserver":
		statement = `SELECT COALESCE(SUM(p.rows),0) FROM sys.partitions p WHERE p.object_id=OBJECT_ID(QUOTENAME(@p1)+'.'+QUOTENAME(@p2)) AND p.index_id IN (0,1)`
		args = []any{t.Schema, t.Name}
	default:
		return 0, false // SQLite has no estimate; the file is local
	}
	var n sql.NullInt64
	if err := rowFrom(ctx, conn, tx, statement, args...).Scan(&n); err != nil || !n.Valid || n.Int64 < 0 {
		return 0, false
	}
	return n.Int64, true
}
