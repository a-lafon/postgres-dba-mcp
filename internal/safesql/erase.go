package safesql

import (
	"errors"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Unreadable replaces a whole query text that the lexer cannot read and that it gives no position for.
const Unreadable = "<query text erased: not readable by the lexer>"

// literalKinds are the lexer tokens of a constant: strings in every quoting, numbers and bit strings.
var literalKinds = map[string]bool{
	"SCONST": true, "USCONST": true, "ICONST": true, "FCONST": true, "BCONST": true, "XCONST": true,
}

// EraseLiterals returns a query text of another session, read from pg_stat_statements or pg_stat_activity,
// with every constant replaced by a $n placeholder and every comment removed: both can carry the values of
// that query. Placeholders are numbered after the highest $n of the text, as pg_stat_statements numbers its
// own. Whitespace runs become one space, so the text holds on one line.
//
// A text cut by track_activity_query_size can end inside a string, a quoted identifier, a dollar quote or a
// comment, which the lexer cannot read: the text is kept up to that token and ends with "…". A text the
// lexer refuses without a position is replaced by Unreadable.
func EraseLiterals(sql string) string {
	toks, err := scan(sql)
	cut := false
	if err != nil {
		var pe *parseError
		if !errors.As(err, &pe) || pe.Pos < 1 {
			return Unreadable
		}
		// The position counts characters from 1; keep the bytes before the unreadable token.
		end := 0
		for range pe.Pos - 1 {
			if end >= len(sql) {
				return Unreadable
			}
			_, w := utf8.DecodeRuneInString(sql[end:])
			end += w
		}
		sql, cut = sql[:end], true
		if toks, err = scan(sql); err != nil {
			return Unreadable
		}
	}
	next := 1
	for _, t := range toks {
		if t.Kind == "PARAM" {
			if n, err := strconv.Atoi(sql[t.Start+1 : t.End]); err == nil && n >= next {
				next = n + 1
			}
		}
	}
	var b strings.Builder
	last := 0
	for _, t := range toks {
		switch {
		case literalKinds[t.Kind]:
			b.WriteString(sql[last:t.Start])
			b.WriteString("$" + strconv.Itoa(next))
			next++
		case t.Kind == "C_COMMENT" || t.Kind == "SQL_COMMENT":
			b.WriteString(sql[last:t.Start])
			b.WriteByte(' ')
		default:
			b.WriteString(sql[last:t.End])
		}
		last = t.End
	}
	// Past the last token there is only whitespace, or the unreadable rest already cut off.
	out := strings.Join(strings.Fields(b.String()), " ")
	if cut {
		out += " …"
	}
	return out
}
