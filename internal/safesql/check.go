package safesql

import (
	"errors"
	"fmt"
	"strings"
)

// Kind is the class of an accepted statement.
type Kind int

// The statement kinds. The zero Kind means "no single statement".
const (
	// Select is a SelectStmt (SELECT, VALUES, TABLE, set operations, WITH)
	// that can run inside DECLARE CURSOR.
	Select Kind = iota + 1
	// Explain is an EXPLAIN statement.
	Explain
	// Show is a SHOW statement.
	Show
	// Other is any other statement, or a SELECT with an INTO clause or a
	// data-modifying CTE. Only Classify returns it.
	Other
)

// Statement describes an accepted statement.
type Statement struct {
	Kind Kind
	// Analyze is true when Kind is Explain and the ANALYZE option is on.
	Analyze bool
	// Unresolved holds, in source order and without repeats, the function
	// calls that no name rule decided, then the names written as fields that
	// no name rule allowed. Gate settles them against the catalog before the
	// statement runs or is planned.
	Unresolved []FuncRef
}

// Executes reports whether running the statement evaluates its function
// calls. A plain EXPLAIN only plans, and the planner never folds a volatile
// function, so it evaluates none.
func (s Statement) Executes() bool {
	return s.Kind == Select || (s.Kind == Explain && s.Analyze)
}

const (
	errEmpty      = "restricted mode: empty query"
	errMulti      = "restricted mode: only one statement per call is allowed"
	errExplain    = "restricted mode: EXPLAIN is only allowed on SELECT, VALUES, TABLE or WITH … SELECT"
	errInto       = "restricted mode: SELECT … INTO is not allowed"
	errLocking    = "restricted mode: row locking (FOR UPDATE/SHARE) is not allowed"
	errDataWith   = "restricted mode: data-modifying WITH (INSERT/UPDATE/DELETE/MERGE) is not allowed"
	errNotAllowed = "restricted mode: %s statements are not allowed (allowed: SELECT, VALUES, TABLE, WITH, EXPLAIN, SHOW)"
)

// DeniedFuncError is the refusal of a function call the policy denies. It is
// a type, not a message, so that a caller can tell it from a refusal the
// access mode alone decides.
type DeniedFuncError struct{ Func string }

func (e *DeniedFuncError) Error() string {
	return fmt.Sprintf("restricted mode: function %s() is not allowed", e.Func)
}

// ActivityError is the refusal of a relation or function that returns the
// query texts of other sessions. Like DeniedFuncError, unrestricted mode is
// what lifts it, so no caller should suggest that mode.
type ActivityError struct{ Name, Hint string }

func (e *ActivityError) Error() string {
	return fmt.Sprintf("restricted mode: %s is not allowed, since query texts carry the values of other sessions; %s",
		e.Name, e.Hint)
}

// The tools that answer what a refused relation is read for. A count of sessions by state reads no query
// text, but telling it from a read of query in the parse tree is the analysis that missed field notation.
const (
	sessionsHint = "analyze_locks shows the lock waits and open transactions with literals and comments erased " +
		"from their queries, analyze_db_health counts the sessions"
	statementsHint = "get_top_queries shows them with literals and comments erased"
)

// activity maps the relations and functions that return other sessions' query texts, as path.Match
// patterns of a lowercase name in any schema, to the tools that answer what they are read for. The views
// and functions of pg_stat_statements, pg_stat_monitor and pg_qualstats share their names.
var activity = []struct{ pattern, hint string }{
	{"pg_stat_activity", sessionsHint},
	{"pg_stat_get_activity", sessionsHint},
	{"pg_stat_get_backend_activity", sessionsHint},
	{"pg_stat_statements", statementsHint},
	{"pg_stat_monitor*", statementsHint},
	{"pg_qualstats*", statementsHint},
}

// activityRef returns the refusal of the first relation under n, or else of the first of calls, that activity
// names. calls holds the function calls and the names written as fields, which are refused on their name alone.
func activityRef(n any, calls []call) error {
	var found *ActivityError
	try := func(name string) {
		for _, a := range activity {
			if found == nil && match(a.pattern, strings.ToLower(name)) {
				found = &ActivityError{Name: name, Hint: a.hint}
			}
		}
	}
	walk(n, func(key string, body map[string]any) {
		if key == "RangeVar" {
			try(str(body["relname"]))
		}
	})
	for _, c := range calls {
		try(c.rawName)
	}
	if found == nil {
		return nil
	}
	return found
}

