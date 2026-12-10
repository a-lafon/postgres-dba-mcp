//go:build integration

package main

import (
	"context"
	"net/url"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/a-lafon/postgres-steward-mcp/internal/testpg"
)

// adminExec runs each statement as postgres on dsn, in its own Exec.
func adminExec(t *testing.T, dsn string, stmts ...string) {
	t.Helper()
	ctx := context.Background()
	c, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close(ctx) }()
	for _, s := range stmts {
		if _, err := c.Exec(ctx, s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
}

// roleDB creates a database with two tables, one in a schema of its own, both fed by a sequence, and with CONNECT
// revoked from PUBLIC. It then runs the script of the role subcommand called with args, as postgres, and returns
// the DSN of role name on that database. The role is dropped when the test ends, after the database.
func roleDB(t *testing.T, name string, args ...string) string {
	t.Helper()
	t.Cleanup(func() {
		adminExec(t, testpg.Admin(t), "DROP OWNED BY "+name, "DROP ROLE "+name)
	})
	db := testpg.TempDB(t)
	admin := testpg.DSN(testpg.Admin(t), db)
	adminExec(t, admin,
		"REVOKE CONNECT ON DATABASE "+db+" FROM PUBLIC",
		"CREATE EXTENSION pg_stat_statements",
		"CREATE TABLE public.secret (id serial PRIMARY KEY, v text)",
		"INSERT INTO public.secret (v) VALUES ('s1'), ('s2')",
		"CREATE SCHEMA app",
		"CREATE TABLE app.orders (id bigserial PRIMARY KEY, total int)",
		"INSERT INTO app.orders (total) SELECT g FROM generate_series(1, 100) g",
		"ANALYZE")
	out, err := exec.Command(binary, append([]string{"role", "--name", name}, args...)...).Output()
	if err != nil {
		t.Fatalf("role %v: %v", args, err)
	}
	adminExec(t, admin, string(out), "ALTER ROLE "+name+" PASSWORD 'pgdba'")
	u, err := url.Parse(testpg.DSN(testpg.RO(t), db))
	if err != nil {
		t.Fatal(err)
	}
	u.User = url.UserPassword(name, "pgdba")
	return u.String()
}

func TestRoleObserver(t *testing.T) {
	dsn := roleDB(t, "role_observer")
	p := start(t, "--require-observer", dsn)
	p.initialize()

	isErr, text := p.callTool("execute_sql", map[string]any{"sql": "SELECT * FROM public.secret"})
	want := "ERROR: permission denied for table secret (SQLSTATE 42501)\n" +
		`HINT: role role_observer may not read secret. A DBA can open the whole table with GRANT SELECT ON "secret" TO "role_observer" ` +
		"(schema-qualified, with USAGE on its schema; postgres-steward-mcp role --table prints both). " +
		"The rows of that table will then be sent to the model provider with the tool results."
	if !isErr || text != want {
		t.Errorf("execute_sql = %v %q", isErr, text)
	}
	if isErr, text = p.callTool("explain_query", map[string]any{"sql": "SELECT * FROM app.orders"}); !isErr || !strings.Contains(text, "SQLSTATE 42501") {
		t.Errorf("explain_query = %v %q", isErr, text)
	}
	// What the observer level keeps: the schema, the sequences (through their own grant), the health checks.
	if isErr, text = p.callTool("get_object_details", map[string]any{"schema_name": "app", "object_name": "orders", "object_type": "table"}); isErr || !strings.HasPrefix(text, "table app.orders:") {
		t.Errorf("get_object_details = %v %q", isErr, text)
	}
	if isErr, text = p.callTool("list_objects", map[string]any{"schema_name": "app", "object_type": "sequence"}); isErr || !strings.Contains(text, "\norders_id_seq,bigint,100,") {
		t.Errorf("list_objects sequence = %v %q", isErr, text)
	}
	if isErr, text = p.callTool("analyze_db_health", map[string]any{"health_type": "sequence,connection"}); isErr || strings.Contains(text, "not checked") || strings.Contains(text, "hidden") {
		t.Errorf("analyze_db_health = %v %q", isErr, text)
	}
	if isErr, text = p.callTool("get_top_queries", map[string]any{"limit": 1}); isErr || strings.Contains(text, "hidden") {
		t.Errorf("get_top_queries = %v %q", isErr, text)
	}
	if got := p.waitStderr("tables and views"); !strings.Contains(got, "role role_observer: reads 0 of 2 tables and views\n") || strings.Contains(got, "WARNING") {
		t.Errorf("stderr = %q", got)
	}

	// The role writes nothing even when a session turns read-only off, and its defaults are set.
	ctx := context.Background()
	c, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close(ctx) }()
	var ro, timeout string
	if err := c.QueryRow(ctx, "SELECT current_setting('default_transaction_read_only'), current_setting('statement_timeout')").Scan(&ro, &timeout); err != nil || ro != "on" || timeout != "30s" {
		t.Errorf("defaults = %q %q, %v", ro, timeout, err)
	}
	// Its statements are logged, and unlike the two defaults above a session cannot change that.
	var logged string
	if err := c.QueryRow(ctx, "SHOW log_statement").Scan(&logged); err != nil || logged != "all" {
		t.Errorf("log_statement = %q, %v", logged, err)
	}
	for _, s := range []string{"SET log_statement = 'none'", "SELECT set_config('log_statement', 'none', true)"} {
		if _, err := c.Exec(ctx, s); err == nil || !strings.Contains(err.Error(), "42501") {
			t.Errorf("%s: err = %v, want SQLSTATE 42501", s, err)
		}
	}
	if _, err := c.Exec(ctx, "SET default_transaction_read_only = off"); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"INSERT INTO app.orders (total) VALUES (1)", "CREATE TABLE app.mine (id int)", "SELECT nextval('app.orders_id_seq')"} {
		if _, err := c.Exec(ctx, s); err == nil || !strings.Contains(err.Error(), "42501") {
			t.Errorf("%s: err = %v, want SQLSTATE 42501", s, err)
		}
	}
}

