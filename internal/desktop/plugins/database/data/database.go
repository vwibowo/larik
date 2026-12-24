// Package database provides bounded inspection and editing of personal
// database profiles. Agent callers are always limited to read-only access;
// the human may write unless a profile is marked read only.
package database

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	mysql "github.com/go-sql-driver/mysql"
	_ "github.com/jackc/pgx/v5/stdlib"
	_ "github.com/microsoft/go-mssqldb"
	"modernc.org/sqlite"
)

const (
	DefaultRows    = 100
	MaxRows        = 500
	MaxBytes       = 1 << 20
	MaxObjects     = 500
	DefaultTimeout = 10 * time.Second
)

var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z_0-9]*$`)

type Profile struct {
	Name        string `json:"name"`
	Driver      string `json:"driver"`
	AgentAccess bool   `json:"agent_access"`
	// ReadOnly is reported to agents for context; agent access is read only
	// regardless of this setting.
	ReadOnly bool `json:"read_only,omitempty"`
}

// ConnectionConfig contains no database credentials. Secrets are supplied
// by the Desktop process environment when a connection opens.
type ConnectionConfig struct {
	Driver                 string `json:"driver"`
	Path                   string `json:"path,omitempty"`
	URLEnv                 string `json:"url_env,omitempty"`
	DSNEnv                 string `json:"dsn_env,omitempty"`
	Host                   string `json:"host,omitempty"`
	Port                   int    `json:"port,omitempty"`
	Database               string `json:"database,omitempty"`
	User                   string `json:"user,omitempty"`
	PasswordEnv            string `json:"password_env,omitempty"`
	Password               string `json:"-"`
	PasswordError          string `json:"-"`
	HasPassword            bool   `json:"has_password,omitempty"`
	SSLMode                string `json:"ssl_mode,omitempty"`
	TrustServerCertificate bool   `json:"trust_server_certificate,omitempty"`
	AgentAccess            bool   `json:"agent_access,omitempty"`
	// ReadOnly keeps the human's SQL editor and data grid read only too.
	ReadOnly bool `json:"read_only,omitempty"`
}
type Column struct {
	Name       string `json:"name"`
	Type       string `json:"type"`
	Nullable   bool   `json:"nullable"`
	PrimaryKey bool   `json:"primary_key"`
}
type Table struct {
	Schema  string   `json:"schema"`
	Name    string   `json:"name"`
	Type    string   `json:"type"`
	Columns []Column `json:"columns,omitempty"`
}
type Result struct {
	Columns         []string `json:"columns"`
	Rows            [][]any  `json:"rows"`
	Truncated       bool     `json:"truncated"`
	NextOffset      int      `json:"next_offset,omitempty"`
	ValuesTruncated bool     `json:"-"`
	// Clipped marks cells whose displayed value is not the stored value:
	// shortened text, blob placeholders, and hex-encoded binary. Such
	// cells cannot be edited or used to identify a row.
	Clipped map[Cell]bool `json:"-"`
	// Inexact marks cells whose text may not compare equal to the stored
	// value (times and floating-point numbers). They can be replaced but
	// are not used for change detection.
	Inexact map[Cell]bool `json:"-"`
}

// Cell addresses a value in a Result by row and column index.
type Cell struct{ Row, Col int }

func (r *Result) mark(m *map[Cell]bool, row, col int) {
	if *m == nil {
		*m = map[Cell]bool{}
	}
	(*m)[Cell{row, col}] = true
}

// IsClipped reports whether a cell's displayed value differs from the stored one.
func (r Result) IsClipped(row, col int) bool { return r.Clipped[Cell{row, col}] }

// IsInexact reports whether a cell's text is unsafe for equality checks.
func (r Result) IsInexact(row, col int) bool { return r.Inexact[Cell{row, col}] }

// RowOptions controls table browsing. Column names are validated against the
// schema before they are quoted into SQL; filter values are bound parameters.
type RowOptions struct {
	SortColumn   string
	Descending   bool
	FilterColumn string
	FilterValue  string
	FilterNull   bool
}

type Manager struct {
	mu            sync.RWMutex
	profiles      map[string]ConnectionConfig
	cache         map[string]schemaCache
	generation    uint64
	timeout       time.Duration
	cwd           string
	openPostgres  func(string) (*sql.DB, error)
	openMySQL     func(string) (*sql.DB, error)
	openSQLServer func(string) (*sql.DB, error)
}

// schemaCache holds the last schema read for a profile so that paging,
// sorting, and filtering do not reread every table's columns.
type schemaCache struct {
	tables  []Table
	limited bool
}

func New(profiles map[string]ConnectionConfig, cwd string) (*Manager, error) {
	m := &Manager{profiles: make(map[string]ConnectionConfig, len(profiles)), cache: map[string]schemaCache{}, cwd: cwd,
		openPostgres:  func(dsn string) (*sql.DB, error) { return sql.Open("pgx", dsn) },
		openMySQL:     func(dsn string) (*sql.DB, error) { return sql.Open("mysql", dsn) },
		openSQLServer: func(dsn string) (*sql.DB, error) { return sql.Open("sqlserver", dsn) },
	}
	for name, p := range profiles {
		if strings.TrimSpace(name) != name || name == "" || len(name) > 80 {
			return nil, fmt.Errorf("invalid database profile name")
		}
		switch p.Driver {
		case "sqlite":
			if p.Path == "" || p.URLEnv != "" || p.DSNEnv != "" || p.Host != "" || p.PasswordEnv != "" || p.Password != "" || p.HasPassword || p.SSLMode != "" || p.TrustServerCertificate {
				return nil, fmt.Errorf("database profile %q needs only path", name)
			}
		case "postgres":
			if p.Path != "" || p.DSNEnv != "" || !validPostgresSSLMode(p.SSLMode) || p.URLEnv == "" && (!validRemoteFields(p) || p.PasswordEnv != "" && !envName.MatchString(p.PasswordEnv)) || p.URLEnv != "" && (!envName.MatchString(p.URLEnv) || p.Host != "" || p.PasswordEnv != "" || p.Password != "" || p.HasPassword || p.SSLMode != "") {
				return nil, fmt.Errorf("database profile %q needs valid PostgreSQL host, port, database, and username fields", name)
			}
		case "mysql":
			if p.Path != "" || p.URLEnv != "" || !validMySQLSSLMode(p.SSLMode) || p.DSNEnv != "" && (!envName.MatchString(p.DSNEnv) || p.Host != "" || p.PasswordEnv != "" || p.Password != "" || p.HasPassword || p.SSLMode != "") || p.DSNEnv == "" && (!validRemoteFields(p) || p.PasswordEnv != "" && !envName.MatchString(p.PasswordEnv)) {
				return nil, fmt.Errorf("database profile %q needs a MySQL DSN environment variable or valid host, port, database, and username fields", name)
			}
		case "sqlserver":
			if p.Path != "" || p.URLEnv != "" || p.DSNEnv != "" || p.SSLMode != "" || !validRemoteFields(p) || p.PasswordEnv != "" && !envName.MatchString(p.PasswordEnv) {
				return nil, fmt.Errorf("database profile %q needs valid SQL Server host, port, database, and username fields", name)
			}
		default:
			return nil, fmt.Errorf("database profile %q: unsupported driver", name)
		}
		m.profiles[name] = p
	}
	return m, nil
}

func validRemoteFields(p ConnectionConfig) bool {
	return strings.TrimSpace(p.Host) != "" && p.Host == strings.TrimSpace(p.Host) && !strings.ContainsAny(p.Host, "/@?#\\") && (!strings.Contains(p.Host, ":") || net.ParseIP(p.Host) != nil) && p.Port >= 1 && p.Port <= 65535 && strings.TrimSpace(p.Database) != "" && strings.TrimSpace(p.User) != ""
}

func validPostgresSSLMode(mode string) bool {
	switch mode {
	case "", "disable", "allow", "prefer", "require", "verify-ca", "verify-full":
		return true
	default:
		return false
	}
}

func validMySQLSSLMode(mode string) bool {
	switch mode {
	case "", "disabled", "preferred", "required", "skip-verify":
		return true
	default:
		return false
	}
}

func (m *Manager) List(agent bool) []Profile {
	if m == nil {
		return nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []Profile
	for name, p := range m.profiles {
		if !agent || p.AgentAccess {
			out = append(out, Profile{name, p.Driver, p.AgentAccess, p.ReadOnly})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (m *Manager) profile(name string, agent bool) (ConnectionConfig, error) {
	if m == nil {
		return ConnectionConfig{}, errors.New("database service unavailable")
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	p, ok := m.profiles[name]
	if !ok || agent && !p.AgentAccess {
		return p, errors.New("database profile not available")
	}
	return p, nil
}

// Replace publishes validated profile edits without changing the current
// model context's tool definitions.
func (m *Manager) Replace(profiles map[string]ConnectionConfig) error {
	next, err := New(profiles, m.cwd)
	if err != nil {
		return err
	}
	m.mu.Lock()
	m.profiles = next.profiles
	m.cache = map[string]schemaCache{}
	m.generation++
	m.mu.Unlock()
	return nil
}

// SetTimeout changes how long one database operation may run.
func (m *Manager) SetTimeout(d time.Duration) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.timeout = d
	m.mu.Unlock()
}

func (m *Manager) withTimeout(ctx context.Context) (context.Context, context.CancelFunc) {
	m.mu.RLock()
	d := m.timeout
	m.mu.RUnlock()
	if d <= 0 {
		d = DefaultTimeout
	}
	return context.WithTimeout(ctx, d)
}

// SchemaLimited reports whether the last schema read stopped at MaxObjects.
func (m *Manager) SchemaLimited(name string) bool {
	if m == nil {
		return false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.cache[name].limited
}

// Invalidate drops the cached schema for a profile.
func (m *Manager) Invalidate(name string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	delete(m.cache, name)
	m.mu.Unlock()
}

// objects returns the cached schema when it contains what the caller needs,
// and reads it again otherwise.
func (m *Manager) objects(ctx context.Context, name string, agent bool, has func([]Table) bool) ([]Table, error) {
	m.mu.RLock()
	cached, ok := m.cache[name]
	m.mu.RUnlock()
	if ok && has(cached.tables) {
		return cached.tables, nil
	}
	return m.Schema(ctx, name, agent)
}

func findTable(tables []Table, schema, name string) (Table, bool) {
	for _, t := range tables {
		if t.Schema == schema && t.Name == name {
			return t, true
		}
	}
	return Table{}, false
}

// connection owns one physical connection for one read-only operation.
// SQLite's authorizer is installed before any user or metadata SQL is
// compiled; other engines run inside a read-only transaction where supported.
func (m *Manager) connection(ctx context.Context, p ConnectionConfig) (*sql.DB, *sql.Conn, *sql.Tx, func(error) error, error) {
	return m.open(ctx, p, false)
}

// writeConnection owns one physical connection that may change data. It
// returns no transaction; the caller decides whether statements share one.
func (m *Manager) writeConnection(ctx context.Context, p ConnectionConfig) (*sql.Conn, func(error) error, error) {
	if p.ReadOnly {
		return nil, nil, errors.New("this connection is read only; turn off Read-only connection in its settings to make changes")
	}
	_, conn, _, finish, err := m.open(ctx, p, true)
	return conn, finish, err
}

func (m *Manager) open(ctx context.Context, p ConnectionConfig, write bool) (*sql.DB, *sql.Conn, *sql.Tx, func(error) error, error) {
	var db *sql.DB
	var secrets []string
	if p.Driver == "sqlite" {
		path := p.Path
		if !filepath.IsAbs(path) {
			path = filepath.Join(m.cwd, path)
		}
		path = filepath.Clean(path)
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() {
			return nil, nil, nil, nil, errors.New("SQLite file does not exist or is not regular")
		}
		query := "mode=ro"
		if write {
			// mode=rw never creates a missing file.
			query = "mode=rw&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)"
		}
		u := url.URL{Scheme: "file", Path: filepath.ToSlash(path), RawQuery: query}
		connector, err := sqlite.NewConnector(u.String())
		if err != nil {
			return nil, nil, nil, nil, errors.New("could not open SQLite profile")
		}
		db = sql.OpenDB(connector)
	} else {
		var err error
		switch p.Driver {
		case "postgres":
			var dsn string
			if p.URLEnv != "" { // saved URL profiles remain supported
				dsn = os.Getenv(p.URLEnv)
				if dsn == "" {
					return nil, nil, nil, nil, fmt.Errorf("environment variable %s is not set", p.URLEnv)
				}
				secrets = append(secrets, dsn)
			} else {
				password, passwordErr := connectionPassword(p)
				if passwordErr != nil {
					return nil, nil, nil, nil, passwordErr
				}
				if password == "" {
					return nil, nil, nil, nil, errors.New("PostgreSQL password is missing")
				}
				secrets = append(secrets, password, url.QueryEscape(password), url.PathEscape(password))
				u := url.URL{Scheme: "postgres", Host: net.JoinHostPort(p.Host, strconv.Itoa(p.Port)), User: url.UserPassword(p.User, password), Path: "/" + p.Database}
				q := u.Query()
				q.Set("sslmode", p.SSLMode)
				if p.SSLMode == "" {
					q.Set("sslmode", "prefer")
				}
				u.RawQuery = q.Encode()
				dsn = u.String()
				secrets = append(secrets, dsn)
			}
			db, err = m.openPostgres(dsn)
		case "mysql":
			var dsn string
			if p.DSNEnv != "" {
				dsn = os.Getenv(p.DSNEnv)
				if dsn == "" {
					return nil, nil, nil, nil, fmt.Errorf("environment variable %s is not set", p.DSNEnv)
				}
				secrets = append(secrets, dsn)
				if cfg, e := mysql.ParseDSN(dsn); e == nil {
					if cfg.Passwd != "" {
						secrets = append(secrets, cfg.Passwd)
					}
					if write {
						// Report matched rather than changed rows so an update
						// that keeps a value still counts as one row.
						cfg.ClientFoundRows = true
						dsn = cfg.FormatDSN()
						secrets = append(secrets, dsn)
					}
				}
			} else {
				password, passwordErr := connectionPassword(p)
				if passwordErr != nil {
					return nil, nil, nil, nil, passwordErr
				}
				if password == "" {
					return nil, nil, nil, nil, errors.New("MySQL password is missing")
				}
				secrets = append(secrets, password, url.QueryEscape(password), url.PathEscape(password))
				cfg := mysql.NewConfig()
				cfg.User, cfg.Passwd, cfg.Net = p.User, password, "tcp"
				cfg.Addr = net.JoinHostPort(p.Host, strconv.Itoa(p.Port))
				cfg.DBName, cfg.TLSConfig = p.Database, mysqlTLSMode(p.SSLMode)
				cfg.ClientFoundRows = write
				dsn = cfg.FormatDSN()
				secrets = append(secrets, dsn)
			}
			db, err = m.openMySQL(dsn)
		case "sqlserver":
			password, passwordErr := connectionPassword(p)
			if passwordErr != nil {
				return nil, nil, nil, nil, passwordErr
			}
			if password == "" {
				return nil, nil, nil, nil, errors.New("SQL Server password is missing")
			}
			secrets = append(secrets, password, url.QueryEscape(password), url.PathEscape(password))
			u := url.URL{Scheme: "sqlserver", Host: net.JoinHostPort(p.Host, strconv.Itoa(p.Port)), User: url.UserPassword(p.User, password)}
			q := url.Values{"database": {p.Database}, "encrypt": {"true"}, "TrustServerCertificate": {strconv.FormatBool(p.TrustServerCertificate)}}
			u.RawQuery = q.Encode()
			secrets = append(secrets, u.String())
			db, err = m.openSQLServer(u.String())
		}
		if err != nil {
			return nil, nil, nil, nil, safeErrors(err, secrets)
		}
	}
	db.SetMaxOpenConns(1)
	conn, err := db.Conn(ctx)
	if err != nil {
		db.Close()
		return nil, nil, nil, nil, safeErrors(err, secrets)
	}
	finish := func(runErr error) error { conn.Close(); db.Close(); return safeErrors(runErr, secrets) }
	if p.Driver == "sqlite" && write {
		err = conn.Raw(func(raw any) error {
			a, ok := raw.(sqlite.AuthorizerRegisterer)
			if !ok {
				return errors.New("SQLite authorizer unavailable")
			}
			return a.RegisterAuthorizer(func(action sqlite.AuthorizerActionCode, _, arg2, _, _ string) sqlite.AuthorizerReturnCode {
				switch action {
				case sqlite.AuthAttach, sqlite.AuthDetach:
					// Keep writes inside the chosen file.
					return sqlite.AuthorizerDeny
				case sqlite.AuthFunction:
					if strings.EqualFold(arg2, "load_extension") {
						return sqlite.AuthorizerDeny
					}
				}
				return sqlite.AuthorizerOK
			})
		})
		if err != nil {
			finish(err)
			return nil, nil, nil, nil, errors.New("could not restrict SQLite access")
		}
		return db, conn, nil, finish, nil
	}
	if write {
		return db, conn, nil, finish, nil
	}
	if p.Driver == "sqlite" {
		err = conn.Raw(func(raw any) error {
			a, ok := raw.(sqlite.AuthorizerRegisterer)
			if !ok {
				return errors.New("SQLite read-only authorizer unavailable")
			}
			return a.RegisterAuthorizer(func(action sqlite.AuthorizerActionCode, arg1, arg2, _, _ string) sqlite.AuthorizerReturnCode {
				switch action {
				case sqlite.AuthSelect, sqlite.AuthRead, sqlite.AuthRecursive:
					return sqlite.AuthorizerOK
				case sqlite.AuthFunction:
					if strings.EqualFold(arg2, "load_extension") {
						return sqlite.AuthorizerDeny
					}
					return sqlite.AuthorizerOK
				case sqlite.AuthPragma:
					if readPragma(arg1, arg2) {
						return sqlite.AuthorizerOK
					}
					return sqlite.AuthorizerDeny
				default:
					return sqlite.AuthorizerDeny
				}
			})
		})
		if err != nil {
			finish(err)
			return nil, nil, nil, nil, errors.New("could not enforce SQLite read-only access")
		}
		return db, conn, nil, finish, nil
	}
	options := &sql.TxOptions{ReadOnly: p.Driver != "sqlserver"}
	tx, err := conn.BeginTx(ctx, options)
	if err != nil {
		finish(err)
		return nil, nil, nil, nil, errors.New("could not start database inspection transaction")
	}
	return db, conn, tx, func(runErr error) error { _ = tx.Rollback(); return finish(runErr) }, nil
}

// readPragma reports whether a SQLite PRAGMA only reads. Inspection pragmas
// take an object name; value pragmas are allowed only without an argument,
// since an argument would set the value.
func readPragma(name, arg string) bool {
	switch strings.ToLower(name) {
	case "table_info", "table_xinfo", "index_list", "index_info", "index_xinfo",
		"foreign_key_list", "foreign_key_check", "integrity_check", "quick_check":
		return true
	case "user_version", "schema_version", "application_id", "page_count", "page_size",
		"freelist_count", "encoding", "journal_mode", "auto_vacuum", "compile_options",
		"database_list", "collation_list", "function_list", "pragma_list", "module_list":
		return arg == ""
	}
	return false
}

func connectionPassword(p ConnectionConfig) (string, error) {
	if p.PasswordError != "" {
		return "", errors.New(p.PasswordError)
	}
	if p.Password != "" {
		return p.Password, nil
	}
	if p.PasswordEnv != "" {
		return os.Getenv(p.PasswordEnv), nil
	}
	return "", nil
}

func mysqlTLSMode(mode string) string {
	switch mode {
	case "disabled":
		return "false"
	case "required":
		return "true"
	case "skip-verify":
		return "skip-verify"
	default:
		// Older profiles saved no mode; prefer TLS rather than plain text.
		return "preferred"
	}
}

func safeError(err error, secret string) error {
	if err == nil {
		return nil
	}
	s := err.Error()
	if secret != "" {
		s = strings.ReplaceAll(s, secret, "[redacted]")
		if u, e := url.Parse(secret); e == nil && u.User != nil {
			if password, ok := u.User.Password(); ok && password != "" {
				s = strings.ReplaceAll(s, password, "[redacted]")
				s = strings.ReplaceAll(s, url.QueryEscape(password), "[redacted]")
				s = strings.ReplaceAll(s, url.PathEscape(password), "[redacted]")
			}
		}
	}
	return errors.New(s)
}

func safeErrors(err error, secrets []string) error {
	for _, secret := range secrets {
		err = safeError(err, secret)
	}
	return err
}

func queryContext(ctx context.Context, conn *sql.Conn, tx *sql.Tx, statement string, args ...any) (*sql.Rows, error) {
	if tx != nil {
		return tx.QueryContext(ctx, statement, args...)
	}
	return conn.QueryContext(ctx, statement, args...)
}

func bounded(ctx context.Context, conn *sql.Conn, tx *sql.Tx, statement string, limit int, args ...any) (Result, error) {
	if limit <= 0 {
		limit = DefaultRows
	}
	if limit > MaxRows {
		limit = MaxRows
	}
	rows, err := queryContext(ctx, conn, tx, statement, args...)
	if err != nil {
		return Result{}, err
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return Result{}, err
	}
	result := Result{Columns: cols, Rows: make([][]any, 0, min(limit, 32))}
	columnTypes, _ := rows.ColumnTypes()
	header, _ := json.Marshal(cols)
	size := len(header) + 128
	for rows.Next() {
		if len(result.Rows) == limit {
			result.Truncated = true
			break
		}
		values := make([]any, len(cols))
		dest := make([]any, len(cols))
		for i := range dest {
			dest[i] = &values[i]
		}
		if err := rows.Scan(dest...); err != nil {
			return Result{}, err
		}
		row := len(result.Rows)
		for i, v := range values {
			kind := ""
			if i < len(columnTypes) {
				kind = columnTypes[i].DatabaseTypeName()
			}
			switch x := v.(type) {
			case []byte:
				switch {
				case strings.EqualFold(kind, "UNIQUEIDENTIFIER") && len(x) == 16:
					values[i] = sqlServerGUID(x)
				case isTextColumn(kind):
					text, cut := shorten(string(x))
					values[i] = text
					if cut {
						result.ValuesTruncated = true
						result.mark(&result.Clipped, row, i)
					}
				case len(x) > 256:
					values[i] = "<blob " + fmt.Sprint(len(x)) + " bytes>"
					result.ValuesTruncated = true
					result.mark(&result.Clipped, row, i)
				default:
					values[i] = "0x" + hex.EncodeToString(x)
					result.mark(&result.Clipped, row, i)
				}
			case string:
				if text, cut := shorten(x); cut {
					values[i] = text
					result.ValuesTruncated = true
					result.mark(&result.Clipped, row, i)
				}
			case time.Time:
				values[i] = x.Format(time.RFC3339Nano)
				result.mark(&result.Inexact, row, i)
			case float32, float64:
				result.mark(&result.Inexact, row, i)
			}
		}
		encoded, marshalErr := json.Marshal(values)
		if marshalErr != nil {
			return Result{}, marshalErr
		}
		if size+len(encoded)+1 > MaxBytes {
			result.Truncated = true
			break
		}
		size += len(encoded) + 1
		result.Rows = append(result.Rows, values)
	}
	if err := rows.Err(); err != nil {
		return Result{}, err
	}
	return result, nil
}

const maxTextValue = 4096

// shorten cuts long text at a character boundary near maxTextValue bytes.
func shorten(s string) (string, bool) {
	if len(s) <= maxTextValue {
		return s, false
	}
	cut := maxTextValue
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…", true
}

// sqlServerGUID formats a UNIQUEIDENTIFIER, whose first three groups are
// stored little-endian.
func sqlServerGUID(b []byte) string {
	return strings.ToUpper(fmt.Sprintf("%02x%02x%02x%02x-%02x%02x-%02x%02x-%x-%x",
		b[3], b[2], b[1], b[0], b[5], b[4], b[7], b[6], b[8:10], b[10:16]))
}

// isTextColumn reports whether a driver's []byte value for this column type
// is text. MySQL and SQL Server return dates, times, and exact numerics as
// bytes, which must not be shown as hex.
func isTextColumn(kind string) bool {
	kind = strings.ToUpper(kind)
	for _, marker := range []string{"CHAR", "TEXT", "JSON", "ENUM", "SET", "XML", "DATE", "TIME", "YEAR", "DECIMAL", "NUMERIC", "MONEY", "INTERVAL", "UUID", "INET", "CIDR", "MACADDR"} {
		if strings.Contains(kind, marker) {
			return true
		}
	}
	return false
}

// readOnlyLeads are the first words a read-only statement may start with.
func readOnlyLead(word, driver string) bool {
	switch word {
	case "SELECT", "WITH", "VALUES":
		return true
	case "PRAGMA":
		return driver == "sqlite" // the authorizer admits only reading pragmas
	}
	return false
}

func validSQL(sqlText, driver string) error {
	code := strings.TrimSpace(sqlCodeOnly(sqlText, driver))
	code = strings.TrimSpace(strings.TrimSuffix(code, ";"))
	if code == "" || strings.Contains(code, ";") {
		return errors.New("enter one read-only SQL statement")
	}
	words := sqlWords(code)
	if len(words) == 0 {
		return errors.New("enter a query")
	}
	if readOnlyLead(words[0], driver) {
		return nil
	}
	return errors.New("only SELECT, WITH, and VALUES queries are supported")
}

// sqlWords returns the upper-cased words of SQL code.
func sqlWords(code string) []string {
	return strings.FieldsFunc(strings.ToUpper(code), func(r rune) bool { return !(r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_') })
}

// validRemoteSQL rejects obvious write and command forms even when they
// begin with SELECT or WITH. Database privileges remain the safety boundary.
// SQL Server has no read-only transaction and runs several statements in
// one batch without semicolons, so its list of refused words is longer.
func validRemoteSQL(statement, driver string) error {
	if driver == "mysql" && strings.Contains(statement, "/*!") {
		return errors.New("MySQL executable comments are not supported")
	}
	words := sqlWords(sqlCodeOnly(statement, driver))
	if len(words) == 0 || words[0] != "SELECT" && words[0] != "WITH" {
		return errors.New("only result-producing SELECT queries are supported for this database")
	}
	seenSelect := false
	for _, word := range words {
		if word == "SELECT" {
			seenSelect = true
		}
		switch word {
		case "INSERT", "UPDATE", "DELETE", "MERGE", "CREATE", "ALTER", "DROP", "TRUNCATE", "EXEC", "EXECUTE", "CALL", "GRANT", "REVOKE", "INTO", "OUTFILE", "DUMPFILE", "LOAD", "OPENROWSET", "OPENQUERY", "OPENDATASOURCE":
			return errors.New("only read-only SELECT queries are supported")
		}
		if driver == "sqlserver" {
			switch word {
			case "SHUTDOWN", "KILL", "DBCC", "BACKUP", "RESTORE", "DENY", "BULK", "WAITFOR", "SET", "DECLARE", "ENABLE", "DISABLE", "BEGIN", "COMMIT", "ROLLBACK", "SAVE", "USE", "RECONFIGURE", "UPDATETEXT", "WRITETEXT", "CHECKPOINT", "REVERT", "SETUSER":
				return errors.New("only read-only SELECT queries are supported")
			}
		}
	}
	if !seenSelect {
		return errors.New("query must produce a SELECT result")
	}
	return nil
}

func (m *Manager) Query(ctx context.Context, name, statement string, limit int, agent bool) (Result, error) {
	p, err := m.profile(name, agent)
	if err != nil {
		return Result{}, err
	}
	if err := validSQL(statement, p.Driver); err != nil {
		return Result{}, err
	}
	if p.Driver == "sqlserver" || p.Driver == "mysql" {
		if err := validRemoteSQL(statement, p.Driver); err != nil {
			return Result{}, err
		}
	}
	ctx, cancel := m.withTimeout(ctx)
	defer cancel()
	_, conn, tx, finish, err := m.connection(ctx, p)
	if err != nil {
		return Result{}, err
	}
	result, err := bounded(ctx, conn, tx, statement, limit)
	return result, finish(err)
}

// Analyze returns the database's plan for one read-only result-producing
// statement. PostgreSQL and MySQL execute the statement to collect runtime
// details; SQLite and SQL Server return a plan without running it.
func (m *Manager) Analyze(ctx context.Context, name, statement string, limit int, agent bool) (Result, error) {
	p, err := m.profile(name, agent)
	if err != nil {
		return Result{}, err
	}
	if err := validSQL(statement, p.Driver); err != nil {
		return Result{}, err
	}
	if p.Driver == "sqlserver" || p.Driver == "mysql" {
		if err := validRemoteSQL(statement, p.Driver); err != nil {
			return Result{}, err
		}
	}
	ctx, cancel := m.withTimeout(ctx)
	defer cancel()
	_, conn, tx, finish, err := m.connection(ctx, p)
	if err != nil {
		return Result{}, err
	}
	query := statement
	switch p.Driver {
	case "sqlite":
		query = "EXPLAIN QUERY PLAN " + statement
	case "postgres":
		query = "EXPLAIN (ANALYZE, FORMAT TEXT) " + statement
	case "mysql":
		query = "EXPLAIN ANALYZE " + statement
	case "sqlserver":
		if _, err := tx.ExecContext(ctx, "SET SHOWPLAN_XML ON"); err != nil {
			return Result{}, finish(err)
		}
	}
	result, runErr := bounded(ctx, conn, tx, query, limit)
	if p.Driver == "sqlserver" {
		if _, err := tx.ExecContext(ctx, "SET SHOWPLAN_XML OFF"); runErr == nil && err != nil {
			runErr = err
		}
	}
	return result, finish(runErr)
}

func quoteIdent(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }

func quoteFor(driver, s string) string {
	switch driver {
	case "sqlserver":
		return "[" + strings.ReplaceAll(s, "]", "]]") + "]"
	case "mysql":
		return "`" + strings.ReplaceAll(s, "`", "``") + "`"
	default:
		return quoteIdent(s)
	}
}

