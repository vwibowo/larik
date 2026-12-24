package database

import (
	"strings"
)

// sqlCodeOnly returns s with string literals, quoted identifiers, and
// comments replaced by spaces. Byte offsets and newlines are preserved so
// callers can find statement boundaries in the cleaned text and cut the
// original. The rules follow each engine's lexer closely enough to keep
// keywords and semicolons inside literals from being mistaken for code:
//
//   - '…' strings with doubled quotes; MySQL also honors backslash escapes,
//     and PostgreSQL does in E'…' strings.
//   - "…" identifiers (strings in MySQL).
//   - `…` identifiers in MySQL and SQLite; […] in SQL Server and SQLite.
//   - $tag$…$tag$ bodies in PostgreSQL.
//   - -- and /* */ comments everywhere; # comments in MySQL only, since
//     SQL Server uses # for temporary table names.
func sqlCodeOnly(s, driver string) string {
	b := []byte(s)
	blank := func(from, to int) {
		for k := from; k < to && k < len(b); k++ {
			if b[k] != '\n' {
				b[k] = ' '
			}
		}
	}
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case strings.HasPrefix(s[i:], "--") || c == '#' && driver == "mysql":
			j := i
			for j < len(s) && s[j] != '\n' {
				j++
			}
			blank(i, j)
			i = j
		case strings.HasPrefix(s[i:], "/*"):
			j := strings.Index(s[i+2:], "*/")
			if j < 0 {
				j = len(s)
			} else {
				j += i + 4
			}
			blank(i, j)
			i = j
		case c == '$' && driver == "postgres" && (i == 0 || !identByte(s[i-1])):
			if tag, ok := dollarTag(s[i:]); ok {
				j := strings.Index(s[i+len(tag):], tag)
				if j < 0 {
					j = len(s)
				} else {
					j += i + 2*len(tag)
				}
				blank(i, j)
				i = j
				continue
			}
			i++
		case c == '\'' || c == '"' ||
			c == '`' && (driver == "mysql" || driver == "sqlite") ||
			c == '[' && (driver == "sqlserver" || driver == "sqlite"):
			end := c
			if c == '[' {
				end = ']'
			}
			backslash := driver == "mysql" && c != '`' ||
				driver == "postgres" && c == '\'' && i > 0 && (s[i-1] == 'E' || s[i-1] == 'e') && (i < 2 || !identByte(s[i-2]))
			j := i + 1
			for j < len(s) {
				if backslash && s[j] == '\\' {
					j += 2
					continue
				}
				if s[j] == end {
					j++
					if j < len(s) && s[j] == end {
						j++
						continue
					}
					break
				}
				j++
			}
			blank(i, j)
			i = j
		default:
			i++
		}
	}
	return string(b)
}

func identByte(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c >= 0x80
}

// dollarTag returns the opening $tag$ at the start of s, if any. A tag
// cannot start with a digit, so $1 parameters are not tags.
func dollarTag(s string) (string, bool) {
	for j := 1; j < len(s); j++ {
		switch {
		case s[j] == '$':
			return s[:j+1], true
		case identByte(s[j]) && !(j == 1 && s[j] >= '0' && s[j] <= '9'):
		default:
			return "", false
		}
	}
	return "", false
}

// SplitStatements cuts a script into statements. Semicolons end statements
// outside literals and comments, except inside the BEGIN … END body of a
// trigger, procedure, or function. SQL Server scripts are cut only at GO
// lines, since a batch may hold several statements.
func SplitStatements(script, driver string) []string {
	code := sqlCodeOnly(script, driver)
	var out []string
	add := func(from, to int) {
		if strings.TrimSpace(code[from:to]) == "" {
			return
		}
		out = append(out, strings.TrimSpace(script[from:to]))
	}
	if driver == "sqlserver" {
		start := 0
		for pos := 0; pos <= len(code); {
			end := strings.IndexByte(code[pos:], '\n')
			if end < 0 {
				end = len(code)
			} else {
				end += pos
			}
			if line := strings.TrimSpace(code[pos:end]); strings.EqualFold(line, "GO") {
				add(start, pos)
				start = end
			}
			pos = end + 1
		}
		add(start, len(code))
		return out
	}
	start, depth := 0, 0
	routine := false
	for i := 0; i < len(code); i++ {
		c := code[i]
		if identByte(c) && (i == 0 || !identByte(code[i-1])) {
			j := i
			for j < len(code) && identByte(code[j]) {
				j++
			}
			word := strings.ToUpper(code[i:j])
			if !routine && (word == "TRIGGER" || word == "PROCEDURE" || word == "FUNCTION" || word == "EVENT") {
				words := sqlWords(code[start:i])
				routine = len(words) > 0 && words[0] == "CREATE"
			}
			if routine {
				switch word {
				case "BEGIN", "CASE":
					depth++
				case "END":
					// END IF, END LOOP, … close blocks that were never
					// counted; END CASE closes a counted CASE.
					k := j
					for k < len(code) && !identByte(code[k]) && code[k] != ';' {
						k++
					}
					n := k
					for n < len(code) && identByte(code[n]) {
						n++
					}
					switch strings.ToUpper(code[k:n]) {
					case "IF", "LOOP", "WHILE", "REPEAT":
						j = n
					case "CASE":
						j = n
						depth = max(0, depth-1)
					default:
						depth = max(0, depth-1)
					}
				}
			}
			i = j - 1
			continue
		}
		if c == ';' && depth == 0 {
			add(start, i)
			start, routine = i+1, false
		}
	}
	add(start, len(code))
	return out
}

func firstWord(statement, driver string) string {
	words := sqlWords(sqlCodeOnly(statement, driver))
	if len(words) == 0 {
		return ""
	}
	return words[0]
}

func hasWord(statement, driver string, want ...string) bool {
	for _, word := range sqlWords(sqlCodeOnly(statement, driver)) {
		for _, w := range want {
			if word == w {
				return true
			}
		}
	}
	return false
}

// returnsRows reports whether a statement should be run as a query rather
// than with Exec, so its result set is shown.
func returnsRows(statement, driver string) bool {
	switch firstWord(statement, driver) {
	case "SELECT", "WITH", "VALUES", "TABLE", "SHOW", "EXPLAIN", "DESCRIBE", "DESC", "PRAGMA", "EXEC", "EXECUTE", "CALL":
		return true
	}
	return hasWord(statement, driver, "RETURNING", "OUTPUT")
}

// changesSchema reports whether a statement may create, alter, or remove
// database objects, so the object list must be read again.
func changesSchema(statement, driver string) bool {
	switch firstWord(statement, driver) {
	case "CREATE", "ALTER", "DROP", "RENAME", "COMMENT", "EXEC", "EXECUTE", "CALL":
		return true
	}
	return false
}

// Destructive describes the first statement in a script that removes
// objects or changes every row of a table, or returns "" when there is none.
func Destructive(script, driver string) string {
	for _, statement := range SplitStatements(script, driver) {
		words := sqlWords(sqlCodeOnly(statement, driver))
		if len(words) == 0 {
			continue
		}
		switch words[0] {
		case "DROP":
			return "drops a database object"
		case "TRUNCATE":
			return "removes every row of a table"
		case "ALTER":
			return "changes a table's structure"
		case "DELETE", "UPDATE":
			where := false
			for _, w := range words {
				if w == "WHERE" {
					where = true
					break
				}
			}
			if !where {
				if words[0] == "DELETE" {
					return "deletes every row of a table (no WHERE clause)"
				}
				return "updates every row of a table (no WHERE clause)"
			}
		}
	}
	return ""
}