func TestRoleOpenTable(t *testing.T) {
	dsn := roleDB(t, "role_open", "--table", "app.orders")
	p := start(t, dsn)
	p.initialize()
	if isErr, text := p.callTool("execute_sql", map[string]any{"sql": "SELECT count(*) FROM app.orders"}); isErr || !strings.HasPrefix(text, "count\n100\n") {
		t.Errorf("opened table = %v %q", isErr, text)
	}
	if isErr, text := p.callTool("explain_query", map[string]any{"sql": "SELECT * FROM app.orders WHERE total = 1"}); isErr {
		t.Errorf("explain_query on the opened table: %q", text)
	}
	if isErr, text := p.callTool("execute_sql", map[string]any{"sql": "SELECT * FROM public.secret"}); !isErr || !strings.Contains(text, "SQLSTATE 42501") {
		t.Errorf("table not opened = %v %q", isErr, text)
	}
	if got := p.waitStderr("tables and views"); !strings.Contains(got, "role role_open: reads 1 of 2 tables and views: app.orders\n") {
		t.Errorf("stderr = %q", got)
	}

	refused := start(t, "--require-observer", dsn)
	if code, ok := refused.wait(10 * time.Second); !ok || code != 1 {
		t.Fatalf("exit code = %d, exited = %v, want 1", code, ok)
	}
	want := "error: --require-observer: role role_open: reads 1 of 2 tables and views: app.orders; the observer level reads none (postgres-steward-mcp role --help)\n"
	// The audit the check's connection starts may log its own line before the process exits.
	if got := refused.stderr.String(); !strings.Contains(got, want) {
		t.Errorf("stderr = %q, want it to contain %q", got, want)
	}
}

// The flag checks before serving: a database it cannot reach is a refusal too, not a start.
func TestRequireObserverUnreachable(t *testing.T) {
	p := start(t, "--require-observer", "postgres://pgdba_ro:pgdba@127.0.0.1:1/pgdba?sslmode=disable")
	if code, ok := p.wait(15 * time.Second); !ok || code != 1 {
		t.Fatalf("exit code = %d, exited = %v, want 1", code, ok)
	}
	if got := p.stderr.String(); !strings.Contains(got, "error: --require-observer: cannot check the role: cannot connect to the database:") {
		t.Errorf("stderr = %q", got)
	}
}

func TestRoleConnectionLimit(t *testing.T) {
	dsn := roleDB(t, "role_limit")
	adminExec(t, testpg.Admin(t), "ALTER ROLE role_limit CONNECTION LIMIT 1")
	ctx := context.Background()
	held, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = held.Close(ctx) }()
	p := start(t, dsn)
	p.initialize()
	isErr, text := p.callTool("list_schemas", nil)
	if want := "HINT: each server instance opens up to 5 connections: the CONNECTION LIMIT of role role_limit must be 5 times the number of instances that share it"; !isErr || !strings.Contains(text, "53300") || !strings.Contains(text, want) {
		t.Errorf("list_schemas = %v %q", isErr, text)
	}
}