// SelectStatement returns a starter query for a schema-qualified table or view.
func SelectStatement(driver, schema, object string) string {
	return "SELECT * FROM " + quoteFor(driver, schema) + "." + quoteFor(driver, object) + ";"
}

func tableCreationStatement(driver, schema string, object Table) (string, error) {
	if len(object.Columns) == 0 {
		return "", errors.New("table structure is unavailable")
	}
	var definitions []string
	var primaryKey []string
	for _, column := range object.Columns {
		if strings.TrimSpace(column.Type) == "" {
			return "", errors.New("table column type is unavailable")
		}
		definition := quoteFor(driver, column.Name) + " " + column.Type
		if !column.Nullable && !column.PrimaryKey {
			definition += " NOT NULL"
		}
		definitions = append(definitions, "  "+definition)
		if column.PrimaryKey {
			primaryKey = append(primaryKey, quoteFor(driver, column.Name))
		}
	}
	if len(primaryKey) > 0 {
		definitions = append(definitions, "  PRIMARY KEY ("+strings.Join(primaryKey, ", ")+")")
	}
	return "CREATE TABLE " + quoteFor(driver, schema) + "." + quoteFor(driver, object.Name) + " (\n" + strings.Join(definitions, ",\n") + "\n);", nil
}

// CreationStatement returns a database creation script for a table or view.
// Engines with native DDL inspection return their stored definition. Other
// engines compose a table statement from the visible columns and primary key.
func (m *Manager) CreationStatement(ctx context.Context, name, schema, objectName string, agent bool) (string, error) {
	ctx, cancel := m.withTimeout(ctx)
	defer cancel()
	p, err := m.profile(name, agent)
	if err != nil {
		return "", err
	}
	objects, err := m.objects(ctx, name, agent, func(tables []Table) bool {
		t, ok := findTable(tables, schema, objectName)
		return ok && !IsFunction(t.Type)
	})
	if err != nil {
		return "", err
	}
	object, ok := findTable(objects, schema, objectName)
	if !ok || IsFunction(object.Type) {
		return "", errors.New("table or view not found")
	}
	isView := IsView(object.Type)
	materialized := strings.EqualFold(object.Type, "MATERIALIZED VIEW")
	if p.Driver == "postgres" && !isView || p.Driver == "sqlserver" && !isView {
		return tableCreationStatement(p.Driver, schema, object)
	}
	_, conn, tx, finish, err := m.connection(ctx, p)
	if err != nil {
		return "", err
	}
	var statement string
	var args []any
	preferredColumn := ""
	switch p.Driver {
	case "sqlite":
		typ := "table"
		if isView {
			typ = "view"
		}
		statement = `SELECT sql FROM sqlite_master WHERE type=? AND name=?`
		args = []any{typ, object.Name}
	case "mysql":
		preferredColumn = "create"
		if isView {
			statement = `SHOW CREATE VIEW ` + quoteFor(p.Driver, schema) + `.` + quoteFor(p.Driver, object.Name)
		} else {
			statement = `SHOW CREATE TABLE ` + quoteFor(p.Driver, schema) + `.` + quoteFor(p.Driver, object.Name)
		}
	case "postgres":
		statement = `SELECT pg_get_viewdef(c.oid,true) FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname=$1 AND c.relname=$2 AND c.relkind IN ('v','m')`
		args = []any{schema, object.Name}
	case "sqlserver":
		statement = `SELECT OBJECT_DEFINITION(OBJECT_ID(QUOTENAME(@p1) + '.' + QUOTENAME(@p2)))`
		args = []any{schema, object.Name}
	default:
		return "", finish(errors.New("creation script is not available for this database"))
	}
	rows, err := queryContext(ctx, conn, tx, statement, args...)
	if err != nil {
		return "", finish(err)
	}
	definition, err := firstTextColumn(rows, preferredColumn)
	if err != nil {
		return "", finish(err)
	}
	if p.Driver == "postgres" {
		prefix := "CREATE OR REPLACE VIEW "
		if materialized {
			prefix = "CREATE MATERIALIZED VIEW "
		}
		definition = prefix + quoteFor(p.Driver, schema) + "." + quoteFor(p.Driver, object.Name) + " AS\n" + strings.TrimSuffix(strings.TrimSpace(definition), ";") + ";"
	}
	return definition, finish(nil)
}

