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
// comment, which the lexer cannot read: the text is kept up to that token and ends with "…". So is a text with a
// backslash before a quote in a plain string, which reads differently with standard_conforming_strings off. A text the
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
	// The lexer reads with standard_conforming_strings on, but the session that ran the text may have had it off:
	// then \' does not end a plain string, and the rest of the value would read as names. The two readings part only
	// at such a quote, so the text is kept up to the first plain string holding one.
	for i, t := range toks {
		if t.Kind == "SCONST" && sql[t.Start] == '\'' && escapesQuote(sql[t.Start:t.End]) {
			toks, sql, cut = toks[:i], sql[:t.Start], true
			break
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
			// A placeholder glued to "$" or to a name would read as another token: $$1$$ is a string.
			if out := b.String(); out != "" && glues(out[len(out)-1]) {
				b.WriteByte(' ')
			}
			b.WriteString("$" + strconv.Itoa(next))
			if t.End < len(sql) && glues(sql[t.End]) {
				b.WriteByte(' ')
			}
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
	// Only the whitespace of PostgreSQL's lexer separates tokens: a Unicode space such as U+0085 is part of a name.
	out := strings.Join(strings.FieldsFunc(b.String(), func(r rune) bool { return strings.ContainsRune(" \t\n\r\f\v", r) }), " ")
	if cut {
		out += " …"
	}
	return out
}

// escapesQuote reports whether s holds a quote after an odd run of backslashes, which with
// standard_conforming_strings off is part of the string: \\' still ends it, \' and \\\' do not.
func escapesQuote(s string) bool {
	n := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			n++
			continue
		case '\'':
			if n%2 == 1 {
				return true
			}
		}
		n = 0
	}
	return false
}

// glues reports whether c, next to a placeholder, would join it into one token: "$", or a character of a name
// or of a number.
func glues(c byte) bool {
	return c == '$' || c == '_' || c >= 0x80 || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}
