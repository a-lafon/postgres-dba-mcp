//go:build integration

package db

import (
	"context"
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

// A failed audit goes back to idle, so the next call that gets a connection runs it again and logs its warnings.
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

	// The call keeps the caller's connection busy until the audit has failed, so the audit has to open its own.
	err = d.ReadOnly(context.Background(), func(ctx context.Context, tx pgx.Tx) error {
		deadline := time.Now().Add(10 * time.Second)
		for {
			d.mu.Lock()
			st := d.audit
			d.mu.Unlock()
			if st == auditIdle {
				return nil
			}
			if st == auditComplete || time.Now().After(deadline) {
				t.Errorf("audit state = %d after a failed attempt, want idle", st)
				return nil
			}
			time.Sleep(10 * time.Millisecond)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(logs(), "WARNING") {
		t.Fatalf("a failed audit logged %q", logs())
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
	want := "role audit_reader: reads 0 of 3 tables and views\n" +
		"WARNING: role audit_reader: is a member of audit_group, and holds what they were granted\n"
	if got := audit(); got != want {
		t.Errorf("log:\n%s\nwant:\n%s", got, want)
	}

	run("GRANT SELECT ON public.a TO audit_group",
		"GRANT SELECT (id) ON public.b TO PUBLIC",
		"CREATE FUNCTION public.peek() RETURNS bigint LANGUAGE sql SECURITY DEFINER AS 'SELECT count(*) FROM public.b'",
		"GRANT pg_read_all_data TO audit_reader")
	want = "role audit_reader: reads 3 of 3 tables and views: public.a, public.b, public.v\n" +
		"WARNING: role audit_reader: reads every table (pg_read_all_data)\n" +
		"WARNING: role audit_reader: is a member of audit_group, and holds what they were granted\n" +
		"WARNING: role audit_reader: 1 table(s) or view(s) readable by every role through a grant to PUBLIC: public.b\n" +
		"WARNING: role audit_reader: can execute 1 SECURITY DEFINER function(s), which run with their owner's rights (PostgreSQL grants EXECUTE to PUBLIC by default): public.peek\n"
	if got := audit(); got != want {
		t.Errorf("log:\n%s\nwant:\n%s", got, want)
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