// IsView reports whether an object type is a view or materialized view.
func IsView(kind string) bool { return strings.Contains(strings.ToUpper(kind), "VIEW") }

// IsEditable reports whether rows of an object type can be changed in place.
func IsEditable(kind string) bool { return !IsFunction(kind) && !IsView(kind) }

func firstTextColumn(rows *sql.Rows, preferred string) (string, error) {
	if !rows.Next() {
		err := rows.Err()
		rows.Close()
		if err != nil {
			return "", err
		}
		return "", errors.New("creation script is not available")
	}
	columns, err := rows.Columns()
	if err != nil {
		rows.Close()
		return "", err
	}
	values := make([]any, len(columns))
	dest := make([]any, len(columns))
	for i := range values {
		dest[i] = &values[i]
	}
	if err := rows.Scan(dest...); err != nil {
		rows.Close()
		return "", err
	}
	rows.Close()
	index := 0
	if preferred != "" {
		index = -1
		for i, column := range columns {
			if strings.Contains(strings.ToLower(column), preferred) {
				index = i
				break
			}
		}
	}
	if index < 0 || index >= len(values) || values[index] == nil {
		return "", errors.New("creation script is not available")
	}
	switch value := values[index].(type) {
	case []byte:
		return string(value), nil
	case string:
		return value, nil
	default:
		return fmt.Sprint(value), nil
	}
}