// TestRoleWithoutSuperuser runs the script as the administrator of a managed service has it: no superuser, the
// owner of the database, CREATEROLE, and pg_read_all_stats with ADMIN OPTION. A sequence that another role owns
// can be neither granted nor given default privileges by that administrator: the script skips it with a NOTICE
// and grants the rest, where it used to stop and roll everything back.
func TestRoleWithoutSuperuser(t *testing.T) {
	const name, mgr, owner = "role_managed", "role_mgr", "role_seq_owner"
	t.Cleanup(func() {
		adminExec(t, testpg.Admin(t), "DROP ROLE IF EXISTS "+name, "DROP ROLE "+mgr, "DROP ROLE "+owner)
	})
	adminExec(t, testpg.Admin(t),
		"CREATE ROLE "+mgr+" LOGIN CREATEROLE PASSWORD 'pgdba'",
		"GRANT pg_read_all_stats TO "+mgr+" WITH ADMIN OPTION",
		"CREATE ROLE "+owner)
	db := testpg.TempDB(t)
	adminExec(t, testpg.DSN(testpg.Admin(t), db),
		"ALTER DATABASE "+db+" OWNER TO "+mgr,
		"CREATE TABLE public.mine (id serial PRIMARY KEY)",
		"ALTER TABLE public.mine OWNER TO "+mgr,
		"CREATE SEQUENCE public.theirs",
		"ALTER SEQUENCE public.theirs OWNER TO "+owner)

	out, err := exec.Command(binary, "role", "--name", name).Output()
	if err != nil {
		t.Fatalf("role: %v", err)
	}
	u, err := url.Parse(testpg.DSN(testpg.RO(t), db))
	if err != nil {
		t.Fatal(err)
	}
	u.User = url.UserPassword(mgr, "pgdba")
	cfg, err := pgx.ParseConfig(u.String())
	if err != nil {
		t.Fatal(err)
	}
	var notices []string
	cfg.OnNotice = func(_ *pgconn.PgConn, n *pgconn.Notice) { notices = append(notices, n.Message) }
	ctx := context.Background()
	c, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close(ctx) }()
	if _, err := c.Exec(ctx, string(out)); err != nil {
		t.Fatalf("script as %s: %v\nnotices: %q", mgr, err, notices)
	}

	got := strings.Join(notices, "\n")
	// A CREATEROLE administrator may not set log_statement: skipped with a WARNING, like a refused grant.
	for _, want := range []string{"public.theirs", owner, "log_statement not set"} {
		if !strings.Contains(got, want) {
			t.Errorf("no notice names %s: %q", want, notices)
		}
	}
	var mine, theirs bool
	if err := c.QueryRow(ctx, "SELECT has_sequence_privilege($1, 'public.mine_id_seq', 'SELECT'), "+
		"has_sequence_privilege($1, 'public.theirs', 'SELECT')", name).Scan(&mine, &theirs); err != nil {
		t.Fatal(err)
	}
	if !mine || theirs {
		t.Errorf("SELECT on mine_id_seq = %v, on theirs = %v; want true, false", mine, theirs)
	}
}

// A superuser reads every table, those created after the check too: refused even on a database without tables.
func TestRequireObserverRefusesSuperuser(t *testing.T) {
	p := start(t, "--require-observer", testpg.DSN(testpg.Admin(t), testpg.TempDB(t)))
	if code, ok := p.wait(15 * time.Second); !ok || code != 1 {
		t.Fatalf("exit code = %d, exited = %v, want 1", code, ok)
	}
	if want := "error: --require-observer: role postgres reads every table, those created later too (superuser or pg_read_all_data)"; !strings.Contains(p.stderr.String(), want) {
		t.Errorf("stderr = %q, want it to contain %q", p.stderr.String(), want)
	}
}

// Since PostgreSQL 16 a CREATEROLE administrator needs ADMIN OPTION on pg_read_all_stats to grant it: the script
// skips that grant with a WARNING and creates the role, where it used to stop and roll everything back.
func TestRoleWithoutAdminOfReadAllStats(t *testing.T) {
	const name, mgr = "role_nostats", "role_nostats_mgr"
	t.Cleanup(func() {
		adminExec(t, testpg.Admin(t), "DROP ROLE IF EXISTS "+name, "DROP ROLE "+mgr)
	})
	adminExec(t, testpg.Admin(t), "CREATE ROLE "+mgr+" LOGIN CREATEROLE PASSWORD 'pgdba'")
	db := testpg.TempDB(t)
	adminExec(t, testpg.DSN(testpg.Admin(t), db), "ALTER DATABASE "+db+" OWNER TO "+mgr)
	out, err := exec.Command(binary, "role", "--name", name).Output()
	if err != nil {
		t.Fatalf("role: %v", err)
	}
	u, err := url.Parse(testpg.DSN(testpg.RO(t), db))
	if err != nil {
		t.Fatal(err)
	}
	u.User = url.UserPassword(mgr, "pgdba")
	cfg, err := pgx.ParseConfig(u.String())
	if err != nil {
		t.Fatal(err)
	}
	var notices []string
	cfg.OnNotice = func(_ *pgconn.PgConn, n *pgconn.Notice) { notices = append(notices, n.Severity+": "+n.Message) }
	ctx := context.Background()
	c, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close(ctx) }()
	if _, err := c.Exec(ctx, string(out)); err != nil {
		t.Fatalf("script as %s: %v\nnotices: %q", mgr, err, notices)
	}
	var version int
	var member bool
	if err := c.QueryRow(ctx, "SELECT current_setting('server_version_num')::int, pg_has_role($1, 'pg_read_all_stats', 'MEMBER')", name).Scan(&version, &member); err != nil {
		t.Fatal(err)
	}
	warned := strings.Contains(strings.Join(notices, "\n"), "WARNING: pg_read_all_stats not granted")
	if version >= 160000 && (member || !warned) || version < 160000 && (!member || warned) {
		t.Errorf("version %d: member of pg_read_all_stats = %v, warnings %q", version, member, notices)
	}
}
