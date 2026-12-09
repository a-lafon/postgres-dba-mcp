package safesql

import (
	"sort"
	"strings"
)

// call is one function call found in a statement.
type call struct {
	schema string // second-to-last name part, lowercase, empty if unqualified
	name   string // last name part, lowercase
	full   string // all name parts joined by '.', as parsed
	// rawSchema and rawName are those two parts with the case the parser
	// reported, which is the spelling pg_proc holds for a quoted identifier.
	rawSchema, rawName string
	loc                float64
}

// HasFuncCall reports whether sql calls at least one function, that is
// whether running only part of it could leave anything behind. A statement
// the parser cannot read takes the cautious side.
func HasFuncCall(sql string) bool {
	stmts, err := parseStatements(sql)
	if err != nil {
		return true
	}
	return len(funcCalls(stmts)) > 0
}

// funcCalls returns every FuncCall anywhere under n, and the SQL/JSON and
// MERGE syntax that older servers read as one (sqlJSONName), in source order. The
// walk is generic on purpose: no clause can be forgotten.
func funcCalls(n any) []call {
	var calls []call
	walk(n, func(key string, body map[string]any) {
		if name := sqlJSONName(key, body); name != "" {
			calls = append(calls, call{name: name, rawName: name, full: name, loc: firstLocation(body)})
			return
		}
		if key != "FuncCall" {
			return
		}
		var parts []string
		names, _ := body["funcname"].([]any)
		for _, p := range names {
			if _, s := node(p); s != nil {
				v, _ := s["sval"].(string)
				parts = append(parts, v)
			}
		}
		if len(parts) == 0 {
			return
		}
		c := call{
			name:    strings.ToLower(parts[len(parts)-1]),
			rawName: parts[len(parts)-1],
			full:    strings.Join(parts, "."),
		}
		if len(parts) > 1 {
			c.schema = strings.ToLower(parts[len(parts)-2])
			c.rawSchema = parts[len(parts)-2]
		}
		c.loc, _ = body["location"].(float64)
		calls = append(calls, c)
	})
	sort.SliceStable(calls, func(i, j int) bool { return calls[i].loc < calls[j].loc })
	return calls
}

// sqlJSONName returns the function name of a node the parser, which follows PostgreSQL 17, reads as SQL/JSON or MERGE
// syntax: PostgreSQL 14 to 16 read some of these as the call of a function of that name, which a user may have
// created. Empty for any other node.
func sqlJSONName(key string, body map[string]any) string {
	switch key {
	case "JsonFuncExpr":
		switch body["op"] {
		case "JSON_VALUE_OP":
			return "json_value"
		case "JSON_QUERY_OP":
			return "json_query"
		case "JSON_EXISTS_OP":
			return "json_exists"
		}
	case "JsonParseExpr":
		return "json"
	case "JsonScalarExpr":
		return "json_scalar"
	case "JsonSerializeExpr":
		return "json_serialize"
	case "JsonArrayConstructor", "JsonArrayQueryConstructor":
		return "json_array"
	case "JsonObjectConstructor":
		return "json_object"
	case "JsonArrayAgg":
		return "json_arrayagg"
	case "JsonObjectAgg":
		return "json_objectagg"
	case "MergeSupportFunc":
		return "merge_action"
	}
	return ""
}

// implicitCalls returns the names PostgreSQL may read as the call of a function with one argument: every field of a
// field selection, (expr).f, and the last name of a qualified column reference, alias.f. When expr or alias has no
// field f, PostgreSQL calls f(expr), or f(alias) with the row of a table or the value of a function in FROM. Most
// such names are columns, which only the catalog tells apart. They come in source order, then by name.
func implicitCalls(n any) []call {
	var calls []call
	add := func(f any, loc float64) {
		if k, s := node(f); k == "String" {
			v, _ := s["sval"].(string)
			calls = append(calls, call{name: strings.ToLower(v), rawName: v, full: v, loc: loc})
		}
	}
	walk(n, func(key string, body map[string]any) {
		switch key {
		case "A_Indirection": // every field: in (x).f.g, f(x) is a value whose field g may be g(f(x))
			loc := firstLocation(body["arg"])
			fields, _ := body["indirection"].([]any)
			for _, f := range fields {
				add(f, loc)
			}
		case "ColumnRef": // a.b, s.a.b: only the last name can be a function
			if fields, _ := body["fields"].([]any); len(fields) > 1 {
				loc, _ := body["location"].(float64)
				add(fields[len(fields)-1], loc)
			}
		}
	})
	sort.SliceStable(calls, func(i, j int) bool {
		if calls[i].loc != calls[j].loc {
			return calls[i].loc < calls[j].loc
		}
		return calls[i].rawName < calls[j].rawName
	})
	return calls
}

// firstLocation returns the smallest location under n: an A_Indirection has none of its own.
func firstLocation(n any) float64 {
	first := -1.0
	walk(n, func(_ string, body map[string]any) {
		if l, ok := body["location"].(float64); ok && l >= 0 && (first < 0 || l < first) {
			first = l
		}
	})
	return first
}