func (m *Manager) Schema(ctx context.Context, name string, agent bool) ([]Table, error) {
	p, err := m.profile(name, agent)
	if err != nil {
		return nil, err
	}
	m.mu.RLock()
	generation := m.generation
	m.mu.RUnlock()
	ctx, cancel := m.withTimeout(ctx)
	defer cancel()
	_, conn, tx, finish, err := m.connection(ctx, p)
	if err != nil {
		return nil, err
	}
	var statement string
	switch p.Driver {
	case "sqlite":
		statement = `SELECT name,type FROM sqlite_master WHERE type IN ('table','view') AND name NOT LIKE 'sqlite_%' ORDER BY name`
	case "postgres":
		statement = `SELECT table_schema,table_name,table_type FROM information_schema.tables WHERE table_schema NOT IN ('pg_catalog','information_schema') UNION ALL SELECT schemaname,matviewname,'MATERIALIZED VIEW' FROM pg_catalog.pg_matviews WHERE schemaname NOT IN ('pg_catalog','information_schema') ORDER BY 1,2`
	case "mysql":
		statement = `SELECT table_schema,table_name,table_type FROM information_schema.tables WHERE table_schema=DATABASE() AND table_type IN ('BASE TABLE','VIEW') ORDER BY table_schema,table_name`
	case "sqlserver":
		statement = `SELECT table_schema,table_name,table_type FROM information_schema.tables WHERE table_schema NOT IN ('sys','INFORMATION_SCHEMA') AND table_type IN ('BASE TABLE','VIEW') ORDER BY table_schema,table_name`
	}
	rows, err := queryContext(ctx, conn, tx, statement)
	if err != nil {
		return nil, finish(err)
	}
	var out []Table
	limited := false
	for rows.Next() {
		if len(out) >= MaxObjects {
			limited = true
			break
		}
		var t Table
		if p.Driver == "sqlite" {
			t.Schema = "main"
			err = rows.Scan(&t.Name, &t.Type)
		} else {
			err = rows.Scan(&t.Schema, &t.Name, &t.Type)
		}
		if err != nil {
			break
		}
		out = append(out, t)
	}
	if err == nil {
		err = rows.Err()
	}
	rows.Close()
	if err != nil {
		return nil, finish(err)
	}
	// Functions are schema objects too, even though they do not have table
	// columns or browsable rows. Keep them in the same list so the desktop can
	// identify them alongside tables and views.
	var routines string
	switch p.Driver {
	case "postgres":
		routines = `SELECT DISTINCT routine_schema,routine_name,routine_type FROM information_schema.routines WHERE routine_schema NOT IN ('pg_catalog','information_schema') AND routine_type='FUNCTION' ORDER BY routine_schema,routine_name`
	case "mysql":
		routines = `SELECT routine_schema,routine_name,routine_type FROM information_schema.routines WHERE routine_schema=DATABASE() AND routine_type='FUNCTION' ORDER BY routine_schema,routine_name`
	case "sqlserver":
		routines = `SELECT routine_schema,routine_name,routine_type FROM information_schema.routines WHERE routine_schema NOT IN ('sys','INFORMATION_SCHEMA') AND routine_type='FUNCTION' ORDER BY routine_schema,routine_name`
	}
	if routines != "" && !limited {
		functionRows, queryErr := queryContext(ctx, conn, tx, routines)
		if queryErr != nil {
			return nil, finish(queryErr)
		}
		for functionRows.Next() {
			if len(out) >= MaxObjects {
				limited = true
				break
			}
			var function Table
			if err = functionRows.Scan(&function.Schema, &function.Name, &function.Type); err != nil {
				break
			}
			out = append(out, function)
		}
		if err == nil {
			err = functionRows.Err()
		}
		functionRows.Close()
		if err != nil {
			return nil, finish(err)
		}
	}
	if p.Driver == "sqlite" {
		err = sqliteColumns(ctx, conn, out)
	} else {
		err = remoteColumns(ctx, conn, tx, p.Driver, out)
	}
	if err != nil {
		return nil, finish(err)
	}
	m.mu.Lock()
	if m.generation == generation {
		m.cache[name] = schemaCache{tables: out, limited: limited}
	}
	m.mu.Unlock()
	return out, finish(nil)
}

