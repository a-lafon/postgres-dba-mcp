package safesql

import "testing"

func TestEraseLiterals(t *testing.T) {
	tests := []struct{ name, sql, want string }{
		{"password of a utility statement", "ALTER ROLE app PASSWORD 'hunter2'", "ALTER ROLE app PASSWORD $1"},
		{"raw activity text", "SELECT * FROM users WHERE email = 'a@b.c' AND age > 42 AND score < 1.5",
			"SELECT * FROM users WHERE email = $1 AND age > $2 AND score < $3"},
		{"numbered after the existing parameters", "SELECT * FROM t WHERE a = $1 AND b = 'x' AND c = $3",
			"SELECT * FROM t WHERE a = $1 AND b = $4 AND c = $3"},
		{"every quoting", `SELECT E'x\'y', $$dollar$$, $t$tag$t$, U&'d0061', x'ff', b'01', 'a' 'b', 1e5, 0x1F`,
			"SELECT $1, $2, $3, $4, $5, $6, $7 $8, $9, $10"},
		{"typed literal", "SELECT now() - interval '1 day'", "SELECT now() - interval $1"},
		{"comments removed", "SELECT 1 /* user=alice@example.com */ FROM t -- token abc\nWHERE id = 2",
			"SELECT $1 FROM t WHERE id = $2"},
		{"quoted identifier kept", `SELECT "Email" FROM "Users"`, `SELECT "Email" FROM "Users"`},
		{"whitespace on one line", "SELECT a,\n\t b\r\nFROM t", "SELECT a, b FROM t"},
		{"normalized text unchanged", "SELECT * FROM t WHERE a = $1 LIMIT $2", "SELECT * FROM t WHERE a = $1 LIMIT $2"},
		{"masked text unchanged", "<insufficient privilege>", "<insufficient privilege>"},
		{"copy", "COPY (SELECT * FROM users WHERE name = 'Bob') TO STDOUT", "COPY (SELECT * FROM users WHERE name = $1) TO STDOUT"},
		// track_activity_query_size cuts texts in bytes: what follows the cut is unreadable, what precedes is kept.
		{"cut inside a string", "SELECT * FROM users WHERE email = 'alice@exa", "SELECT * FROM users WHERE email = …"},
		{"cut inside a string after a multibyte value", "SELECT 'été', * FROM t WHERE n = 'Zoé Mart",
			"SELECT $1, * FROM t WHERE n = …"},
		{"cut inside a comment", "SELECT * FROM t WHERE id = 7 /* user=alice@exa", "SELECT * FROM t WHERE id = $1 …"},
		{"cut inside a dollar quote", "SELECT $$secret val", "SELECT …"},
		{"cut inside a quoted identifier", `SELECT 1 AS "half`, "SELECT $1 AS …"},
		// With standard_conforming_strings off, \' does not end a plain string: the value would follow as names.
		{"backslash quote in a plain string", `ALTER ROLE app PASSWORD 'ab\'secret-pw'`, "ALTER ROLE app PASSWORD …"},
		{"cut at the first escaped quote", `SELECT 'x', 1 FROM t WHERE n = 'O\'Brien secret' AND id = 2`,
			"SELECT $1, $2 FROM t WHERE n = …"},
		// Read with it off, the string ends early and the next string starts where this lexer sees names.
		{"escaped quote before a doubled one", `SELECT 'O\'', name FROM t WHERE c = 'secret 4111'`, "SELECT …"},
		{"escaped quote after a string continuation", "SELECT 'a'\n'b\\' secret '", "SELECT …"},
		{"three backslashes before the quote", `SELECT 'a\\\' secret', 1`, "SELECT …"},
		{"escaped backslash before the quote kept", `SELECT 'a\\', 1`, "SELECT $1, $2"},
		{"regular expression kept", `SELECT * FROM t WHERE c ~ '^\d+$'`, "SELECT * FROM t WHERE c ~ $1"},
		{"escape string not cut", `SELECT E'O\'Brien', 2`, "SELECT $1, $2"},
		// The lexer refuses these without a usable position, or after the cut: nothing of the text is shown.
		{"invalid byte in an escape string", `SELECT E'zq7x \xff' FROM t`, Unreadable},
		{"invalid surrogate in an escape string", `SELECT E'zq7x \uD800' FROM t`, Unreadable},
		{"empty", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := EraseLiterals(tt.sql); got != tt.want {
				t.Errorf("EraseLiterals(%q)\n got %q\nwant %q", tt.sql, got, tt.want)
			}
		})
	}
}
