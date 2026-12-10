package setup

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/a-lafon/postgres-steward-mcp/internal/db"
)

const checkTimeout = 15 * time.Second

// checkSQL reads the server version, the role, whether the role may write to a table or create one in a schema,
// and the extensions the skills rely on. has_table_privilege with a list is true when any of the privileges is held.
// Before PostgreSQL 15 every role may create in schema public unless that grant was revoked.
const checkSQL = `SELECT current_setting('server_version'), current_user,
  EXISTS (SELECT 1 FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
          WHERE c.relkind IN ('r', 'p') AND n.nspname NOT IN ('pg_catalog', 'information_schema')
            AND n.nspname NOT LIKE 'pg_toast%'
            AND has_table_privilege(c.oid, 'INSERT, UPDATE, DELETE, TRUNCATE')),
  coalesce((SELECT array_agg(n.nspname::text ORDER BY n.nspname) FROM pg_namespace n
            WHERE n.nspname NOT IN ('pg_catalog', 'information_schema') AND n.nspname NOT LIKE 'pg_toast%'
              AND n.nspname NOT LIKE 'pg_temp%' AND has_schema_privilege(n.oid, 'CREATE')), '{}'),
  EXISTS (SELECT 1 FROM pg_extension WHERE extname = 'pg_stat_statements'),
  EXISTS (SELECT 1 FROM pg_extension WHERE extname = 'hypopg')`

// report is what check found on the database.
type report struct {
	version, role      string
	canWrite           bool
	createIn           []string // schemas the role may create objects in
	statements, hypopg bool
	warnings           []string // the server's own role audit
	app                string   // the application_name of the server's sessions
	appGiven           bool     // the URI or PGAPPNAME names who runs the server
}

// check connects with dsn and reads the report, in a read-only transaction.
func check(ctx context.Context, dsn string) (report, error) {
	var r report
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	cc, err := pgx.ParseConfig(dsn)
	if err != nil {
		return r, fmt.Errorf("parse database URI: %w", err)
	}
	r.app, r.appGiven = db.ApplicationName(cc.RuntimeParams), cc.RuntimeParams["application_name"] != ""
	// Like the server, send no setting at connection time: a transaction pooler refuses them there.
	cc.RuntimeParams = map[string]string{"application_name": "postgres-steward-mcp setup"}
	conn, err := pgx.ConnectConfig(ctx, cc)
	if err != nil {
		return r, &db.ConnectError{Err: err}
	}
	defer func() { _ = conn.Close(context.Background()) }()
	tx, err := conn.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return r, err
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if err := tx.QueryRow(ctx, checkSQL).Scan(&r.version, &r.role, &r.canWrite, &r.createIn, &r.statements, &r.hypopg); err != nil {
		return r, fmt.Errorf("check the role: %w", err)
	}
	if r.warnings, err = db.AuditRole(ctx, tx); err != nil {
		return r, fmt.Errorf("check the role: %w", err)
	}
	return r, nil
}

func (s *session) printReport(r report) {
	s.say("✓", "Connected to PostgreSQL %s as %s", r.version, r.role)
	if r.canWrite {
		s.say("!", "Role %s can write to tables: the server stays read-only, but a role with SELECT only is the real barrier (README, Read-only role)", r.role)
	}
	if len(r.createIn) > 0 {
		hint := ""
		if slices.Contains(r.createIn, "public") {
			hint = "; before PostgreSQL 15 every role can create in public, and REVOKE CREATE ON SCHEMA public FROM PUBLIC removes it"
		}
		s.say("!", "Role %s can create objects in schema %s%s", r.role, strings.Join(r.createIn, ", "), hint)
	}
	if !r.canWrite && len(r.createIn) == 0 {
		s.say("✓", "Role %s can only read", r.role)
	}
	for _, w := range r.warnings {
		s.say("!", "%s", w)
	}
	hint := ""
	if !r.appGiven {
		hint = ", after the system account; add ?application_name=<name> to the URI to choose the name"
	}
	s.say("✓", "PostgreSQL will show the server's sessions as %s%s", r.app, hint)
	if !r.statements {
		s.say("!", "pg_stat_statements is not installed: get_top_queries and analyze_workload_indexes will not work (skills pg-index-audit and pg-slow-query lose part of their steps)")
	}
	if !r.hypopg {
		s.say("!", "hypopg is not installed: hypothetical indexes and index advice will not work (skills pg-slow-query and pg-index-audit lose part of their steps)")
	}
}