// sqliteColumns reads each table's columns; SQLite has no catalog view that
// covers every table at once, but the file is local, so this stays cheap.
func sqliteColumns(ctx context.Context, conn *sql.Conn, out []Table) error {
	for i := range out {
		if IsFunction(out[i].Type) {
			continue
		}
		cr, err := conn.QueryContext(ctx, `SELECT name,type,"notnull",pk FROM pragma_table_info(?)`, out[i].Name)
		if err != nil {
			return err
		}
		for cr.Next() {
			var c Column
			var notnull, pk int
			if err = cr.Scan(&c.Name, &c.Type, &notnull, &pk); err != nil {
				break
			}
			c.PrimaryKey = pk > 0
			c.Nullable = notnull == 0 && !c.PrimaryKey
			out[i].Columns = append(out[i].Columns, c)
		}
		if err == nil {
			err = cr.Err()
		}
		cr.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

// remoteColumns reads every column of the listed objects with one catalog
// query instead of one query per table.
func remoteColumns(ctx context.Context, conn *sql.Conn, tx *sql.Tx, driver string, out []Table) error {
	var statement string
	switch driver {
	case "postgres":
		statement = `SELECT n.nspname,c.relname,a.attname,pg_catalog.format_type(a.atttypid,a.atttypmod),CASE WHEN a.attnotnull THEN 'NO' ELSE 'YES' END,EXISTS (SELECT 1 FROM pg_catalog.pg_index i WHERE i.indrelid=c.oid AND i.indisprimary AND a.attnum = ANY(i.indkey)) FROM pg_catalog.pg_attribute a JOIN pg_catalog.pg_class c ON c.oid=a.attrelid JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace WHERE c.relkind IN ('r','v','m','p','f') AND n.nspname NOT IN ('pg_catalog','information_schema') AND n.nspname NOT LIKE 'pg_toast%' AND a.attnum>0 AND NOT a.attisdropped ORDER BY n.nspname,c.relname,a.attnum`
	case "mysql":
		statement = `SELECT table_schema,table_name,column_name,column_type,is_nullable,CASE WHEN column_key='PRI' THEN 1 ELSE 0 END FROM information_schema.columns WHERE table_schema=DATABASE() ORDER BY table_schema,table_name,ordinal_position`
	case "sqlserver":
		statement = `SELECT c.table_schema,c.table_name,c.column_name,CASE WHEN c.data_type IN ('char','varchar','nchar','nvarchar','binary','varbinary') THEN c.data_type+'('+CASE WHEN c.character_maximum_length=-1 THEN 'max' ELSE CONVERT(varchar(10),c.character_maximum_length) END+')' WHEN c.data_type IN ('decimal','numeric') THEN c.data_type+'('+CONVERT(varchar(10),c.numeric_precision)+','+CONVERT(varchar(10),c.numeric_scale)+')' WHEN c.data_type IN ('time','datetime2','datetimeoffset') AND c.datetime_precision IS NOT NULL THEN c.data_type+'('+CONVERT(varchar(10),c.datetime_precision)+')' ELSE c.data_type END,c.is_nullable,CAST(CASE WHEN EXISTS (SELECT 1 FROM information_schema.table_constraints tc JOIN information_schema.key_column_usage kcu ON kcu.constraint_catalog=tc.constraint_catalog AND kcu.constraint_schema=tc.constraint_schema AND kcu.constraint_name=tc.constraint_name WHERE tc.constraint_type='PRIMARY KEY' AND kcu.table_schema=c.table_schema AND kcu.table_name=c.table_name AND kcu.column_name=c.column_name) THEN 1 ELSE 0 END AS bit) FROM information_schema.columns c WHERE c.table_schema NOT IN ('sys','INFORMATION_SCHEMA') ORDER BY c.table_schema,c.table_name,c.ordinal_position`
	default:
		return nil
	}
	index := make(map[[2]string]int, len(out))
	for i, t := range out {
		if !IsFunction(t.Type) {
			index[[2]string{t.Schema, t.Name}] = i
		}
	}
	rows, err := queryContext(ctx, conn, tx, statement)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var schema, table, nullable string
		var c Column
		if err := rows.Scan(&schema, &table, &c.Name, &c.Type, &nullable, &c.PrimaryKey); err != nil {
			return err
		}
		i, ok := index[[2]string{schema, table}]
		if !ok {
			continue
		}
		c.Nullable = nullable == "YES"
		out[i].Columns = append(out[i].Columns, c)
	}
	return rows.Err()
}

func IsFunction(kind string) bool {
	return strings.EqualFold(kind, "FUNCTION")
}

// FunctionDefinition returns the source definition for a function exposed by
// Schema. It is a read-only inspection operation, like Rows.
func (m *Manager) FunctionDefinition(ctx context.Context, name, schema, function string, agent bool) (string, error) {
	ctx, cancel := m.withTimeout(ctx)
	defer cancel()
	p, err := m.profile(name, agent)
	if err != nil {
		return "", err
	}
	isFunction := func(tables []Table) bool {
		t, ok := findTable(tables, schema, function)
		return ok && IsFunction(t.Type)
	}
	objects, err := m.objects(ctx, name, agent, isFunction)
	if err != nil {
		return "", err
	}
	if !isFunction(objects) {
		return "", errors.New("function not found")
	}
	_, conn, tx, finish, err := m.connection(ctx, p)
	if err != nil {
		return "", err
	}
	var statement string
	var args []any
	switch p.Driver {
	case "postgres":
		statement = `SELECT pg_get_functiondef(p.oid) FROM pg_proc p JOIN pg_namespace n ON n.oid=p.pronamespace WHERE n.nspname=$1 AND p.proname=$2 AND p.prokind='f' ORDER BY pg_get_function_identity_arguments(p.oid) LIMIT 1`
		args = []any{schema, function}
	case "mysql":
		statement = `SHOW CREATE FUNCTION ` + quoteFor(p.Driver, schema) + `.` + quoteFor(p.Driver, function)
	case "sqlserver":
		statement = `SELECT OBJECT_DEFINITION(OBJECT_ID(QUOTENAME(@p1) + '.' + QUOTENAME(@p2)))`
		args = []any{schema, function}
	default:
		return "", finish(errors.New("function definitions are not available for this database"))
	}
	rows, err := queryContext(ctx, conn, tx, statement, args...)
	if err != nil {
		return "", finish(err)
	}
	if !rows.Next() {
		rowErr := rows.Err()
		rows.Close()
		if rowErr != nil {
			return "", finish(rowErr)
		}
		return "", finish(errors.New("function definition is not available"))
	}
	columns, err := rows.Columns()
	if err != nil {
		rows.Close()
		return "", finish(err)
	}
	values := make([]any, len(columns))
	dest := make([]any, len(columns))
	for i := range values {
		dest[i] = &values[i]
	}
	if err := rows.Scan(dest...); err != nil {
		rows.Close()
		return "", finish(err)
	}
	rows.Close()
	definitionIndex := 0
	if p.Driver == "mysql" {
		definitionIndex = -1
		for i, column := range columns {
			if strings.HasPrefix(strings.ToLower(column), "create function") {
				definitionIndex = i
				break
			}
		}
	}
	if definitionIndex < 0 || definitionIndex >= len(values) || values[definitionIndex] == nil {
		return "", finish(errors.New("function definition is not available"))
	}
	switch definition := values[definitionIndex].(type) {
	case []byte:
		return string(definition), finish(nil)
	case string:
		return definition, finish(nil)
	default:
		return fmt.Sprint(definition), finish(nil)
	}
}

func (m *Manager) Rows(ctx context.Context, name, schema, table string, offset, limit int, agent bool) (Result, error) {
	return m.RowsWithOptions(ctx, name, schema, table, offset, limit, agent, RowOptions{})
}

func (m *Manager) RowsWithOptions(ctx context.Context, name, schema, table string, offset, limit int, agent bool, opts RowOptions) (Result, error) {
	ctx, cancel := m.withTimeout(ctx)
	defer cancel()
	p, err := m.profile(name, agent)
	if err != nil {
		return Result{}, err
	}
	if offset < 0 || offset > 1000000 {
		return Result{}, errors.New("invalid row offset")
	}
	hasColumn := func(t Table, name string) bool {
		for _, column := range t.Columns {
			if column.Name == name {
				return true
			}
		}
		return false
	}
	tables, err := m.objects(ctx, name, agent, func(tables []Table) bool {
		t, ok := findTable(tables, schema, table)
		return ok && (opts.SortColumn == "" || hasColumn(t, opts.SortColumn)) && (opts.FilterColumn == "" || hasColumn(t, opts.FilterColumn))
	})
	if err != nil {
		return Result{}, err
	}
	found, ok := findTable(tables, schema, table)
	if !ok {
		return Result{}, errors.New("table not found")
	}
	if IsFunction(found.Type) {
		return Result{}, errors.New("functions cannot be browsed as table rows")
	}
	object := &found
	known := func(name string) bool { return hasColumn(found, name) }
	if opts.SortColumn != "" && !known(opts.SortColumn) {
		return Result{}, errors.New("sort column not found")
	}
	if opts.FilterColumn != "" && !known(opts.FilterColumn) || opts.FilterNull && opts.FilterColumn == "" {
		return Result{}, errors.New("filter column not found")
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
	base := `SELECT * FROM ` + quoteFor(p.Driver, schema) + `.` + quoteFor(p.Driver, table)
	var args []any
	if opts.FilterColumn != "" {
		base += ` WHERE ` + quoteFor(p.Driver, opts.FilterColumn)
		if opts.FilterNull {
			base += ` IS NULL`
		} else {
			placeholder := "?"
			switch p.Driver {
			case "postgres":
				placeholder = "$1"
			case "sqlserver":
				placeholder = "@p1"
			}
			base += ` = ` + placeholder
			args = append(args, opts.FilterValue)
		}
	}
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