// Check accepts sql only when it is exactly one SELECT-like statement (see
// the sql-safety spec) whose every function call p allows and that reads no
// other session's query text. The error text is the message returned to the client.
func Check(sql string, p *Policy) (Statement, error) {
	if p == nil {
		return Statement{}, errors.New("safesql: nil policy")
	}
	stmts, err := parseStatements(sql)
	if err != nil {
		return Statement{}, err
	}
	switch len(stmts) {
	case 0:
		return Statement{}, errors.New(errEmpty)
	case 1:
	default:
		return Statement{}, errors.New(errMulti)
	}
	name, body := statementNode(stmts[0])
	var st Statement
	switch name {
	case "SelectStmt":
		if err := selectRules(body); err != nil {
			return Statement{}, err
		}
		st.Kind = Select
	case "ExplainStmt":
		innerName, inner := node(body["query"])
		if innerName != "SelectStmt" {
			return Statement{}, errors.New(errExplain)
		}
		if err := selectRules(inner); err != nil {
			return Statement{}, err
		}
		st = Statement{Kind: Explain, Analyze: explainAnalyze(body)}
	case "VariableShowStmt":
		st.Kind = Show
	default:
		return Statement{}, fmt.Errorf(errNotAllowed, name)
	}
	seen := map[string]bool{}
	calls := funcCalls(stmts[0])
	for _, c := range calls {
		switch p.decide(c) {
		case denied:
			return Statement{}, &DeniedFuncError{Func: c.full}
		case undecided:
			key := c.rawSchema + "." + c.rawName
			if !seen[key] {
				seen[key] = true
				st.Unresolved = append(st.Unresolved, FuncRef{Schema: c.rawSchema, Name: c.rawName, Full: c.full})
			}
		}
	}
	// A name written as a field calls a function only when there is no field of that name, which the catalog
	// alone tells: the gate refuses it when it reaches a function these rules or the gate would refuse.
	implicit := implicitCalls(stmts[0])
	for _, c := range implicit {
		v := p.decide(c)
		if key := "()." + c.rawName; v != allowed && !seen[key] {
			seen[key] = true
			st.Unresolved = append(st.Unresolved, FuncRef{Name: c.rawName, Full: c.full, Implicit: true, Denied: v == denied})
		}
	}
	if err := activityRef(stmts[0], append(calls, implicit...)); err != nil {
		return Statement{}, err
	}
	return st, nil
}

// Classify parses sql and reports how many statements it holds and, when
// there is exactly one, its Kind (zero otherwise). It applies no statement or
// function rule: it fails only on syntax errors.
func Classify(sql string) (count int, kind Kind, err error) {
	stmts, err := parseStatements(sql)
	if err != nil {
		return 0, 0, err
	}
	if len(stmts) != 1 {
		return len(stmts), 0, nil
	}
	name, body := statementNode(stmts[0])
	switch name {
	case "SelectStmt":
		if f := scanSelect(body); f.into || f.dml {
			return 1, Other, nil
		}
		return 1, Select, nil
	case "ExplainStmt":
		return 1, Explain, nil
	case "VariableShowStmt":
		return 1, Show, nil
	}
	return 1, Other, nil
}

// parseStatements parses sql and returns the raw statements.
func parseStatements(sql string) ([]any, error) {
	tree, err := parse(sql)
	if err != nil {
		return nil, err
	}
	root, _ := tree.(map[string]any)
	stmts, _ := root["stmts"].([]any)
	return stmts, nil
}

// statementNode returns the node name and body of a RawStmt entry.
func statementNode(raw any) (string, map[string]any) {
	m, _ := raw.(map[string]any)
	return node(m["stmt"])
}

// node unpacks a {"NodeName": {...}} wrapper.
func node(n any) (string, map[string]any) {
	m, ok := n.(map[string]any)
	if !ok {
		return "", nil
	}
	for k, v := range m {
		body, _ := v.(map[string]any)
		return k, body
	}
	return "", nil
}

// walk calls fn for every value of the tree that is an object, with the key
// that holds it: a node wrapper key ("FuncCall") or a field name.
func walk(n any, fn func(key string, body map[string]any)) {
	switch v := n.(type) {
	case map[string]any:
		for k, c := range v {
			if body, ok := c.(map[string]any); ok {
				fn(k, body)
			}
			walk(c, fn)
		}
	case []any:
		for _, c := range v {
			walk(c, fn)
		}
	}
}

type selectFindings struct{ into, lock, dml bool }

// scanSelect looks, at every nesting level under n, for INTO clauses,
// locking clauses and data-modifying CTEs.
func scanSelect(n map[string]any) selectFindings {
	var f selectFindings
	check := func(key string, body map[string]any) {
		switch key {
		case "SelectStmt":
			f.into = f.into || body["intoClause"] != nil
			if l, _ := body["lockingClause"].([]any); len(l) > 0 {
				f.lock = true
			}
		case "CommonTableExpr":
			switch q, _ := node(body["ctequery"]); q {
			case "InsertStmt", "UpdateStmt", "DeleteStmt", "MergeStmt":
				f.dml = true
			}
		}
	}
	// n itself is a SelectStmt body: check it as a node, then its subtree.
	check("SelectStmt", n)
	walk(n, check)
	return f
}

// selectRules applies the SELECT-form rules to a SelectStmt body.
func selectRules(body map[string]any) error {
	f := scanSelect(body)
	switch {
	case f.into:
		return errors.New(errInto)
	case f.lock:
		return errors.New(errLocking)
	case f.dml:
		return errors.New(errDataWith)
	}
	return nil
}

// explainAnalyze reads the boolean value of the ANALYZE option of an
// ExplainStmt body. Unreadable values count as true: it is the cautious side.
func explainAnalyze(body map[string]any) bool {
	opts, _ := body["options"].([]any)
	on := false
	for _, o := range opts {
		name, def := node(o)
		if name != "DefElem" {
			continue
		}
		if n, _ := def["defname"].(string); n != "analyze" && n != "analyse" {
			continue
		}
		on = optionBool(def["arg"])
	}
	return on
}

// optionBool mirrors Postgres' boolean option parsing; no argument means on.
func optionBool(arg any) bool {
	kind, v := node(arg)
	switch kind {
	case "":
		return true
	case "Integer":
		i, _ := v["ival"].(float64)
		return i != 0
	case "String":
		s, _ := v["sval"].(string)
		s = strings.ToLower(s)
		switch {
		case s == "":
			return true
		case strings.HasPrefix("false", s), strings.HasPrefix("no", s), s == "off", s == "of", s == "0":
			return false
		}
		return true
	}
	return true
}
