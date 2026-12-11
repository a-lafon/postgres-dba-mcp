package format

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgproto3"

	"github.com/a-lafon/postgres-steward-mcp/internal/db"
)

// maxErrorBytes caps a rendered error.
const maxErrorBytes = 2000

// sqlError ties a failure to the statement that caused it, so that Error can point at the error position.
type sqlError struct {
	sql string
	err error
}

func (e *sqlError) Error() string { return e.err.Error() }
func (e *sqlError) Unwrap() error { return e.err }

// WithSQL attaches the statement text to err; Error then shows the line holding a Postgres error position.
func WithSQL(err error, sql string) error {
	if err == nil {
		return nil
	}
	return &sqlError{sql: sql, err: err}
}

// ShiftPosition makes the POSITION of a Postgres error relative to the user's statement, when the server sent it
// after a prefix of n characters (DECLARE … FOR, EXPLAIN (…), PREPARE … AS).
func ShiftPosition(err error, n int) error {
	var pe *pgconn.PgError
	if errors.As(err, &pe) && int(pe.Position) > n {
		c := *pe
		c.Position -= int32(n) //nolint:gosec // G115: n < Position, an int32
		return &c
	}
	return err
}

// ctxRadius is the number of characters kept on each side of the error position in a long line.
const ctxRadius = 40

// sqlContext renders the psql-style context of a 1-based character position: "LINE n: <line>" and a caret line.
// A long line is cut around the position. It returns "" when the position is outside sql.
func sqlContext(sql string, pos int) string {
	r := []rune(sql)
	i := pos - 1
	if i < 0 || i > len(r) {
		return ""
	}
	start, line := 0, 1
	for k := 0; k < i; k++ {
		if r[k] == '\n' {
			start, line = k+1, line+1
		}
	}
	end := i
	for end < len(r) && r[end] != '\n' {
		end++
	}
	lo, hi, head, tail := start, end, "", ""
	if i-lo > ctxRadius {
		lo, head = i-ctxRadius, "..."
	}
	if hi-i > ctxRadius {
		hi, tail = i+ctxRadius, "..."
	}
	text := strings.NewReplacer("\r", " ", "\t", " ").Replace(string(r[lo:hi]))
	label := "LINE " + strconv.Itoa(line) + ": "
	return label + head + text + tail + "\n" + strings.Repeat(" ", len(label)+len(head)+i-lo) + "^"
}

// deniedRelation matches the message of SQLSTATE 42501 on a table, a view or a foreign table. PostgreSQL names the
// relation without its schema.
var deniedRelation = regexp.MustCompile(`^permission denied for (?:table|view|materialized view|foreign table) (.+)$`)

// accessHint returns what to do about a privilege error of role, or "": the GRANT that opens a table it may not
// read, or the CONNECTION LIMIT of the role it has reached.
func accessHint(pe *pgconn.PgError, role string) string {
	switch {
	case pe.Code == "42501":
		m := deniedRelation.FindStringSubmatch(pe.Message)
		if m == nil {
			return ""
		}
		return fmt.Sprintf("role %s may not read %s. A DBA can open the whole table with GRANT SELECT ON %s TO %s "+
			"(schema-qualified, with USAGE on its schema; postgres-steward-mcp role --table prints both). "+
			"The rows of that table will then be sent to the model provider with the tool results.",
			role, m[1], pgx.Identifier{m[1]}.Sanitize(), pgx.Identifier{role}.Sanitize())
	case pe.Code == "53300" && strings.Contains(pe.Message, "for role"):
		return fmt.Sprintf("each server instance opens up to %d connections: the CONNECTION LIMIT of role %s must be %d times "+
			"the number of instances that share it (ALTER ROLE %s CONNECTION LIMIT <n>)",
			db.MaxConns, role, db.MaxConns, pgx.Identifier{role}.Sanitize())
	}
	return ""
}

// Error renders err for a tool result: "ERROR: ..." lines, at most 2000 bytes. A connection error is
// rendered as such even when it wraps a Postgres error. role is the role of the connection, named in the hint of a
// privilege error.
func Error(err error, role string) string {
	var out string
	var ce *db.ConnectError
	var pe *pgconn.PgError
	var se *sqlError
	var big *pgproto3.ExceededMaxBodyLenErr
	switch {
	case errors.As(err, &big):
		out = fmt.Sprintf("ERROR: a row of the result is larger than %d MiB, more than the server reads in one piece "+
			"(the cells are cut much shorter anyway); select a shorter expression, such as left(col, 10000)", db.MaxRowBytes>>20)
	case errors.As(err, &ce):
		out = "ERROR: " + ce.Error()
		if errors.As(err, &pe) {
			if h := accessHint(pe, role); h != "" {
				out += "\nHINT: " + h
			}
		}
	case errors.As(err, &pe):
		var b strings.Builder
		b.WriteString("ERROR: " + pe.Message + " (SQLSTATE " + pe.Code + ")")
		if errors.As(err, &se) && pe.Position > 0 {
			if c := sqlContext(se.sql, int(pe.Position)); c != "" {
				b.WriteString("\n" + c)
			}
		}
		if pe.Detail != "" {
			b.WriteString("\nDETAIL: " + pe.Detail)
		}
		hint := pe.Hint
		if hint == "" {
			hint = accessHint(pe, role)
		}
		if hint != "" {
			b.WriteString("\nHINT: " + hint)
		}
		if pe.Position > 0 {
			b.WriteString("\nPOSITION: " + strconv.Itoa(int(pe.Position)))
		}
		out = b.String()
	default:
		out = "ERROR: " + err.Error()
	}
	if len(out) > maxErrorBytes {
		out = out[:maxErrorBytes]
		for !utf8.ValidString(out) {
			out = out[:len(out)-1]
		}
	}
	return out
}
