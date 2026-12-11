//go:build integration

package db

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/a-lafon/postgres-steward-mcp/internal/testpg"
)

// flakyProxy forwards TCP connections to target, except that every connection after the first is closed at once
// until heal is called. It returns the address to connect to and heal. Counting on "the audit opens connections 1
// and 2" was racy: any extra dial of the pool got through and let the audit succeed.
func flakyProxy(t *testing.T, target string) (addr string, heal func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	var n atomic.Int32
	var healed atomic.Bool
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			if n.Add(1) > 1 && !healed.Load() {
				_ = c.Close()
				continue
			}
			go func() {
				defer func() { _ = c.Close() }()
				up, err := net.Dial("tcp", target)
				if err != nil {
					return
				}
				defer func() { _ = up.Close() }()
				go func() { _, _ = io.Copy(up, c) }()
				_, _ = io.Copy(c, up)
			}()
		}
	}()
	return ln.Addr().String(), func() { healed.Store(true) }
}

// A failed audit logs its error once and goes back to idle, so the next call that gets a connection runs it again
// and logs its warnings.
func TestRoleAuditRunsAgainAfterFailure(t *testing.T) {
	u, err := url.Parse(testpg.Admin(t))
	if err != nil {
		t.Fatal(err)
	}
	// The first connection is the caller's; every connection the audit opens dies until heal.
	var heal func()
	u.Host, heal = flakyProxy(t, u.Host)
	logs := captureLog(t)
	d := open(t, u.String())

	// The call keeps the caller's connection busy until the audit has failed twice, so the audit has to open its own
	// each time. The failure is logged once.
	err = d.ReadOnly(context.Background(), func(ctx context.Context, tx pgx.Tx) error {
		for i := range 2 {
			if i > 0 {
				d.startAudit()
			}
			deadline := time.Now().Add(10 * time.Second)
			for {
				d.mu.Lock()
				st := d.audit
				d.mu.Unlock()
				if st == auditIdle {
					break
				}
				if st == auditComplete || time.Now().After(deadline) {
					t.Errorf("audit state = %d after a failed attempt, want idle", st)
					return nil
				}
				time.Sleep(10 * time.Millisecond)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(logs(), "WARNING: role audit failed: "); n != 1 {
		t.Errorf("failed audits logged %d failure lines, want 1: %q", n, logs())
	}
	if strings.Contains(logs(), "superuser") {
		t.Fatalf("a failed audit logged its warnings: %q", logs())
	}

	heal()
	scalar[int](t, d, "SELECT 1")
	waitAudit(t, d)
	if want := "WARNING: role postgres: is a superuser; use a dedicated read-only role\n"; !strings.Contains(logs(), want) {
		t.Errorf("log = %q, want it to contain %q", logs(), want)
	}
}

// The audit logs what the role reads, and warns about the rights that reach further than its own grants.
func TestRoleAuditReadAccess(t *testing.T) {
	a := admin(t)
	ctx := context.Background()
	for _, s := range []string{
		"CREATE ROLE audit_reader LOGIN PASSWORD 'pgdba'",
		"CREATE ROLE audit_group",
		"GRANT audit_group, pg_read_all_stats TO audit_reader",
	} {
		if _, err := a.Exec(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		c, err := pgx.Connect(context.Background(), testpg.Admin(t))
		if err != nil {
			t.Error(err)
			return
		}
		defer func() { _ = c.Close(context.Background()) }()
		for _, s := range []string{"DROP OWNED BY audit_reader, audit_group", "DROP ROLE audit_reader", "DROP ROLE audit_group"} {
			if _, err := c.Exec(context.Background(), s); err != nil {
				t.Error(err)
			}
		}
	})
	name := testpg.TempDB(t)
	tdb, err := pgx.Connect(ctx, testpg.DSN(testpg.Admin(t), name))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tdb.Close(ctx) }()
	u, err := url.Parse(testpg.DSN(testpg.RO(t), name))
	if err != nil {
		t.Fatal(err)
	}
	u.User = url.UserPassword("audit_reader", "pgdba")
	audit := func() string {
		t.Helper()
		logs := captureLog(t)
		d := open(t, u.String())
		scalar[int](t, d, "SELECT 1")
		waitAudit(t, d)
		return logs()
	}
	run := func(stmts ...string) {
		t.Helper()
		for _, s := range stmts {
			if _, err := tdb.Exec(ctx, s); err != nil {
				t.Fatalf("%s: %v", s, err)
			}
		}
	}

	run("CREATE EXTENSION pg_stat_statements", // its view is granted to PUBLIC, and is no user table
		"CREATE TABLE public.a (id int)",
		"CREATE TABLE public.b (id int, secret text)",
		"CREATE VIEW public.v AS SELECT id FROM public.a")
	// A membership alone is no warning: the group holds nothing yet.
	want := "role audit_reader: reads 0 of 3 tables and views\n"
	if got := audit(); got != want {
		t.Errorf("log:\n%s\nwant:\n%s", got, want)
	}

	run("GRANT SELECT ON public.a TO audit_group",
		"GRANT SELECT (id) ON public.b TO PUBLIC",
		"CREATE FUNCTION public.peek() RETURNS bigint LANGUAGE sql SECURITY DEFINER AS 'SELECT count(*) FROM public.b'",
		"GRANT pg_read_all_data TO audit_reader")
	want = "role audit_reader: reads 3 of 3 tables and views: public.a, public.b, public.v\n" +
		"WARNING: role audit_reader: reads every table (pg_read_all_data)\n" +
		"WARNING: role audit_reader: 1 table(s) or view(s) readable by every role through a grant to PUBLIC: public.b\n" +
		"WARNING: role audit_reader: can execute 1 SECURITY DEFINER function(s), which run with their owner's rights (PostgreSQL grants EXECUTE to PUBLIC by default): public.peek\n"
	if got := audit(); got != want {
		t.Errorf("log:\n%s\nwant:\n%s", got, want)
	}
}

// A read-only group gives no warning. A write privilege does, however the role holds it: on the table or on one
// column, by its own grant, through a group, or through a role it can only switch to with SET ROLE.
func TestRoleAuditWritePrivileges(t *testing.T) {
	a := admin(t)
	ctx := context.Background()
	for _, s := range []string{
		"CREATE ROLE audit_writer LOGIN PASSWORD 'pgdba'",
		"CREATE ROLE audit_wgroup",
		// audit_writer inherits from audit_wmid, which inherits nothing: audit_wset is reached by SET ROLE only.
		"CREATE ROLE audit_wmid NOINHERIT",
		"CREATE ROLE audit_wset",
		"GRANT audit_wgroup, audit_wmid TO audit_writer",
		"GRANT audit_wset TO audit_wmid",
	} {
		if _, err := a.Exec(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		c, err := pgx.Connect(context.Background(), testpg.Admin(t))
		if err != nil {
			t.Error(err)
			return
		}
		defer func() { _ = c.Close(context.Background()) }()
		for _, s := range []string{"DROP OWNED BY audit_writer, audit_wgroup, audit_wmid, audit_wset", "DROP ROLE audit_writer", "DROP ROLE audit_wgroup", "DROP ROLE audit_wmid", "DROP ROLE audit_wset"} {
			if _, err := c.Exec(context.Background(), s); err != nil {
				t.Error(err)
			}
		}
	})
	name := testpg.TempDB(t)
	tdb, err := pgx.Connect(ctx, testpg.DSN(testpg.Admin(t), name))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tdb.Close(ctx) }()
	u, err := url.Parse(testpg.DSN(testpg.RO(t), name))
	if err != nil {
		t.Fatal(err)
	}
	u.User = url.UserPassword("audit_writer", "pgdba")
	audit := func() string {
		t.Helper()
		logs := captureLog(t)
		d := open(t, u.String())
		scalar[int](t, d, "SELECT 1")
		waitAudit(t, d)
		return logs()
	}
	run := func(stmts ...string) {
		t.Helper()
		for _, s := range stmts {
			if _, err := tdb.Exec(ctx, s); err != nil {
				t.Fatalf("%s: %v", s, err)
			}
		}
	}
	const warning = "WARNING: role audit_writer: can write to %s; restricted mode refuses writes, but only a role with SELECT only holds for every client\n"
	const how = ", with its own rights or those of a role it is a member of: "

	run("CREATE TABLE public.a (id int)", "CREATE TABLE public.b (id int, note text)", "CREATE TABLE public.c (id int)",
		"CREATE TABLE public.d (id int)", "GRANT SELECT ON public.a TO audit_wgroup")
	if got, want := audit(), "role audit_writer: reads 1 of 4 tables and views: public.a\n"; got != want {
		t.Errorf("read-only group, log:\n%s\nwant:\n%s", got, want)
	}

	run("GRANT UPDATE (note) ON public.b TO audit_writer")
	if got, want := audit(), "role audit_writer: reads 1 of 4 tables and views: public.a\n"+
		fmt.Sprintf(warning, "1 table(s) or view(s)"+how+"public.b"); got != want {
		t.Errorf("column grant, log:\n%s\nwant:\n%s", got, want)
	}

	run("GRANT TRUNCATE ON public.c TO audit_wset", "GRANT INSERT ON public.a TO audit_wgroup", "GRANT DELETE ON public.d TO PUBLIC")
	if got, want := audit(), "role audit_writer: reads 1 of 4 tables and views: public.a\n"+
		fmt.Sprintf(warning, "4 table(s) or view(s)"+how+"public.a, public.b, public.c, public.d"); got != want {
		t.Errorf("group, SET ROLE and PUBLIC, log:\n%s\nwant:\n%s", got, want)
	}
}

// A built-in role that writes, locks or checkpoints is warned about by name: on a database that has no table yet,
// no count of writable tables shows it.
func TestRoleAuditBuiltinWriteRoles(t *testing.T) {
	a := admin(t)
	ctx := context.Background()
	var version int
	if err := a.QueryRow(ctx, "SELECT current_setting('server_version_num')::int").Scan(&version); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Exec(ctx, "CREATE ROLE audit_builtin LOGIN PASSWORD 'pgdba'"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c, err := pgx.Connect(context.Background(), testpg.Admin(t))
		if err != nil {
			t.Error(err)
			return
		}
		defer func() { _ = c.Close(context.Background()) }()
		if _, err := c.Exec(context.Background(), "DROP ROLE audit_builtin"); err != nil {
			t.Error(err)
		}
	})
	// In the order of the role names, which is the order of the warnings.
	want := "role audit_builtin: reads 0 of 0 tables and views\n"
	for _, g := range []struct {
		since      int
		role, text string
	}{
		{150000, "pg_checkpoint", "can run CHECKPOINT (pg_checkpoint)"},
		{160000, "pg_create_subscription", "can create subscriptions (pg_create_subscription)"},
		{170000, "pg_maintain", "can run VACUUM, CLUSTER, REINDEX and LOCK TABLE on every table (pg_maintain)"},
		{140000, "pg_write_all_data", "writes to every table, those created later too (pg_write_all_data)"},
	} {
		if version < g.since {
			continue
		}
		if _, err := a.Exec(ctx, "GRANT "+g.role+" TO audit_builtin"); err != nil {
			t.Fatal(err)
		}
		want += "WARNING: role audit_builtin: " + g.text + "\n"
	}
	u, err := url.Parse(testpg.DSN(testpg.RO(t), testpg.TempDB(t)))
	if err != nil {
		t.Fatal(err)
	}
	u.User = url.UserPassword("audit_builtin", "pgdba")

	logs := captureLog(t)
	d := open(t, u.String())
	scalar[int](t, d, "SELECT 1")
	waitAudit(t, d)
	if got := logs(); got != want {
		t.Errorf("log:\n%s\nwant:\n%s", got, want)
	}

	// setup takes its "can only read" from this answer: no table exists, and the role still writes to the next one.
	c, err := pgx.Connect(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close(ctx) }()
	tx, err := c.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, writes, err := AuditRole(ctx, tx); err != nil || !writes {
		t.Errorf("AuditRole: writes = %v, err = %v; want true for a member of pg_write_all_data", writes, err)
	}
}

// A table counts as read whenever the role may select from it: pg_stats shows its values without USAGE on the
// schema, an extension may own it, and a role reached by SET ROLE reads for whoever holds the password.
func TestRoleAuditCountsEveryWayToRead(t *testing.T) {
	a := admin(t)
	ctx := context.Background()
	for _, s := range []string{
		"CREATE ROLE audit_setter LOGIN NOINHERIT PASSWORD 'pgdba'",
		"CREATE ROLE audit_setter_group",
		"GRANT audit_setter_group TO audit_setter",
	} {
		if _, err := a.Exec(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		c, err := pgx.Connect(context.Background(), testpg.Admin(t))
		if err != nil {
			t.Error(err)
			return
		}
		defer func() { _ = c.Close(context.Background()) }()
		for _, s := range []string{"DROP ROLE audit_setter", "DROP ROLE audit_setter_group"} {
			if _, err := c.Exec(context.Background(), s); err != nil {
				t.Error(err)
			}
		}
	})
	name := testpg.TempDB(t)
	tdb, err := pgx.Connect(ctx, testpg.DSN(testpg.Admin(t), name))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tdb.Close(ctx) }()
	for _, s := range []string{
		"CREATE EXTENSION pg_stat_statements", // its views are granted to PUBLIC: left out
		"CREATE SCHEMA hidden",
		"CREATE TABLE hidden.t (v text)",
		"GRANT SELECT ON hidden.t TO audit_setter", // no USAGE on hidden
		"CREATE TABLE public.ext (v text)",
		"ALTER EXTENSION pg_stat_statements ADD TABLE public.ext",
		"GRANT SELECT ON public.ext TO audit_setter",
		"CREATE TABLE public.via_set (v text)",
		"GRANT SELECT ON public.via_set TO audit_setter_group",
		"CREATE TABLE public.closed (v text)",
	} {
		if _, err := tdb.Exec(ctx, s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
	u, err := url.Parse(testpg.DSN(testpg.RO(t), name))
	if err != nil {
		t.Fatal(err)
	}
	u.User = url.UserPassword("audit_setter", "pgdba")
	d := open(t, u.String())
	var acc Access
	if err := d.ReadOnly(ctx, func(ctx context.Context, tx pgx.Tx) error {
		var err error
		acc, err = ReadAccess(ctx, tx)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if want := "role audit_setter: reads 3 of 4 tables and views: hidden.t, public.ext, public.via_set"; acc.String() != want || acc.ReadsAll {
		t.Errorf("access = %q, reads all = %v; want %q, false", acc.String(), acc.ReadsAll, want)
	}
}
