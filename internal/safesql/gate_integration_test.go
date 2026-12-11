//go:build integration

package safesql

import (
	"context"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/a-lafon/postgres-steward-mcp/internal/testpg"
)

// TestGate runs the gate against a real catalog: a function the name rules
// leave undecided is refused only when the server does not ship it and it is
// either SECURITY DEFINER, or VOLATILE, cleared by no review and executed.
func TestGate(t *testing.T) {
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, testpg.Admin(t))
	if err != nil {
		t.Fatal(err)
	}
	// Registered first, so it runs after the cleanup that needs the connection.
	t.Cleanup(func() { _ = admin.Close(ctx) })

	// gate_path is put on the search path of each test transaction, so its
	// random() shadows a built-in name, while gate_off_path stays out of
	// reach. Nothing is created in public: a fixture object of the same name
	// must never be dropped by this test.
	setup := []string{
		`CREATE SCHEMA IF NOT EXISTS gate_path`,
		`CREATE SCHEMA IF NOT EXISTS gate_off_path`,
		`GRANT USAGE ON SCHEMA gate_path TO PUBLIC`,
		`CREATE FUNCTION gate_path.gate_volatile() RETURNS int LANGUAGE sql AS 'SELECT 1'`,
		`CREATE FUNCTION gate_path.gate_stable() RETURNS int LANGUAGE sql STABLE AS 'SELECT 1'`,
		`CREATE FUNCTION gate_path.random() RETURNS int LANGUAGE sql AS 'SELECT 1'`,
		`CREATE FUNCTION gate_path.random(v int) RETURNS int LANGUAGE sql AS 'SELECT v'`,
		`CREATE FUNCTION gate_off_path.gate_hidden() RETURNS int LANGUAGE sql AS 'SELECT 1'`,
		`CREATE FUNCTION gate_path.gate_definer() RETURNS int LANGUAGE sql STABLE SECURITY DEFINER AS 'SELECT 1'`,
		`CREATE FUNCTION gate_path.gate_definer_volatile() RETURNS int LANGUAGE sql SECURITY DEFINER AS 'SELECT 1'`,
		// PostgreSQL 16 and older call this function for json_value(x, '$'), which the parser reads as SQL/JSON syntax.
		`CREATE FUNCTION gate_path.json_value(a text, b text) RETURNS text LANGUAGE sql STABLE SECURITY DEFINER AS 'SELECT a'`,
		// Names written as fields: (expr).f calls f(expr) when there is no field f.
		`CREATE FUNCTION gate_path.gate_field(t text) RETURNS text LANGUAGE sql STABLE SECURITY DEFINER AS 'SELECT t'`,
		`CREATE FUNCTION gate_path.gate_field_defaults(a text, b int DEFAULT 1, c int DEFAULT 2) RETURNS text LANGUAGE sql AS 'SELECT a'`,
		`CREATE FUNCTION gate_path.gate_field_variadic(VARIADIC a text[]) RETURNS text LANGUAGE sql AS 'SELECT a[1]'`,
		`CREATE FUNCTION gate_path.gate_field_two(a text, b int) RETURNS text LANGUAGE sql AS 'SELECT a'`,
		// Aggregates run their support functions, which the aggregate's own pg_proc row does not describe.
		`CREATE FUNCTION gate_path.gate_step(s int, v int) RETURNS int LANGUAGE sql IMMUTABLE AS 'SELECT s + v'`,
		`CREATE FUNCTION gate_path.gate_step_definer(s int, v int) RETURNS int LANGUAGE sql STABLE SECURITY DEFINER AS 'SELECT s + v'`,
		`CREATE FUNCTION gate_path.gate_step_volatile(s int, v int) RETURNS int LANGUAGE sql AS 'SELECT s + v'`,
		`CREATE FUNCTION gate_path.gate_final_definer(s int) RETURNS int LANGUAGE sql STABLE SECURITY DEFINER AS 'SELECT s'`,
		`CREATE AGGREGATE gate_path.gate_agg(int) (SFUNC = gate_path.gate_step, STYPE = int, INITCOND = '0')`,
		`CREATE AGGREGATE gate_path.gate_agg_builtin(int) (SFUNC = int4larger, STYPE = int)`,
		`CREATE AGGREGATE gate_path.gate_agg_definer(int) (SFUNC = gate_path.gate_step_definer, STYPE = int, INITCOND = '0')`,
		`CREATE AGGREGATE gate_path.gate_agg_final(int) (SFUNC = gate_path.gate_step, STYPE = int, INITCOND = '0', FINALFUNC = gate_path.gate_final_definer)`,
		`CREATE AGGREGATE gate_path.gate_agg_combine(int) (SFUNC = gate_path.gate_step, STYPE = int, INITCOND = '0', COMBINEFUNC = gate_path.gate_step_definer, PARALLEL = SAFE)`,
		`CREATE AGGREGATE gate_path.gate_agg_moving(int) (SFUNC = gate_path.gate_step, STYPE = int, INITCOND = '0',
			MSFUNC = gate_path.gate_step_definer, MINVFUNC = gate_path.gate_step, MSTYPE = int, MINITCOND = '0')`,
		`CREATE AGGREGATE gate_path.gate_agg_volatile(int) (SFUNC = gate_path.gate_step_volatile, STYPE = int, INITCOND = '0')`,
		`CREATE AGGREGATE gate_path.gate_agg_activity(int) (SFUNC = int4larger, STYPE = int, FINALFUNC = pg_stat_get_backend_activity)`,
	}
	drop := func() {
		for _, s := range []string{
			`DROP SCHEMA IF EXISTS gate_path CASCADE`,
			`DROP SCHEMA IF EXISTS gate_off_path CASCADE`,
		} {
			if _, err := admin.Exec(ctx, s); err != nil {
				t.Fatalf("%s: %v", s, err)
			}
		}
	}
	drop()
	t.Cleanup(drop)
	for _, s := range setup {
		if _, err := admin.Exec(ctx, s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}

	tests := []struct {
		name, sql string
		allow     []string
		planned   bool   // the statement is only planned: Gate gets executes false
		wantErr   string // substring; empty means the gate lets it through
	}{
		{name: "built-in volatile", sql: "SELECT now()"},
		{name: "a shadow of a built-in name is refused", sql: "SELECT random()", wantErr: "random() is VOLATILE"},
		// The built-in takes no int, so the server calls public.random(int):
		// a candidate in pg_catalog must not stand for the whole name.
		{name: "a shadow the built-in does not cover", sql: "SELECT random(1)", wantErr: "random() is VOLATILE"},
		{name: "reviewed extension function", sql: "SELECT hypopg_reset()"},
		{name: "user stable", sql: "SELECT gate_stable()"},
		{name: "unknown name resolves to nothing", sql: "SELECT gate_does_not_exist()"},
		{name: "user volatile", sql: "SELECT gate_volatile()", wantErr: "gate_volatile() is VOLATILE and was not reviewed"},
		{name: "user volatile, qualified", sql: "SELECT gate_path.gate_volatile()", wantErr: "gate_path.gate_volatile() is VOLATILE"},
		{name: "volatile off the search path, qualified", sql: "SELECT gate_off_path.gate_hidden()", wantErr: "gate_off_path.gate_hidden() is VOLATILE"},
		{name: "a shadow reached by its schema", sql: "SELECT gate_path.random()", wantErr: "gate_path.random() is VOLATILE"},
		{name: "user allow wins over the gate", sql: "SELECT gate_volatile()", allow: []string{"gate_volatile"}},
		{name: "user volatile, only planned", sql: "SELECT gate_volatile()", planned: true},
		{name: "security definer", sql: "SELECT gate_definer()", wantErr: "gate_definer() is SECURITY DEFINER, so it runs with the rights of its owner"},
		{name: "security definer, only planned", sql: "SELECT gate_definer()", planned: true, wantErr: "gate_definer() is SECURITY DEFINER"},
		{name: "volatile security definer gets the definer refusal", sql: "SELECT gate_definer_volatile()", wantErr: "gate_definer_volatile() is SECURITY DEFINER"},
		{name: "SQL/JSON syntax that older servers read as a call", sql: "SELECT json_value('a', '$')", wantErr: "json_value() is SECURITY DEFINER"},
		{name: "SQL/JSON syntax that reaches no user function", sql: "SELECT json_scalar(1), json_array(1, 2)"},
		{name: "user allow wins over the definer refusal", sql: "SELECT gate_definer()", allow: []string{"gate_definer"}},
		{name: "denied built-in written as a field", sql: "SELECT (42::bigint).pg_try_advisory_lock", wantErr: "function pg_try_advisory_lock() is not allowed (written alias.pg_try_advisory_lock"},
		{name: "denied built-in, any field of a chain", sql: "SELECT (42::bigint).pg_try_advisory_lock.text", wantErr: "function pg_try_advisory_lock() is not allowed"},
		{name: "denied built-in as the field of an alias", sql: "SELECT x.ts_stat FROM upper('select 1') AS x", wantErr: "function ts_stat() is not allowed"},
		{name: "denied built-in written as a field, only planned", sql: "SELECT (42::bigint).pg_try_advisory_lock", planned: true, wantErr: "function pg_try_advisory_lock() is not allowed"},
		{name: "a column named like a denied pattern reaches no function", sql: "SELECT l.http_status FROM (VALUES (200)) AS l(http_status)"},
		{name: "qualified columns of the catalog", sql: "SELECT c.oid, c.relname, (c).relkind FROM pg_class c"},
		{name: "security definer written as a field", sql: "SELECT ('a'::text).gate_field", wantErr: "gate_field() is SECURITY DEFINER"},
		{name: "one argument and two defaults", sql: "SELECT x.gate_field_defaults FROM upper('a') AS x", wantErr: "gate_field_defaults() is VOLATILE"},
		{name: "variadic", sql: "SELECT ('a'::text).gate_field_variadic", wantErr: "gate_field_variadic() is VOLATILE"},
		{name: "two arguments cannot be a field", sql: "SELECT x.gate_field_two FROM upper('a') AS x"},
		{name: "user allow wins over a field", sql: "SELECT ('a'::text).gate_field", allow: []string{"gate_field"}},
		{name: "built-in aggregate", sql: "SELECT sum(x), array_agg(x) FROM (VALUES (1)) AS v(x)"},
		{name: "user aggregate of immutable functions", sql: "SELECT gate_agg(x) FROM (VALUES (1)) AS v(x)"},
		{name: "user aggregate of an immutable built-in", sql: "SELECT gate_agg_builtin(x) FROM (VALUES (1)) AS v(x)"},
		{name: "aggregate with a SECURITY DEFINER transition function", sql: "SELECT gate_agg_definer(x) FROM (VALUES (1)) AS v(x)",
			wantErr: "gate_step_definer() (run by the aggregate gate_agg_definer()) is SECURITY DEFINER, so it runs with the rights of its owner, " +
				"not those of the server's role; pass --allow-function gate_agg_definer to call it anyway"},
		{name: "aggregate with a SECURITY DEFINER transition function, only planned", sql: "SELECT gate_agg_definer(x) FROM (VALUES (1)) AS v(x)",
			planned: true, wantErr: "gate_step_definer() (run by the aggregate gate_agg_definer()) is SECURITY DEFINER"},
		{name: "aggregate with a SECURITY DEFINER final function", sql: "SELECT gate_path.gate_agg_final(x) FROM (VALUES (1)) AS v(x)",
			wantErr: "gate_final_definer() (run by the aggregate gate_path.gate_agg_final()) is SECURITY DEFINER"},
		{name: "aggregate with a SECURITY DEFINER combine function", sql: "SELECT gate_agg_combine(x) FROM (VALUES (1)) AS v(x)",
			wantErr: "gate_step_definer() (run by the aggregate gate_agg_combine()) is SECURITY DEFINER"},
		{name: "aggregate with a SECURITY DEFINER moving-aggregate function", sql: "SELECT gate_agg_moving(x) OVER (ROWS 1 PRECEDING) FROM (VALUES (1)) AS v(x)",
			wantErr: "gate_step_definer() (run by the aggregate gate_agg_moving()) is SECURITY DEFINER"},
		{name: "aggregate with a volatile transition function", sql: "SELECT gate_agg_volatile(x) FROM (VALUES (1)) AS v(x)",
			wantErr: "gate_step_volatile() (run by the aggregate gate_agg_volatile()) is VOLATILE and was not reviewed"},
		{name: "aggregate with a volatile transition function, only planned", sql: "SELECT gate_agg_volatile(x) FROM (VALUES (1)) AS v(x)", planned: true},
		{name: "aggregate with a built-in final function that is not immutable", sql: "SELECT gate_agg_activity(x) FROM (VALUES (1)) AS v(x)",
			wantErr: "function pg_stat_get_backend_activity() (run by the aggregate gate_agg_activity()) is not allowed; " +
				"pass --allow-function gate_agg_activity to call the aggregate anyway"},
		{name: "user allow wins over an aggregate", sql: "SELECT gate_agg_definer(x) FROM (VALUES (1)) AS v(x)", allow: []string{"gate_agg_definer"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, err := NewPolicy(tt.allow, nil)
			if err != nil {
				t.Fatal(err)
			}
			st, err := Check(tt.sql, p)
			if err != nil {
				t.Fatalf("Check: %v", err)
			}
			if !st.Executes() {
				t.Fatalf("Executes() is false for %q", tt.sql)
			}
			conn, err := pgx.Connect(ctx, testpg.RO(t))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = conn.Close(ctx) }()
			tx, err := conn.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback(ctx) }()
			// The gate resolves names in this transaction, so the shadows of
			// gate_path only count once it is on its search path.
			if _, err := tx.Exec(ctx, "SET LOCAL search_path TO gate_path, public"); err != nil {
				t.Fatal(err)
			}

			err = Gate(ctx, tx, st.Unresolved, !tt.planned)
			switch {
			case tt.wantErr == "" && err != nil:
				t.Fatalf("refused: %v", err)
			case tt.wantErr != "" && err == nil:
				t.Fatalf("let through, want an error naming %q", tt.wantErr)
			case tt.wantErr != "" && !strings.Contains(err.Error(), tt.wantErr):
				t.Fatalf("error %q, want one containing %q", err, tt.wantErr)
			}
		})
	}
}
